package backend

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"

	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// TestCommunityGroupCountLive: the list counts a community's linked groups
// without its announcement group: the stored rows (groups we are in) until
// a live CommunityDetails lists them all (joined and joinable, as the home
// shows).
func TestCommunityGroupCountLive(t *testing.T) {
	b, fk := newPairedFake(t)
	ctx := context.Background()
	b.storeGroup("p@g.us", "Club", types.EmptyJID, true, false)
	b.storeGroup("ann@g.us", "Club", jid("p@g.us"), false, true)
	b.storeGroup("s1@g.us", "One", jid("p@g.us"), false, false)
	b.storeGroup("s2@g.us", "Two", jid("p@g.us"), false, false)
	b.storeGroup("q@g.us", "Other", types.EmptyJID, true, false)
	count := func(id string) int {
		t.Helper()
		list, err := b.ListCommunities(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range list {
			if c.JID == id {
				return c.GroupCount
			}
		}
		t.Fatalf("%s not listed: %+v", id, list)
		return 0
	}
	if n := count("p@g.us"); n != 2 {
		t.Fatalf("stored count %d; want 2 (announcements excluded)", n)
	}
	fk.subGroups = func(_ context.Context, j types.JID) ([]*types.GroupLinkTarget, error) {
		if j.User != "p" {
			return nil, nil
		}
		return []*types.GroupLinkTarget{
			{JID: jid("ann@g.us"), GroupIsDefaultSub: types.GroupIsDefaultSub{IsDefaultSubGroup: true}},
			{JID: jid("s1@g.us")}, {JID: jid("s2@g.us")}, {JID: jid("o1@g.us")}, {JID: jid("o2@g.us")},
		}, nil
	}
	d, err := b.CommunityDetails(ctx, "p@g.us")
	if err != nil || len(d.Groups) != 4 {
		t.Fatalf("details %+v %v", d, err)
	}
	if n := count("p@g.us"); n != len(d.Groups) {
		t.Fatalf("list %d, home %d", n, len(d.Groups))
	}
	if n := count("q@g.us"); n != 0 {
		t.Fatalf("other community %d", n)
	}
	// A live list of zero groups is a known count too.
	if _, err := b.CommunityDetails(ctx, "q@g.us"); err != nil || count("q@g.us") != 0 {
		t.Fatalf("empty live list: %v", err)
	}
	// Events without a link change keep it.
	b.handleEvent(&events.GroupInfo{JID: jid("p@g.us"), Name: &types.GroupName{Name: "Club"}})
	if n := count("p@g.us"); n != 4 {
		t.Fatalf("rename dropped the count: %d", n)
	}
	b.tasks.Wait()
	if n := fk.count("GetSubGroups"); n != 2 {
		t.Fatalf("rename refreshed the count: %d sub-group queries", n)
	}
}

// TestCommunityGroupCountLinkChange: a link change never drops a known
// count to the joined-only stored number: the old count stays (stale)
// until a background refresh of the sub-groups replaces it and an
// EventGroupUpdate makes the list reload; a failed refresh keeps the old
// count and the next list load retries.
func TestCommunityGroupCountLinkChange(t *testing.T) {
	b, fk := newPairedFake(t)
	ctx := context.Background()
	b.storeGroup("p@g.us", "Club", types.EmptyJID, true, false)
	b.storeGroup("s1@g.us", "One", jid("p@g.us"), false, false)
	var mu sync.Mutex
	linked := []string{"s1", "o1", "o2", "o3"}
	var subErr error
	gate := make(chan struct{})
	close(gate)
	fk.subGroups = func(context.Context, types.JID) ([]*types.GroupLinkTarget, error) {
		mu.Lock()
		g, ids, err := gate, slices.Clone(linked), subErr
		mu.Unlock()
		<-g
		if err != nil {
			return nil, err
		}
		out := []*types.GroupLinkTarget{{JID: jid("ann@g.us"), GroupIsDefaultSub: types.GroupIsDefaultSub{IsDefaultSubGroup: true}}}
		for _, id := range ids {
			out = append(out, &types.GroupLinkTarget{JID: jid(id + "@g.us")})
		}
		return out, nil
	}
	count := func() int {
		t.Helper()
		list, err := b.ListCommunities(ctx)
		if err != nil || len(list) != 1 {
			t.Fatalf("list %+v %v", list, err)
		}
		return list[0].GroupCount
	}
	if _, err := b.CommunityDetails(ctx, "p@g.us"); err != nil || count() != 4 {
		t.Fatalf("live count: %v", err)
	}
	drain(b)
	// A group is linked: the refresh is held; the list keeps 4 (never the
	// stored 1).
	mu.Lock()
	gate = make(chan struct{})
	linked = append(linked, "o4")
	held := gate
	mu.Unlock()
	queries := fk.count("GetSubGroups")
	b.handleEvent(&events.GroupInfo{JID: jid("p@g.us"), Link: &types.GroupLinkChange{
		Type: types.GroupLinkChangeTypeSub, Group: types.GroupLinkTarget{JID: jid("o4@g.us")}}})
	if n := count(); n != 4 {
		t.Fatalf("after link, before the refresh: %d", n)
	}
	close(held)
	b.tasks.Wait()
	if n := count(); n != 5 {
		t.Fatalf("after the refresh: %d", n)
	}
	if fk.count("GetSubGroups") != queries+1 {
		t.Fatalf("%d refreshes", fk.count("GetSubGroups")-queries)
	}
	updates := 0
	for _, e := range ofType(drain(b), model.EventGroupUpdate) {
		if e.ChatID == "p@g.us" {
			updates++
		}
	}
	if updates < 2 { // the event's own, then the refreshed count's
		t.Fatalf("%d group updates for the community", updates)
	}
	// The unlink arrives on the linked group (Link.Group is the community);
	// the refresh fails: the old count stays, and a list load retries.
	mu.Lock()
	linked, subErr = linked[:len(linked)-1], errors.New("offline")
	mu.Unlock()
	b.handleEvent(&events.GroupInfo{JID: jid("o4@g.us"), Unlink: &types.GroupLinkChange{
		Type: types.GroupLinkChangeTypeParent, Group: types.GroupLinkTarget{JID: jid("p@g.us")}}})
	b.tasks.Wait()
	if n := count(); n != 5 {
		t.Fatalf("failed refresh: %d", n)
	}
	b.tasks.Wait()
	mu.Lock()
	subErr = nil
	gate = make(chan struct{})
	held = gate
	mu.Unlock()
	queries = fk.count("GetSubGroups")
	if n := count(); n != 5 { // this load starts the retry, which is held
		t.Fatalf("retrying: %d", n)
	}
	close(held)
	b.tasks.Wait()
	if n := count(); n != 4 || fk.count("GetSubGroups") != queries+1 {
		t.Fatalf("retried: %d (%d queries)", n, fk.count("GetSubGroups")-queries)
	}
	// Fresh again: list loads do not query.
	b.tasks.Wait()
	queries = fk.count("GetSubGroups")
	count()
	b.tasks.Wait()
	if fk.count("GetSubGroups") != queries {
		t.Fatal("fresh count refreshed")
	}
	// A link change of a group whose community count is unknown queries nothing.
	b.handleEvent(&events.GroupInfo{JID: jid("x@g.us"), Link: &types.GroupLinkChange{
		Type: types.GroupLinkChangeTypeSub, Group: types.GroupLinkTarget{JID: jid("y@g.us")}}})
	b.tasks.Wait()
	if fk.count("GetSubGroups") != queries {
		t.Fatal("unknown community refreshed")
	}
}

func TestCommunityGroupCountRefreshOffline(t *testing.T) {
	b, fk := newPairedFake(t)
	c := communityCountsOf(b.cur())
	c.set("p@g.us", 3)
	c.markStale("p@g.us")
	fk.dev.ID = nil // logged out: nothing to ask
	b.refreshCommunityCount(b.cur(), "p@g.us")
	b.tasks.Wait()
	if fk.count("GetSubGroups") != 0 || c.snapshot()["p@g.us"] != 3 {
		t.Fatalf("offline refresh: %d queries, %v", fk.count("GetSubGroups"), c.snapshot())
	}
	// Bad JIDs are never asked about.
	c.set("@", 1)
	c.markStale("@")
	b.refreshCommunityCount(b.cur(), "@")
	b.tasks.Wait()
	if fk.count("GetSubGroups") != 0 {
		t.Fatal("asked about a bad JID")
	}
	// A refresh already running is not started twice.
	if !c.claim("p@g.us") || c.claim("p@g.us") {
		t.Fatal("claim not single-flight")
	}
	b.refreshCommunityCount(b.cur(), "p@g.us")
	c.release("p@g.us")
	_ = b.Close()
	b.refreshCommunityCount(b.cur(), "p@g.us") // closing: not started
	if c.claim("p@g.us") == false {
		t.Fatal("claim kept after a refused start")
	}
}

func TestCommunityCountsSession(t *testing.T) {
	b, _ := newPairedFake(t)
	b.handleEvent(&events.GroupInfo{JID: jid("1@s.whatsapp.net"), Link: &types.GroupLinkChange{}}) // not a group: ignored
	// The counts belong to the session (none kept without one).
	if got := communityCountsOf(noSession).snapshot(); len(got) != 0 {
		t.Fatalf("no session kept %v", got)
	}
	if got := communityCountsOf(nil).snapshot(); len(got) != 0 {
		t.Fatalf("nil session kept %v", got)
	}
}

func TestCommunityCountsSnapshotIsACopy(t *testing.T) {
	c := newCommunityCounts()
	c.set("p@g.us", 3)
	snap := c.snapshot()
	snap["p@g.us"] = 9
	if c.snapshot()["p@g.us"] != 3 {
		t.Fatal("snapshot shares the map")
	}
	// Marking stale keeps the value; unknown ids stay unknown.
	if got := c.markStale("p@g.us", "", "x@g.us"); !slices.Equal(got, []string{"p@g.us"}) || c.snapshot()["p@g.us"] != 3 {
		t.Fatalf("markStale %v %v", got, c.snapshot())
	}
	if got := c.staleIDs(); !slices.Equal(got, []string{"p@g.us"}) {
		t.Fatalf("stale %v", got)
	}
	c.set("p@g.us", 4)
	if len(c.staleIDs()) != 0 {
		t.Fatal("set kept it stale")
	}
}

func TestCommunityMemberCountBadJID(t *testing.T) {
	_, fk := newPairedFake(t)
	for _, j := range []string{"", "@"} {
		if n, ok := communityMemberCount(context.Background(), fk, &CommunityGroup{JID: j}); n != 0 || !ok {
			t.Fatalf("%q: %d %v", j, n, ok)
		}
	}
	if n, ok := communityMemberCount(context.Background(), fk, nil); n != 0 || !ok || fk.count("GetGroupInfo") != 0 {
		t.Fatalf("nil: %d %v", n, ok)
	}
}

// TestCommunityCountOlderFetchLoses: a details fetch that started before a
// link change must not overwrite the count the refresh read after it.
func TestCommunityCountOlderFetchLoses(t *testing.T) {
	b, fk := newPairedFake(t)
	ctx := context.Background()
	b.storeGroup("p@g.us", "Club", types.EmptyJID, true, false)
	var calls atomic.Int32
	entered := make(chan struct{})
	held := make(chan struct{})
	targets := func(n int) []*types.GroupLinkTarget {
		out := make([]*types.GroupLinkTarget, n)
		for i := range out {
			out[i] = &types.GroupLinkTarget{JID: jid(fmt.Sprintf("g%d@g.us", i))}
		}
		return out
	}
	fk.subGroups = func(context.Context, types.JID) ([]*types.GroupLinkTarget, error) {
		switch calls.Add(1) {
		case 1:
			return targets(4), nil
		case 2: // the details fetch that the link change overtakes
			close(entered)
			<-held
			return targets(4), nil
		}
		return targets(5), nil
	}
	c := communityCountsOf(b.cur())
	if _, err := b.CommunityDetails(ctx, "p@g.us"); err != nil || c.snapshot()["p@g.us"] != 4 {
		t.Fatalf("first fetch: %v %v", err, c.snapshot())
	}
	done := make(chan error)
	go func() {
		_, err := b.CommunityDetails(ctx, "p@g.us")
		done <- err
	}()
	<-entered
	b.handleEvent(&events.GroupInfo{JID: jid("p@g.us"), Link: &types.GroupLinkChange{
		Type: types.GroupLinkChangeTypeSub, Group: types.GroupLinkTarget{JID: jid("g4@g.us")}}})
	b.tasks.Wait()
	if n := c.snapshot()["p@g.us"]; n != 5 {
		t.Fatalf("refreshed count %d", n)
	}
	close(held)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if n := c.snapshot()["p@g.us"]; n != 5 {
		t.Fatalf("the older fetch overwrote the count: %d", n)
	}
}

func TestCommunityCountsGenerations(t *testing.T) {
	c := newCommunityCounts()
	snap := c.begin("p@g.us")
	c.markStale("p@g.us") // unknown count: still a newer generation
	if c.setSince("p@g.us", 2, snap) {
		t.Fatal("set after a newer link change")
	}
	if !c.setSince("p@g.us", 3, c.begin("p@g.us")) || c.snapshot()["p@g.us"] != 3 {
		t.Fatalf("fresh set %v", c.snapshot())
	}
	// A refresh overtaken by another link change tries again.
	c.markStale("p@g.us")
	if got := c.staleIDs(); len(got) != 1 {
		t.Fatalf("stale %v", got)
	}
}

// TestCommunityRefreshOvertaken: a refresh whose read is overtaken by
// another link change reads again; one overtaken every time gives up and
// leaves the count stale for the next list load.
func TestCommunityRefreshOvertaken(t *testing.T) {
	b, fk := newPairedFake(t)
	c := communityCountsOf(b.cur())
	c.set("p@g.us", 2)
	var overtake atomic.Int32
	fk.subGroups = func(context.Context, types.JID) ([]*types.GroupLinkTarget, error) {
		if overtake.Add(-1) >= 0 {
			c.markStale("p@g.us") // another link change while reading
		}
		return []*types.GroupLinkTarget{{JID: jid("a@g.us")}, {JID: jid("b@g.us")}, {JID: jid("c@g.us")}}, nil
	}
	overtake.Store(1)
	c.markStale("p@g.us")
	b.refreshCommunityCount(b.cur(), "p@g.us")
	b.tasks.Wait()
	if c.snapshot()["p@g.us"] != 3 || len(c.staleIDs()) != 0 || fk.count("GetSubGroups") != 2 {
		t.Fatalf("re-read: %v stale %v (%d reads)", c.snapshot(), c.staleIDs(), fk.count("GetSubGroups"))
	}
	overtake.Store(communityRefreshTries)
	c.markStale("p@g.us")
	b.refreshCommunityCount(b.cur(), "p@g.us")
	b.tasks.Wait()
	if len(c.staleIDs()) != 1 || fk.count("GetSubGroups") != 2+communityRefreshTries {
		t.Fatalf("gave up: stale %v (%d reads)", c.staleIDs(), fk.count("GetSubGroups"))
	}
}
