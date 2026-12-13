package backend

import (
	"context"
	"testing"

	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// TestCommunityGroupCountLive: the list counts a community's linked groups
// without its announcement group: the stored rows (groups we are in) until
// a live CommunityDetails lists them all (joined and joinable, as the home
// shows); a link change on WhatsApp drops the live count.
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
	// Events without a link change keep it; a link change (on the parent
	// or on the linked group) drops it.
	b.handleEvent(&events.GroupInfo{JID: jid("p@g.us"), Name: &types.GroupName{Name: "Club"}})
	if n := count("p@g.us"); n != 4 {
		t.Fatalf("rename dropped the count: %d", n)
	}
	b.handleEvent(&events.GroupInfo{JID: jid("p@g.us"), Link: &types.GroupLinkChange{
		Type: types.GroupLinkChangeTypeSub, Group: types.GroupLinkTarget{JID: jid("o3@g.us")}}})
	if n := count("p@g.us"); n != 2 {
		t.Fatalf("after link: %d; want the stored 2", n)
	}
	if _, err := b.CommunityDetails(ctx, "p@g.us"); err != nil || count("p@g.us") != 4 {
		t.Fatalf("refetch: %v", err)
	}
	b.handleEvent(&events.GroupInfo{JID: jid("o1@g.us"), Unlink: &types.GroupLinkChange{
		Type: types.GroupLinkChangeTypeParent, Group: types.GroupLinkTarget{JID: jid("p@g.us")}}})
	if n := count("p@g.us"); n != 2 {
		t.Fatalf("after unlink: %d", n)
	}
	// Non-group events are ignored.
	b.handleEvent(&events.GroupInfo{JID: jid("1@s.whatsapp.net"), Link: &types.GroupLinkChange{}})
	// The counts belong to the session (none kept without one).
	if _, err := b.CommunityDetails(ctx, "p@g.us"); err != nil || count("p@g.us") != 4 {
		t.Fatalf("refetch: %v", err)
	}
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
	c.forget("p@g.us", "")
	if len(c.snapshot()) != 0 {
		t.Fatal("forget kept the entry")
	}
}

func TestCommunityMemberCountBadJID(t *testing.T) {
	_, fk := newPairedFake(t)
	for _, j := range []string{"", "@"} {
		if n := communityMemberCount(context.Background(), fk, &CommunityGroup{JID: j}); n != 0 {
			t.Fatalf("%q: %d", j, n)
		}
	}
	if n := communityMemberCount(context.Background(), fk, nil); n != 0 || fk.count("GetGroupInfo") != 0 {
		t.Fatalf("nil: %d", n)
	}
}
