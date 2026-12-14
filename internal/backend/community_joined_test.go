package backend

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// joinedFixture is a paired backend whose community p-1@g.us links the
// announcement a-1, the joined group b-1 and the unjoined group c-1.
func joinedFixture(t *testing.T) (*Backend, *fakeWA) {
	t.Helper()
	b, fk := newPairedFake(t)
	fk.joinedGroups = func(context.Context) ([]*types.GroupInfo, error) {
		return []*types.GroupInfo{
			groupInfo("p-1@g.us", "Club", types.EmptyJID, true, false),
			groupInfo("a-1@g.us", "", jid("p-1@g.us"), false, true),
			groupInfo("b-1@g.us", "Joined", jid("p-1@g.us"), false, false),
		}, nil
	}
	fk.subGroups = func(context.Context, types.JID) ([]*types.GroupLinkTarget, error) {
		return []*types.GroupLinkTarget{
			{JID: jid("a-1@g.us"), GroupIsDefaultSub: types.GroupIsDefaultSub{IsDefaultSubGroup: true}},
			{JID: jid("b-1@g.us"), GroupName: types.GroupName{Name: "Joined"}},
			{JID: jid("c-1@g.us"), GroupName: types.GroupName{Name: "Open"}},
		}, nil
	}
	return b, fk
}

// joinedFlags maps every linked group of d (announcement included) to
// its IsJoined flag.
func joinedFlags(t *testing.T, b *Backend) map[string]bool {
	t.Helper()
	d, err := b.CommunityInfo(context.Background(), "p-1@g.us")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	if d.Announcement != nil {
		out[d.Announcement.JID] = d.Announcement.IsJoined
	}
	for _, g := range d.Groups {
		out[g.JID] = g.IsJoined
	}
	return out
}

func wantFlags(t *testing.T, what string, got, want map[string]bool) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: %v, want %v", what, got, want)
	}
	for k, v := range want {
		if g, ok := got[k]; !ok || g != v {
			t.Fatalf("%s: %v, want %v", what, got, want)
		}
	}
}

func TestCommunityDetailsJoinedFlags(t *testing.T) {
	b, fk := joinedFixture(t)
	// Before any group sync: the stored rows linked to the community count
	// as joined, nothing else does.
	b.storeGroup("b-1@g.us", "Joined", jid("p-1@g.us"), false, false)
	b.storeGroup("x-1@g.us", "Elsewhere", jid("q-1@g.us"), false, false)
	wantFlags(t, "before sync", joinedFlags(t, b), map[string]bool{"a-1@g.us": false, "b-1@g.us": true, "c-1@g.us": false})

	// After the sync the joined list decides.
	if err := b.RefreshGroups(context.Background()); err != nil {
		t.Fatal(err)
	}
	wantFlags(t, "synced", joinedFlags(t, b), map[string]bool{"a-1@g.us": true, "b-1@g.us": true, "c-1@g.us": false})
	if member, known := joinedOf(b.cur()).state("c-1@g.us"); member || !known {
		t.Fatalf("c-1 state %v %v", member, known)
	}

	// Offline (no sub-group list): the stored links, all joined.
	fk.subGroups = nil
	wantFlags(t, "stored", joinedFlags(t, b), map[string]bool{"a-1@g.us": true, "b-1@g.us": true})

	// Groups() refreshes the joined set too.
	fk.joinedGroups = func(context.Context) ([]*types.GroupInfo, error) {
		return []*types.GroupInfo{groupInfo("c-1@g.us", "Open", jid("p-1@g.us"), false, false)}, nil
	}
	if _, err := b.Groups(context.Background()); err != nil {
		t.Fatal(err)
	}
	fk.subGroups = func(context.Context, types.JID) ([]*types.GroupLinkTarget, error) {
		return []*types.GroupLinkTarget{{JID: jid("b-1@g.us")}, {JID: jid("c-1@g.us")}, nil}, nil
	}
	wantFlags(t, "after Groups", joinedFlags(t, b), map[string]bool{"b-1@g.us": false, "c-1@g.us": true})
}

func TestCommunityDetailsJoinedStoreError(t *testing.T) {
	b, _ := joinedFixture(t)
	// The stored links cannot be read before a sync: nothing counts as
	// joined (never open a chat we may not be in), and the details still load.
	b.storeGroup("p-1@g.us", "Club", types.EmptyJID, true, false)
	j := b.joinedLookup("p-1@g.us")
	breakStore(t, b)
	if j("b-1@g.us", false) || j("a-1@g.us", true) {
		t.Fatal("unreadable store counted as joined")
	}
}

func TestJoinedSetFollowsLeave(t *testing.T) {
	b, fk := joinedFixture(t)
	self := types.JID{User: "777", Server: types.DefaultUserServer}
	selfLID := types.JID{User: "778", Device: 3, Server: types.HiddenUserServer}
	// Before a sync, a leave event still wins over the stored row.
	b.storeGroup("b-1@g.us", "Joined", jid("p-1@g.us"), false, false)
	b.handleEvent(&events.GroupInfo{JID: jid("b-1@g.us"), Leave: []types.JID{self}})
	if joinedFlags(t, b)["b-1@g.us"] {
		t.Fatal("left group still joined before the sync")
	}
	if err := b.RefreshGroups(context.Background()); err != nil {
		t.Fatal(err)
	}
	steps := []struct {
		name string
		evt  any
		id   string
		want bool
	}{
		{"left by LID", &events.GroupInfo{JID: jid("b-1@g.us"), Leave: []types.JID{selfLID}}, "b-1@g.us", false},
		{"someone else left", &events.GroupInfo{JID: jid("a-1@g.us"), Leave: []types.JID{jid("1@s.whatsapp.net")}}, "a-1@g.us", true},
		{"joined", &events.JoinedGroup{GroupInfo: *groupInfo("c-1@g.us", "Open", jid("p-1@g.us"), false, false)}, "c-1@g.us", true},
		{"added", &events.GroupInfo{JID: jid("b-1@g.us"), Join: []types.JID{self}}, "b-1@g.us", true},
		{"deleted", &events.GroupInfo{JID: jid("c-1@g.us"), Delete: &types.GroupDelete{}}, "c-1@g.us", false},
		{"not a group", &events.JoinedGroup{GroupInfo: *groupInfo("1@s.whatsapp.net", "", types.EmptyJID, false, false)}, "c-1@g.us", false},
		{"no JID", &events.GroupInfo{Join: []types.JID{self}}, "c-1@g.us", false},
	}
	for _, s := range steps {
		b.handleEvent(s.evt)
		if got := joinedFlags(t, b)[s.id]; got != s.want {
			t.Fatalf("%s: %s joined=%v", s.name, s.id, got)
		}
	}
	if member, known := joinedOf(b.cur()).state("1@s.whatsapp.net"); member || !known {
		t.Fatal("a user JID entered the joined set")
	}
	// Offline: the stored row of a group we left is not joined.
	fk.subGroups = nil
	b.storeGroup("c-1@g.us", "Open", jid("p-1@g.us"), false, false)
	wantFlags(t, "stored after leave", joinedFlags(t, b), map[string]bool{"a-1@g.us": true, "b-1@g.us": true, "c-1@g.us": false})
}

func TestJoinedSetNoSession(t *testing.T) {
	// Without a session the set is a fresh, unkept value.
	j := joinedOf(nil)
	j.set("a@g.us", true)
	if _, known := joinedOf(nil).state("a@g.us"); known {
		t.Fatal("nil session kept state")
	}
	if _, known := joinedOf(noSession).state("a@g.us"); known {
		t.Fatal("noSession kept state")
	}
	j.set("", true)
	if _, known := j.state(""); known {
		t.Fatal("empty JID recorded")
	}
}

func TestToModelCommunityJoined(t *testing.T) {
	in := CommunityDetails{Announcement: &CommunityGroup{JID: "a@g.us", IsAnnouncement: true, IsJoined: true},
		Groups: []CommunityGroup{{JID: "b@g.us", IsJoined: true}, {JID: "c@g.us"}}}
	out := toModelCommunity(in)
	if !out.Announcement.IsJoined || !out.Groups[0].IsJoined || out.Groups[1].IsJoined {
		t.Fatalf("%+v", out)
	}
	if g := (model.CommunityGroup{}); g.IsJoined {
		t.Fatal("zero value joined")
	}
}

func TestCachedCommunityInfoStoreOnly(t *testing.T) {
	ctx := context.Background()
	b, fk := joinedFixture(t)
	b.storeGroup("p-1@g.us", "Stored \xff", types.EmptyJID, true, false)
	b.storeGroup("a-1@g.us", "", jid("p-1@g.us"), false, true)
	b.storeGroup("b-1@g.us", "Joined", jid("p-1@g.us"), false, false)
	b.storeGroup("x-1@g.us", "Elsewhere", jid("q-1@g.us"), false, false)
	d, err := b.CachedCommunityInfo(ctx, "p-1@g.us")
	if err != nil {
		t.Fatal(err)
	}
	if n := fk.count("GetGroupInfo") + fk.count("GetSubGroups") + fk.count("GetJoinedGroups"); n != 0 {
		t.Fatalf("network calls %d", n)
	}
	if d.JID != "p-1@g.us" || d.Name != "Stored �" || d.Announcement == nil || d.Announcement.Name != "Announcements" ||
		!d.Announcement.IsJoined || len(d.Groups) != 1 || d.Groups[0] != (model.CommunityGroup{JID: "b-1@g.us", Name: "Joined", IsJoined: true}) {
		t.Fatalf("cached %+v", d)
	}
	// A group we left stays listed but not joined.
	b.handleEvent(&events.GroupInfo{JID: jid("b-1@g.us"), Delete: &types.GroupDelete{}})
	if d, _ := b.CachedCommunityInfo(ctx, "p-1@g.us"); d.Groups[0].IsJoined {
		t.Fatal("deleted group joined")
	}
	// Unknown community: not found; invalid JIDs: invalid, without I/O.
	if _, err := b.CachedCommunityInfo(ctx, "z-1@g.us"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
	for _, s := range []string{"", "x@@", "@g.us", dm, "1@newsletter", strings.Repeat("1", 10<<10) + "@g.us"} {
		if _, err := b.CachedCommunityInfo(ctx, s); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("%.30q: %v", s, err)
		}
	}
	// Works offline.
	fk.dev.ID = nil
	if d, err := b.CachedCommunityInfo(ctx, "p-1@g.us"); err != nil || d.Name != "Stored �" {
		t.Fatalf("offline %+v %v", d, err)
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := b.CachedCommunityInfo(cctx, "p-1@g.us"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
	breakStore(t, b)
	if _, err := b.CachedCommunityInfo(ctx, "p-1@g.us"); err == nil {
		t.Fatal("store error swallowed")
	}
	_ = b.Close()
	if _, err := b.CachedCommunityInfo(ctx, "p-1@g.us"); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed: %v", err)
	}
}

// TestAnnouncementJoinedWithCommunity pins L3: GetJoinedGroups may omit a
// community's announcement group; it counts as joined whenever the
// community's row is stored (unless a leave was recorded for it).
func TestAnnouncementJoinedWithCommunity(t *testing.T) {
	b, fk := joinedFixture(t)
	fk.joinedGroups = func(context.Context) ([]*types.GroupInfo, error) {
		return []*types.GroupInfo{ // no announcement group
			groupInfo("p-1@g.us", "Club", types.EmptyJID, true, false),
			groupInfo("b-1@g.us", "Joined", jid("p-1@g.us"), false, false),
		}, nil
	}
	// No community row yet: the announcement group is not joined.
	wantFlags(t, "no row", joinedFlags(t, b), map[string]bool{"a-1@g.us": false, "b-1@g.us": false, "c-1@g.us": false})
	if err := b.RefreshGroups(context.Background()); err != nil {
		t.Fatal(err)
	}
	wantFlags(t, "live", joinedFlags(t, b), map[string]bool{"a-1@g.us": true, "b-1@g.us": true, "c-1@g.us": false})
	// Stored links (offline): a stored announcement row is joined too.
	b.storeGroup("a-1@g.us", "", jid("p-1@g.us"), false, true)
	fk.subGroups = nil
	wantFlags(t, "stored", joinedFlags(t, b), map[string]bool{"a-1@g.us": true, "b-1@g.us": true})
	if b.groupLeft(b.cur(), "a-1@g.us") {
		t.Fatal("send guard: announcement group counts as left")
	}
	// A recorded leave wins.
	joinedOf(b.cur()).set("a-1@g.us", false)
	wantFlags(t, "left", joinedFlags(t, b), map[string]bool{"a-1@g.us": false, "b-1@g.us": true})
}
