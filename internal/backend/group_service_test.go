package backend

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

var testSelf = selfIDs{PN: jid("777@s.whatsapp.net"), LID: jid("778@lid")}

func lidCanon(j types.JID) types.JID {
	return canonicalJID(context.Background(), newFakeLIDs("111", "999"), j)
}

func testNames(j types.JID, _ types.GroupParticipant) model.Member {
	names := map[string]string{"999@s.whatsapp.net": "Nine", "555@s.whatsapp.net": "Five\xff"}
	return model.Member{JID: j.String(), Name: names[j.String()], Phone: formatPhone(j)}
}

func participant(j, pn string, admin, super bool) types.GroupParticipant {
	p := types.GroupParticipant{JID: jid(j), IsAdmin: admin, IsSuperAdmin: super}
	if pn != "" {
		p.PhoneNumber = jid(pn)
	}
	return p
}

func TestGroupSelfByMappedPhone(t *testing.T) {
	gi := &types.GroupInfo{JID: jid(group), Participants: []types.GroupParticipant{participant("111@lid", "", true, false)}}
	info := toGroupInfo(gi, selfIDs{PN: jid("999@s.whatsapp.net")}, lidCanon, nil)
	if !info.SelfIsMember || !info.SelfIsAdmin {
		t.Fatalf("missed mapped self: %+v", info)
	}
}

func TestToGroupInfo(t *testing.T) {
	if got := toGroupInfo(nil, testSelf, lidCanon, testNames); !reflect.DeepEqual(got, model.GroupInfo{}) {
		t.Fatalf("nil info %+v", got)
	}
	created := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	gi := &types.GroupInfo{JID: jid(group), OwnerJID: jid("111@lid"), OwnerPN: jid("999@s.whatsapp.net"),
		GroupName: types.GroupName{Name: "Bad\xffName"}, GroupTopic: types.GroupTopic{Topic: "top\xfe"},
		GroupLocked: types.GroupLocked{IsLocked: true}, GroupAnnounce: types.GroupAnnounce{IsAnnounce: true},
		GroupEphemeral:    types.GroupEphemeral{IsEphemeral: true, DisappearingTimer: 86400},
		GroupLinkedParent: types.GroupLinkedParent{LinkedParentJID: jid("p-1@g.us")},
		GroupIsDefaultSub: types.GroupIsDefaultSub{IsDefaultSubGroup: true}, GroupCreated: created,
		Participants: []types.GroupParticipant{
			participant("222@lid", "", false, false),                   // unmapped LID stays a LID
			participant("111@lid", "999@s.whatsapp.net", false, false), // LID with PN
			participant("555@s.whatsapp.net", "", true, true),          // super admin
			participant("778@lid", "777@s.whatsapp.net", true, false),  // ourselves by LID
			participant("999@s.whatsapp.net", "", true, false),         // listed again by PN: merged
			{}, // empty JID: skipped
		}}
	got := toGroupInfo(gi, testSelf, lidCanon, testNames)
	want := model.GroupInfo{JID: group, Name: "Bad�Name", Topic: "top�", OwnerJID: "999@s.whatsapp.net",
		CreatedAt: created, Locked: true, Announce: true, ParentJID: "p-1@g.us", IsDefaultSub: true,
		ParticipantCount: 4, SelfIsAdmin: true, SelfIsMember: true, DisappearingTimer: 24 * time.Hour,
		Members: []model.Member{
			{JID: "555@s.whatsapp.net", Name: "Five�", Phone: "+555", IsAdmin: true, IsSuperAdmin: true},
			{JID: "999@s.whatsapp.net", Name: "Nine", Phone: "+999", IsAdmin: true},
			{JID: "777@s.whatsapp.net", Phone: formatPhone(jid("777@s.whatsapp.net")), IsAdmin: true},
			{JID: "222@lid"},
		}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("toGroupInfo\n got %+v\nwant %+v", got, want)
	}

	// Owner without PN is canonicalised; deleted topic; count from the server;
	// self by PN only and not admin; no name lookup.
	gi2 := &types.GroupInfo{JID: jid("1-2@g.us"), OwnerJID: jid("111:4@lid"), ParticipantCount: 300,
		GroupTopic:   types.GroupTopic{Topic: "old", TopicDeleted: true},
		GroupParent:  types.GroupParent{IsParent: true},
		Participants: []types.GroupParticipant{participant("777:5@s.whatsapp.net", "", false, false)}}
	got = toGroupInfo(gi2, testSelf, lidCanon, nil)
	if got.OwnerJID != "999@s.whatsapp.net" || got.Topic != "" || got.ParticipantCount != 300 || !got.IsParent ||
		!got.SelfIsMember || got.SelfIsAdmin || len(got.Members) != 1 || got.Members[0].Name != "" || got.DisappearingTimer != 0 {
		t.Fatalf("second info %+v", got)
	}
	// Not a member, no owner, no self JIDs at all.
	got = toGroupInfo(&types.GroupInfo{JID: jid("1-3@g.us")}, selfIDs{}, lidCanon, testNames)
	if got.SelfIsMember || got.OwnerJID != "" || got.ParticipantCount != 0 || len(got.Members) != 0 {
		t.Fatalf("empty group %+v", got)
	}
}

func TestToGroupInfoLarge(t *testing.T) {
	gi := &types.GroupInfo{JID: jid(group)}
	for i := range 1024 {
		gi.Participants = append(gi.Participants, participant(fmt.Sprintf("%d@s.whatsapp.net", 10000+i), "", i%100 == 0, i == 0))
	}
	got := toGroupInfo(gi, testSelf, lidCanon, testNames)
	if len(got.Members) != 1024 || got.ParticipantCount != 1024 || !got.Members[0].IsSuperAdmin {
		t.Fatalf("large group: %d members, count %d", len(got.Members), got.ParticipantCount)
	}
	for i, m := range got.Members {
		if wantAdmin := i < 11; m.IsAdmin != wantAdmin {
			t.Fatalf("member %d admin=%v", i, m.IsAdmin)
		}
	}
}

func TestDisappearingOf(t *testing.T) {
	day, week, q := 24*time.Hour, 7*24*time.Hour, 90*24*time.Hour
	for _, c := range []struct {
		on   bool
		secs uint32
		want time.Duration
	}{
		{false, 86400, 0}, {true, 0, 0}, {true, 86400, day}, {true, 604800, week}, {true, 7776000, q},
		{true, 1, day}, {true, 5 * 86400, week}, {true, 60 * 86400, q}, {true, 4294967295, q}, {true, 3*86400 + 43200, day},
	} {
		if got := disappearingOf(c.on, c.secs); got != c.want {
			t.Errorf("disappearingOf(%v, %d) = %v, want %v", c.on, c.secs, got, c.want)
		}
	}
	if absDur(-time.Second) != time.Second || absDur(time.Second) != time.Second {
		t.Fatal("absDur")
	}
}

func TestSortGroupMembers(t *testing.T) {
	in := []model.Member{
		{JID: "9@s.whatsapp.net", Phone: "+9"},
		{JID: "8@lid"},
		{JID: "1@s.whatsapp.net", Name: "zeynep", Phone: "+1"},
		{JID: "2@s.whatsapp.net", Name: "İsmail", Phone: "+2"},
		{JID: "3@s.whatsapp.net", Name: "ısık", Phone: "+3"},
		{JID: "4@s.whatsapp.net", Name: "अमित", Phone: "+4"},
		{JID: "5@s.whatsapp.net", Name: "😀 Smile", Phone: "+5"},
		{JID: "6@s.whatsapp.net", Name: "Bob", Phone: "+6", IsAdmin: true},
		{JID: "7@s.whatsapp.net", Name: "alice", Phone: "+7", IsAdmin: true},
		{JID: "0@s.whatsapp.net", Name: "Owner", Phone: "+0", IsAdmin: true, IsSuperAdmin: true},
		{JID: "a@s.whatsapp.net", Name: "Same", Phone: "+11"},
		{JID: "b@s.whatsapp.net", Name: "same", Phone: "+10"},
		{JID: "c@lid", Name: "  ", Phone: ""},
		{JID: "d@s.whatsapp.net", Name: "عمر", Phone: "+12"},
	}
	orig := fmt.Sprint(in)
	got := sortGroupMembers(in)
	var ids []string
	for _, m := range got {
		ids = append(ids, m.JID)
	}
	want := "0@s.whatsapp.net 7@s.whatsapp.net 6@s.whatsapp.net 2@s.whatsapp.net b@s.whatsapp.net a@s.whatsapp.net " +
		"1@s.whatsapp.net 3@s.whatsapp.net d@s.whatsapp.net 4@s.whatsapp.net 5@s.whatsapp.net 8@lid c@lid 9@s.whatsapp.net"
	if strings.Join(ids, " ") != want {
		t.Fatalf("order\n got %s\nwant %s", strings.Join(ids, " "), want)
	}
	if fmt.Sprint(in) != orig {
		t.Fatal("input modified")
	}
	if sortGroupMembers(nil) != nil || len(sortGroupMembers([]model.Member{})) != 0 {
		t.Fatal("empty input")
	}
	// Equal keys keep their order (stable).
	same := []model.Member{{JID: "x", Name: "A"}, {JID: "x", Name: "a"}}
	if s := sortGroupMembers(same); s[0].Name != "A" || s[1].Name != "a" {
		t.Fatalf("unstable %+v", s)
	}
}

func TestParseGroupJID(t *testing.T) {
	for _, bad := range []string{"", "x@@", group[:3], dm, "111@lid", "1@newsletter", "status@broadcast", "@g.us",
		strings.Repeat("1", 10*1024) + "@g.us", "garbage"} {
		if _, err := parseGroupJID(bad); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("parseGroupJID(%.40q) = %v", bad, err)
		}
	}
	if j, err := parseGroupJID(group); err != nil || j.String() != group {
		t.Fatalf("valid group: %v %v", j, err)
	}
}

func TestSelfIDs(t *testing.T) {
	if (selfIDs{}).has(jid(dm)) || testSelf.has(types.EmptyJID) || !testSelf.has(jid("778:9@lid")) || testSelf.has(jid(dm)) {
		t.Fatal("has")
	}
	if s := (selfIDs{PN: jid("777@s.whatsapp.net")}).strings(); len(s) != 1 {
		t.Fatalf("strings %v", s)
	}
	b := backendWithClient(nil)
	if s := b.self(); !s.PN.IsEmpty() || !s.LID.IsEmpty() {
		t.Fatalf("self without client %+v", s)
	}
	fk := newFakeWA().pair()
	fk.dev.LID = types.EmptyJID
	if s := backendWithClient(fk).self(); s.PN.String() != "777@s.whatsapp.net" || !s.LID.IsEmpty() {
		t.Fatalf("self without LID %+v", s)
	}
}

// groupWith returns a group info getter answering for group with members.
func groupWith(name string, ps ...types.GroupParticipant) func(context.Context, types.JID) (*types.GroupInfo, error) {
	return func(_ context.Context, j types.JID) (*types.GroupInfo, error) {
		return &types.GroupInfo{JID: j, GroupName: types.GroupName{Name: name}, Participants: ps}, nil
	}
}

func TestGroupDetailsCached(t *testing.T) {
	b, g, clk := newGroupFake(t)
	ctx := context.Background()
	g.groupInfo = groupWith("G", participant("778@lid", "777@s.whatsapp.net", true, false), participant("555@s.whatsapp.net", "", false, false))
	info, err := b.GroupDetails(ctx, group)
	if err != nil || info.Name != "G" || !info.SelfIsAdmin || !info.SelfIsMember || len(info.Members) != 2 {
		t.Fatalf("details %+v %v", info, err)
	}
	info.Members[0].Name = "mutated" // the caller's copy is its own
	clk.add(groupDetailsTTL - time.Second)
	again, err := b.GroupDetails(ctx, group)
	if err != nil || g.count("GetGroupInfo") != 1 || again.Members[0].Name == "mutated" {
		t.Fatalf("cached: calls %d %+v %v", g.count("GetGroupInfo"), again, err)
	}
	clk.add(time.Second) // TTL reached
	if _, err := b.GroupDetails(ctx, group); err != nil || g.count("GetGroupInfo") != 2 {
		t.Fatalf("after TTL: calls %d %v", g.count("GetGroupInfo"), err)
	}
	// A group notification invalidates the cache.
	b.handleEvent(&events.GroupInfo{JID: jid(group), Topic: &types.GroupTopic{Topic: "t"}})
	if _, err := b.GroupDetails(ctx, group); err != nil || g.count("GetGroupInfo") != 3 {
		t.Fatalf("after hook: calls %d %v", g.count("GetGroupInfo"), err)
	}
	// A clock going backwards does not serve the future entry.
	clk.add(-time.Hour)
	if _, err := b.GroupDetails(ctx, group); err != nil || g.count("GetGroupInfo") != 4 {
		t.Fatalf("clock back: calls %d %v", g.count("GetGroupInfo"), err)
	}
}

func TestGroupDetailsNotInGroup(t *testing.T) {
	b, g, _ := newGroupFake(t)
	b.handleEvent(msgEvent(group, dm, "m1", false, t0, text("hi")))
	b.storeGroup(group, "Stored", types.EmptyJID, false, false)
	g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) {
		return nil, fmt.Errorf("wrapped: %w", whatsmeow.ErrNotInGroup)
	}
	info, err := b.GroupDetails(context.Background(), group)
	if err != nil || info.JID != group || info.Name != "Stored" || info.SelfIsMember || info.SelfIsAdmin {
		t.Fatalf("not in group %+v %v", info, err)
	}
	if _, admin, known := b.admins().selfState(group); admin || !known {
		t.Fatal("self state not recorded")
	}
}

func TestGroupDetailsNotFound(t *testing.T) {
	b, g, _ := newGroupFake(t)
	g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) { return nil, whatsmeow.ErrGroupNotFound }
	if _, err := b.GroupDetails(context.Background(), group); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("not found: %v", err)
	}
	g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) { return nil, nil }
	if _, err := b.GroupDetails(context.Background(), group); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("nil info: %v", err)
	}
	boom := errors.New("rate limited")
	g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) { return nil, boom }
	if _, err := b.GroupDetails(context.Background(), group); !errors.Is(err, boom) {
		t.Fatalf("online error: %v", err)
	}
}

func TestGroupDetailsInvalidJID(t *testing.T) {
	b, g, _ := newGroupFake(t)
	for _, bad := range []string{"", "garbage", dm, "111@lid", "1@newsletter", "status@broadcast", strings.Repeat("x", 10*1024)} {
		if _, err := b.GroupDetails(context.Background(), bad); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("GroupDetails(%.30q) = %v", bad, err)
		}
	}
	if g.count("GetGroupInfo") != 0 {
		t.Fatal("network used for invalid JIDs")
	}
}

func TestGroupDetailsOffline(t *testing.T) {
	b, g, clk := newGroupFake(t)
	ctx := context.Background()
	g.setConnected(false)
	g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) { return nil, whatsmeow.ErrNotConnected }
	if _, err := b.GroupDetails(ctx, group); !errors.Is(err, whatsmeow.ErrNotConnected) {
		t.Fatalf("offline without cache: %v", err)
	}
	g.setConnected(true)
	g.groupInfo = groupWith("Online", participant("555@s.whatsapp.net", "", true, false))
	if _, err := b.GroupDetails(ctx, group); err != nil {
		t.Fatal(err)
	}
	clk.add(2 * groupDetailsTTL)
	g.setConnected(false)
	g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) { return nil, whatsmeow.ErrNotConnected }
	info, err := b.GroupDetails(ctx, group)
	if err != nil || info.Name != "Online" || len(info.Members) != 1 {
		t.Fatalf("stale fallback %+v %v", info, err)
	}
	// Unpaired: ErrNotReady, no network.
	u, _ := newTestBackend(t)
	if _, err := u.GroupDetails(ctx, group); !errors.Is(err, ErrNotReady) {
		t.Fatalf("unpaired: %v", err)
	}
}

func TestGroupDetailsCtxAndClosed(t *testing.T) {
	b, g, _ := newGroupFake(t)
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := b.GroupDetails(cancelled, group); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
	ctx, stop := context.WithCancel(context.Background())
	g.groupInfo = func(c context.Context, _ types.JID) (*types.GroupInfo, error) {
		stop()
		<-c.Done()
		return nil, errors.New("iq aborted")
	}
	if _, err := b.GroupDetails(ctx, group); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled mid-flight: %v", err)
	}
	_ = b.Close()
	if _, err := b.GroupDetails(context.Background(), group); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed: %v", err)
	}
	if err := b.LeaveGroup(context.Background(), group); !errors.Is(err, ErrClosed) {
		t.Fatalf("leave closed: %v", err)
	}
}

func TestGroupDetailsStoresRename(t *testing.T) {
	b, g, clk := newGroupFake(t)
	b.storeGroup(group, "Old", jid("p-1@g.us"), false, true)
	drain(b)
	g.groupInfo = func(_ context.Context, j types.JID) (*types.GroupInfo, error) {
		return &types.GroupInfo{JID: j, GroupName: types.GroupName{Name: "New"},
			GroupLinkedParent: types.GroupLinkedParent{LinkedParentJID: jid("p-1@g.us")},
			GroupIsDefaultSub: types.GroupIsDefaultSub{IsDefaultSubGroup: true}}, nil
	}
	if _, err := b.GroupDetails(context.Background(), group); err != nil {
		t.Fatal(err)
	}
	if c := mustChat(t, b, group); c.Name != "New" || c.ParentJID != "p-1@g.us" || !c.IsDefaultSub {
		t.Fatalf("renamed chat %+v", c)
	}
	if evs := ofType(drain(b), model.EventChatUpdate); len(evs) != 1 || evs[0].Chat.Name != "New" {
		t.Fatalf("rename events %+v", evs)
	}
	clk.add(groupDetailsTTL)
	if _, err := b.GroupDetails(context.Background(), group); err != nil {
		t.Fatal(err)
	}
	if evs := drain(b); len(evs) != 0 {
		t.Fatalf("unchanged name published %+v", evs)
	}
}

func TestLeaveGroup(t *testing.T) {
	b, g, _ := newGroupFake(t)
	b.handleEvent(msgEvent(group, dm, "m1", false, t0, text("hi")))
	b.storeGroup(group, "Team", types.EmptyJID, false, false)
	g.groupInfo = groupWith("Team", participant("777@s.whatsapp.net", "", true, false))
	if _, err := b.GroupDetails(context.Background(), group); err != nil {
		t.Fatal(err)
	}
	drain(b)
	var left types.JID
	g.leave = func(_ context.Context, j types.JID) error { left = j; return nil }
	if err := b.LeaveGroup(context.Background(), group); err != nil {
		t.Fatal(err)
	}
	if left.String() != group {
		t.Fatalf("left %v", left)
	}
	evs := drain(b)
	if len(evs) != 2 || evs[0].Type != model.EventGroupUpdate || evs[0].ChatID != group || evs[0].Group == nil ||
		evs[0].Group.SelfIsMember || evs[0].Group.SelfIsAdmin || evs[0].Group.Name != "Team" ||
		evs[1].Type != model.EventChatUpdate || evs[1].ChatID != group {
		t.Fatalf("leave events %+v", evs)
	}
	info, err := b.GroupDetails(context.Background(), group)
	if err != nil || info.SelfIsMember || g.count("GetGroupInfo") != 1 {
		t.Fatalf("after leave %+v %v (calls %d)", info, err, g.count("GetGroupInfo"))
	}
	if admin := adminMayRevoke(b, group, dm, "777@s.whatsapp.net"); admin {
		t.Fatal("still admin after leaving")
	}
	// Leaving a group never cached: base from the store.
	const other = "9-9@g.us"
	if err := b.LeaveGroup(context.Background(), other); err != nil {
		t.Fatal(err)
	}
	if evs := ofType(drain(b), model.EventGroupUpdate); len(evs) != 1 || evs[0].Group.JID != other || evs[0].Group.SelfIsMember {
		t.Fatalf("uncached leave %+v", evs)
	}
}

func TestLeaveGroupErrors(t *testing.T) {
	b, g, _ := newGroupFake(t)
	ctx := context.Background()
	for _, bad := range []string{"", dm, "garbage", "1@newsletter"} {
		if err := b.LeaveGroup(ctx, bad); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("LeaveGroup(%q) = %v", bad, err)
		}
	}
	boom := errors.New("forbidden")
	g.leave = func(context.Context, types.JID) error { return boom }
	if err := b.LeaveGroup(ctx, group); !errors.Is(err, boom) {
		t.Fatalf("network error: %v", err)
	}
	if evs := drain(b); len(evs) != 0 {
		t.Fatalf("events after failure %+v", evs)
	}
	setClient(b, g.fakeWA) // a client without waGroupClient
	if err := b.LeaveGroup(ctx, group); !errors.Is(err, model.ErrUnsupported) {
		t.Fatalf("unsupported: %v", err)
	}
	u, _ := newTestBackend(t)
	if err := u.LeaveGroup(ctx, group); !errors.Is(err, ErrNotReady) {
		t.Fatalf("offline: %v", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := b.LeaveGroup(cancelled, group); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
}

func TestGroupClient(t *testing.T) {
	if _, err := groupClient(nil); !errors.Is(err, model.ErrUnsupported) {
		t.Fatal("nil client")
	}
	if _, err := groupClient(newFakeWA()); !errors.Is(err, model.ErrUnsupported) {
		t.Fatal("plain fake")
	}
	if gc, err := groupClient(&groupFakeWA{fakeWA: newFakeWA()}); err != nil || gc == nil {
		t.Fatal("group fake")
	}
}

func TestStoreGroupNameBrokenStore(t *testing.T) {
	b, _ := newTestBackend(t)
	_ = b.st().Close()
	b.storeGroupName(group, "x") // logged, no panic
}

func TestStoredNameAndClock(t *testing.T) {
	b := backendWithClient(nil)
	if b.storedName(group) != "" {
		t.Fatal("stored name without store")
	}
	if d := time.Since(b.clock()); d < 0 || d > time.Minute {
		t.Fatal("default clock")
	}
}
