package backend

import (
	"sync"
	"time"

	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

func init() { registerEventHook(joinedEventHook) }

// joinedKey keys the per-session joinedGroups (sessionValue).
type joinedKey struct{}

// joinedGroups is which groups the account is in: the complete list of the
// last group sync (GetJoinedGroups) plus the join/leave events seen since.
// It lives in the session's values, so a logout drops it. Every set
// bumps a generation counter; a caller takes a snapshot before a network
// request and hands it back with the answer (replace, setSince), so a
// change recorded while the request was in flight is not overwritten by
// the older answer. Safe for concurrent use.
type joinedGroups struct {
	mu      sync.Mutex
	pending map[string]time.Time
	full    bool              // ids holds a complete joined list: absent = not joined
	ids     map[string]bool   // group JID -> member (false: left, removed or deleted)
	gen     uint64            // bumped by every set
	at      map[string]uint64 // group JID -> generation of its last set
	listAt  uint64            // snapshot of the complete list in ids (full)
}

func newJoinedGroups() *joinedGroups {
	return &joinedGroups{ids: map[string]bool{}, at: map[string]uint64{}}
}

// joinedOf is the joined set of session s; before the first session (or
// for a nil s) a fresh set that is not kept.
func joinedOf(s *session) *joinedGroups {
	if s == nil || s == noSession {
		return newJoinedGroups()
	}
	return sessionValue(s, joinedKey{}, newJoinedGroups)
}

// snapshot is the current generation, taken before a request whose
// answer goes to replace or setSince.
func (j *joinedGroups) snapshot() uint64 {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.gen
}

// replace makes groups, requested at snapshot snap, the complete joined
// list. Groups set after snap keep their recorded state; a list requested
// before the one applied last is ignored.
func (j *joinedGroups) replace(groups []*types.GroupInfo, snap uint64) {
	ids := make(map[string]bool, len(groups))
	for _, g := range groups {
		if g != nil && g.JID.Server == types.GroupServer && g.JID.User != "" {
			ids[g.JID.ToNonAD().String()] = true
		}
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.full && snap < j.listAt {
		return
	}
	for id, g := range j.at {
		if g > snap {
			ids[id] = j.ids[id]
		}
	}
	for id, until := range j.pending {
		if ids[id] || time.Now().After(until) {
			delete(j.pending, id)
		}
	}
	j.ids, j.full, j.listAt = ids, true, snap
}

// set records our membership of group id ("" is ignored).
func (j *joinedGroups) set(id string, member bool) {
	if id == "" {
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	j.record(id, member)
}

// setSince records our membership of group id as an answer requested at
// snapshot snap says, unless id was set after snap or a complete list
// requested after snap was applied (both newer). It reports whether it
// recorded ("" is ignored).
func (j *joinedGroups) setSince(id string, member bool, snap uint64) bool {
	if id == "" {
		return false
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.at[id] > snap || (j.full && j.listAt > snap) {
		return false
	}
	j.record(id, member)
	return true
}

// record sets id's membership under a new generation; j.mu is held.
func (j *joinedGroups) record(id string, member bool) {
	delete(j.pending, id)
	j.gen++
	j.ids[id], j.at[id] = member, j.gen
}

// recorded reports our membership of id as a sync or an event recorded
// it; ok is false when neither did (absent from a complete list too).
func (j *joinedGroups) recorded(id string) (member, ok bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	member, ok = j.ids[id]
	return member, ok
}

// state reports our membership of id; known is false when neither a sync
// nor an event told.
func (j *joinedGroups) state(id string) (member, known bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if v, ok := j.ids[id]; ok {
		return v, true
	}
	return false, j.full
}

// joinedLookup returns whether a group linked to community parent is
// joined: what the joined set recorded for it; else, for the community's
// announcement group, whether the community's row is stored (the joined
// list may omit announcement groups); else the joined set when it knows
// (a complete list); else whether a stored chat row links the group to
// parent (rows come from group syncs and join events). The stored rows
// are read at most once, and only when needed; a store error counts as
// not joined.
func (b *Backend) joinedLookup(parent string) func(id string, announcement bool) bool {
	set := joinedOf(b.cur())
	var stored map[string]bool
	parentRow := 0 // 0 unknown, 1 stored, -1 not stored
	return func(id string, announcement bool) bool {
		if member, ok := set.recorded(id); ok {
			return member
		}
		if announcement {
			if parentRow == 0 {
				parentRow = -1
				if _, err := b.st().Chat(parent); err == nil {
					parentRow = 1
				}
			}
			if parentRow > 0 {
				return true
			}
		}
		if _, known := set.state(id); known {
			return false
		}
		if stored == nil {
			stored = map[string]bool{}
			if chats, err := b.st().Chats(); err == nil {
				for _, c := range chats {
					if c.ParentJID == parent {
						stored[c.ID] = true
					}
				}
			}
		}
		return stored[id]
	}
}

// joinedEventHook keeps the joined set current: JoinedGroup and our own
// Join add the group; our own Leave and a Delete remove it.
func joinedEventHook(b *Backend, s *session, evt any) {
	var jid types.JID
	member := false
	switch v := evt.(type) {
	case *events.JoinedGroup:
		jid, member = v.JID, true
	case *events.GroupInfo:
		self := b.self()
		switch {
		case hasSelf(v.Leave, self) || v.Delete != nil:
			jid = v.JID
		case hasSelf(v.Join, self):
			jid, member = v.JID, true
		default:
			return
		}
	default:
		return
	}
	if jid.Server != types.GroupServer || jid.User == "" {
		return
	}
	joinedOf(s).set(jid.ToNonAD().String(), member)
}

// Bridge the delay until WhatsApp reflects the request in group metadata.
// Never infer membership from a pending approval.
func (j *joinedGroups) requestSince(id string, snap uint64) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.at[id] > snap || j.ids[id] {
		return false
	}
	if j.pending == nil {
		j.pending = make(map[string]time.Time)
	}
	j.pending[id] = time.Now().Add(5 * time.Minute)
	return true
}

func (j *joinedGroups) pendingRequest(id string) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return time.Now().Before(j.pending[id])
}

func (j *joinedGroups) clearPending(id string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	delete(j.pending, id)
}
