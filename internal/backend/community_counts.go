package backend

import (
	"maps"
	"sync"

	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

func init() { registerEventHook(communityCountsHook) }

// communityCountsKey keys the per-session communityCounts (sessionValue).
type communityCountsKey struct{}

// communityCounts remembers, per community JID, how many groups WhatsApp
// last listed as linked to it (CommunityDetails' sub-group list: joined
// and joinable groups, without the announcement group), which is what the
// community home shows. The communities list prefers it to the stored
// rows, which only hold the groups we are in. A link change drops the
// entry (communityCountsHook). It lives in the session's values, so a
// logout drops it. Safe for concurrent use.
type communityCounts struct {
	mu sync.Mutex
	n  map[string]int
}

func newCommunityCounts() *communityCounts { return &communityCounts{n: map[string]int{}} }

// communityCountsOf is the counts of session s; before the first session
// (or for a nil s) a fresh, empty set that is not kept.
func communityCountsOf(s *session) *communityCounts {
	if s == nil || s == noSession {
		return newCommunityCounts()
	}
	return sessionValue(s, communityCountsKey{}, newCommunityCounts)
}

// set records that community id has n linked groups.
func (c *communityCounts) set(id string, n int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.n[id] = n
}

// forget drops the counts of ids.
func (c *communityCounts) forget(ids ...string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, id := range ids {
		delete(c.n, id)
	}
}

// snapshot is a copy of the counts.
func (c *communityCounts) snapshot() map[string]int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return maps.Clone(c.n)
}

// communityCountsHook drops the live count of a community whose links
// changed: the event comes for the community (Link.Group is the sub-group)
// or for the linked group (Link.Group is the community), so both JIDs are
// dropped.
func communityCountsHook(_ *Backend, s *session, evt any) {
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
	communityCountsOf(s).forget(ids...)
}
