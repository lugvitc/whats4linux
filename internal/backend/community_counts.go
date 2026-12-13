package backend

import (
	"context"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

func init() { registerEventHook(communityCountsHook) }

// communityRefreshTimeout bounds one background re-read of a community's
// sub-groups after a link change.
const communityRefreshTimeout = 20 * time.Second

// communityRefreshTries bounds the re-reads of one refresh overtaken by
// further link changes.
const communityRefreshTries = 3

// communityCountsKey keys the per-session communityCounts (sessionValue).
type communityCountsKey struct{}

// communityCounts remembers, per community JID, how many groups WhatsApp
// last listed as linked to it (CommunityDetails' sub-group list: joined
// and joinable groups, without the announcement group), which is what the
// community home shows. The communities list prefers it to the stored
// rows, which only hold the groups we are in: a community whose home was
// not opened this session (no live count yet) therefore shows only the
// groups we are in (a known limitation; listing every community's
// sub-groups would cost one request per community).
//
// Once known, a count is never dropped back to the stored rows: a link
// change marks it stale (the old value stays shown) and starts a
// background refresh (refreshCommunityCount); a failed refresh is retried
// by the next list load. It lives in the session's values, so a logout
// drops it. Safe for concurrent use.
//
// Every link change bumps the community's generation: a sub-group read
// takes it first (begin) and stores its answer only if no link change
// came meanwhile (setSince), so an older fetch never overwrites a newer
// count.
type communityCounts struct {
	mu      sync.Mutex
	n       map[string]int
	stale   map[string]bool   // a link change since the count was read
	running map[string]bool   // a refresh is in flight
	gen     map[string]uint64 // bumped by each link change (markStale)
}

func newCommunityCounts() *communityCounts {
	return &communityCounts{n: map[string]int{}, stale: map[string]bool{}, running: map[string]bool{}, gen: map[string]uint64{}}
}

// begin is id's generation, taken before reading its sub-groups.
func (c *communityCounts) begin(id string) uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.gen[id]
}

// setSince records n linked groups for id, read after begin returned
// snap, unless a link change came since; it reports whether it recorded.
func (c *communityCounts) setSince(id string, n int, snap uint64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.gen[id] != snap {
		return false
	}
	c.n[id] = n
	delete(c.stale, id)
	return true
}

// communityCountsOf is the counts of session s; before the first session
// (or for a nil s) a fresh, empty set that is not kept.
func communityCountsOf(s *session) *communityCounts {
	if s == nil || s == noSession {
		return newCommunityCounts()
	}
	return sessionValue(s, communityCountsKey{}, newCommunityCounts)
}

// set records that community id has n linked groups (fresh).
func (c *communityCounts) set(id string, n int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.n[id] = n
	delete(c.stale, id)
}

// markStale bumps the generation of ids, marks the known counts among
// them stale (their values stay) and returns those ids, in order.
func (c *communityCounts) markStale(ids ...string) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for _, id := range ids {
		c.gen[id]++
		if _, ok := c.n[id]; ok {
			c.stale[id] = true
			out = append(out, id)
		}
	}
	return out
}

// staleIDs lists the stale counts, sorted.
func (c *communityCounts) staleIDs() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Sorted(maps.Keys(c.stale))
}

// claim reserves id's refresh; false while one is in flight.
func (c *communityCounts) claim(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.running[id] {
		return false
	}
	c.running[id] = true
	return true
}

// release ends id's refresh reservation.
func (c *communityCounts) release(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.running, id)
}

// snapshot is a copy of the counts (stale ones included).
func (c *communityCounts) snapshot() map[string]int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return maps.Clone(c.n)
}

// countLinked is the number of groups in subs without the announcement
// group (CommunityDetails' Groups).
func countLinked(subs []*types.GroupLinkTarget) int {
	n := 0
	for _, sg := range subs {
		if sg != nil && !sg.IsDefaultSubGroup {
			n++
		}
	}
	return n
}

// communityCountsHook marks the count of a community whose links changed
// stale and refreshes it in the background. The event comes for the
// community (Link.Group is the sub-group) or for the linked group
// (Link.Group is the community), so both JIDs are considered; only known
// counts are refreshed.
func communityCountsHook(b *Backend, s *session, evt any) {
	v, ok := evt.(*events.GroupInfo)
	if !ok || v.JID.Server != types.GroupServer || (v.Link == nil && v.Unlink == nil) {
		return
	}
	ids := []string{v.JID.ToNonAD().String()}
	for _, l := range []*types.GroupLinkChange{v.Link, v.Unlink} {
		if l != nil && !l.Group.JID.IsEmpty() {
			ids = append(ids, l.Group.JID.ToNonAD().String())
		}
	}
	for _, id := range communityCountsOf(s).markStale(ids...) {
		b.refreshCommunityCount(s, id)
	}
}

// refreshCommunityCount re-reads community id's sub-groups in the
// background (one refresh per community at a time) and publishes
// EventGroupUpdate for it when the count changed, so the list reloads.
// Nothing is asked while logged out or closing; a failure keeps the stale
// count for the next list load to retry.
func (b *Backend) refreshCommunityCount(s *session, id string) {
	c := communityCountsOf(s)
	if !c.claim(id) {
		return
	}
	release := func() { c.release(id) }
	if !b.startBackgroundElse(func() {
		defer release()
		b.fetchCommunityCount(c, id)
	}, release) {
		release()
	}
}

func (b *Backend) fetchCommunityCount(c *communityCounts, id string) {
	j, err := parseJID(id)
	if err != nil || j.Server != types.GroupServer {
		return
	}
	client, err := b.loggedIn()
	if err != nil {
		return
	}
	ctx, done, err := b.op(b.ctx)
	if err != nil {
		return
	}
	defer done()
	ctx, cancel := context.WithTimeout(ctx, communityRefreshTimeout)
	defer cancel()
	old := c.snapshot()[id]
	// A link change during the read makes its answer old: read again
	// (a few times at most; the next list load retries a stale count).
	for range communityRefreshTries {
		snap := c.begin(id)
		subs, err := client.GetSubGroups(ctx, j)
		if err != nil {
			b.log.Debugf("community count refresh: %v", err)
			return
		}
		n := countLinked(subs)
		if c.setSince(id, n, snap) {
			if old != n {
				b.publish(model.Event{Type: model.EventGroupUpdate, ChatID: id})
			}
			return
		}
	}
}
