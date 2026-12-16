package backend

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

func jidPtr(s string) *types.JID { j := jid(s); return &j }

func TestGroupEventHookMetadata(t *testing.T) {
	b, g, _ := newGroupFake(t)
	b.storeGroup(group, "Old", jid("p-1@g.us"), false, true)
	g.groupInfo = groupWith("Old")
	if _, err := b.GroupDetails(context.Background(), group); err != nil {
		t.Fatal(err)
	}
	drain(b)
	b.handleEvent(&events.GroupInfo{JID: jid(group), Name: &types.GroupName{Name: "New \xff"}})
	evs := drain(b)
	if len(evs) != 2 || evs[0].Type != model.EventChatUpdate || evs[0].Chat.Name != "New �" ||
		evs[1].Type != model.EventGroupUpdate || evs[1].ChatID != group || evs[1].Group != nil {
		t.Fatalf("rename events %+v", evs)
	}
	if c := mustChat(t, b, group); c.ParentJID != "p-1@g.us" || !c.IsDefaultSub || c.Name != "New �" {
		t.Fatalf("rename lost the community link %+v", c)
	}
	if _, ok := b.admins().details(group, b.clock()); ok {
		t.Fatal("details not invalidated")
	}
	// Same name, topic only: only EventGroupUpdate.
	b.handleEvent(&events.GroupInfo{JID: jid(group), Name: &types.GroupName{Name: "New \xff"}, Topic: &types.GroupTopic{Topic: "x"}})
	if evs := drain(b); len(evs) != 1 || evs[0].Type != model.EventGroupUpdate {
		t.Fatalf("topic events %+v", evs)
	}
	// Rename of a group never stored: stored as a plain group.
	b.handleEvent(&events.GroupInfo{JID: jid("5-5@g.us"), Name: &types.GroupName{Name: "Fresh"}})
	if c := mustChat(t, b, "5-5@g.us"); c.Name != "Fresh" || c.Kind != model.ChatGroup {
		t.Fatalf("fresh %+v", c)
	}
	drain(b)
	// Non-group JIDs are ignored.
	b.handleEvent(&events.GroupInfo{JID: jid(dm), Name: &types.GroupName{Name: "x"}})
	b.handleEvent(&events.GroupInfo{JID: jid("@g.us")})
	b.handleEvent(&events.JoinedGroup{GroupInfo: types.GroupInfo{JID: jid(dm)}})
	if evs := drain(b); len(evs) != 0 {
		t.Fatalf("non-group events %+v", evs)
	}
}

func TestGroupEventHookParticipants(t *testing.T) {
	b, g, _ := newGroupFake(t)
	g.groupInfo = groupWith("G", participant("111@lid", "", false, false), participant("555@s.whatsapp.net", "", true, false))
	if _, err := b.GroupDetails(context.Background(), group); err != nil {
		t.Fatal(err)
	}
	b.handleEvent(&events.GroupInfo{JID: jid(group), Promote: []types.JID{jid("111:3@lid")}, Demote: []types.JID{jid("555@s.whatsapp.net")},
		Join: []types.JID{jid("444@s.whatsapp.net"), {}}, Leave: []types.JID{jid("333@s.whatsapp.net")}})
	for j, want := range map[string]bool{"999@s.whatsapp.net": true, "555@s.whatsapp.net": false, "444@s.whatsapp.net": false, "333@s.whatsapp.net": false} {
		if admin, known := b.admins().isAdmin(group, j); admin != want || !known {
			t.Errorf("isAdmin(%s) = %v %v", j, admin, known)
		}
	}
	if evs := ofType(drain(b), model.EventGroupUpdate); len(evs) != 1 || evs[0].Group != nil {
		t.Fatalf("participant events %+v", evs)
	}
	// We get promoted (by LID).
	b.handleEvent(&events.GroupInfo{JID: jid(group), Promote: []types.JID{jid("778@lid")}})
	if _, admin, _ := b.admins().selfState(group); !admin {
		t.Fatal("self promotion missed")
	}
}

func TestGroupEventSelfRemoved(t *testing.T) {
	b, g, _ := newGroupFake(t)
	b.storeGroup(group, "Team", types.EmptyJID, false, false)
	g.groupInfo = groupWith("Team", participant("778@lid", "777@s.whatsapp.net", true, false))
	if info, err := b.GroupDetails(context.Background(), group); err != nil || !info.SelfIsMember {
		t.Fatal(info, err)
	}
	drain(b)
	b.handleEvent(&events.GroupInfo{JID: jid(group), Sender: jidPtr("555@s.whatsapp.net"), Leave: []types.JID{jid("778:2@lid")}})
	evs := ofType(drain(b), model.EventGroupUpdate)
	if len(evs) != 1 || evs[0].Group == nil || evs[0].Group.SelfIsMember || evs[0].Group.SelfIsAdmin || evs[0].Group.Name != "Team" {
		t.Fatalf("removal events %+v", evs)
	}
	if info, err := b.GroupDetails(context.Background(), group); err != nil || info.SelfIsMember || g.count("GetGroupInfo") != 1 {
		t.Fatalf("after removal %+v %v", info, err)
	}
	// A deleted group reads the same, even uncached.
	b.handleEvent(&events.GroupInfo{JID: jid("7-7@g.us"), Delete: &types.GroupDelete{Deleted: true}})
	if evs := ofType(drain(b), model.EventGroupUpdate); len(evs) != 1 || evs[0].Group == nil || evs[0].Group.SelfIsMember {
		t.Fatalf("delete events %+v", evs)
	}
}

func TestJoinedGroupHook(t *testing.T) {
	b, _, _ := newGroupFake(t)
	gi := types.GroupInfo{JID: jid(group), GroupName: types.GroupName{Name: "Joined"},
		GroupLinkedParent: types.GroupLinkedParent{LinkedParentJID: jid("p-1@g.us")},
		Participants:      []types.GroupParticipant{participant("555@s.whatsapp.net", "", true, true)}}
	b.handleEvent(&events.JoinedGroup{Reason: "invite", GroupInfo: gi})
	if c := mustChat(t, b, group); c.Name != "Joined" || c.ParentJID != "p-1@g.us" || c.Kind != model.ChatGroup {
		t.Fatalf("joined chat %+v", c)
	}
	evs := drain(b)
	if len(evs) != 3 || evs[0].Type != model.EventGroupUpdate || evs[0].Group == nil || !evs[0].Group.SelfIsMember ||
		evs[0].Group.Name != "Joined" || evs[1].Type != model.EventChatListRefresh ||
		evs[2].Type != model.EventNewMessage || evs[2].Message.Kind != model.KindGroupNotice ||
		evs[2].Message.Text != "You joined using this group's invite link" {
		t.Fatalf("joined events %+v", evs)
	}
	if admin, known := b.admins().isAdmin(group, "555@s.whatsapp.net"); !admin || !known {
		t.Fatal("joined admins not cached")
	}
}

func TestJoinedGroupMissingOwnParticipant(t *testing.T) {
	b, g, _ := newGroupFake(t)
	ctx := context.Background()
	partial := &types.GroupInfo{JID: jid(group), ParticipantCount: 42,
		Participants: []types.GroupParticipant{participant("555@s.whatsapp.net", "", true, false)}}
	g.joinedGroups = func(context.Context) ([]*types.GroupInfo, error) { return []*types.GroupInfo{partial}, nil }
	g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) { return partial, nil }
	// A lookup can finish before the initial joined list arrives.
	b.admins().markLeft(group, "Team", b.clock())
	drain(b)
	if err := b.RefreshGroups(ctx); err != nil {
		t.Fatal(err)
	}
	if updates := ofType(drain(b), model.EventGroupUpdate); len(updates) != 1 || updates[0].ChatID != group {
		t.Fatalf("open chat did not get a membership refresh: %+v", updates)
	}
	info, err := b.GroupDetails(ctx, group)
	if err != nil || !info.SelfIsMember || info.SelfIsAdmin || g.count("GetGroupInfo") != 1 {
		t.Fatalf("partial details: %+v, %v", info, err)
	}
	r, err := b.roster(ctx, group, 0)
	if err != nil || !r.SelfMember || r.SelfAdmin {
		t.Fatalf("roster replaced confirmed membership: %+v, %v", r, err)
	}
	// An explicit removal still supersedes the earlier positive result.
	g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) { return nil, whatsmeow.ErrNotInGroup }
	b.admins().invalidate(group)
	if left, err := b.GroupDetails(ctx, group); err != nil || left.SelfIsMember || !b.groupLeft(b.cur(), group) {
		t.Fatalf("explicit removal ignored: %+v, %v", left, err)
	}
}

func TestSyncGroupsFillsAdmins(t *testing.T) {
	b, g, _ := newGroupFake(t)
	g.joinedGroups = func(context.Context) ([]*types.GroupInfo, error) {
		return []*types.GroupInfo{{JID: jid(group), GroupName: types.GroupName{Name: "G"},
			Participants: []types.GroupParticipant{participant("555@s.whatsapp.net", "", true, false), participant("777@s.whatsapp.net", "", false, false)}}}, nil
	}
	if err := b.RefreshGroups(context.Background()); err != nil {
		t.Fatal(err)
	}
	if admin, known := b.admins().isAdmin(group, "555@s.whatsapp.net"); !admin || !known {
		t.Fatal("sync did not fill the admin cache")
	}
	info, err := b.GroupDetails(context.Background(), group)
	if err != nil || info.Name != "G" || !info.SelfIsMember || info.SelfIsAdmin || g.count("GetGroupInfo") != 0 {
		t.Fatalf("details after sync %+v %v (calls %d)", info, err, g.count("GetGroupInfo"))
	}
}

// seedGroup stores messages a..d by author 444 in group "G".
func seedGroup(t *testing.T, b *Backend) {
	t.Helper()
	for _, id := range []string{"a", "b", "c", "d"} {
		b.handleEvent(msgEvent(group, "444@s.whatsapp.net", id, false, t0, text("msg "+id)))
	}
	b.storeGroup(group, "G", types.EmptyJID, false, false)
	drain(b)
}

// cacheGroup caches group with admins 555, 556 (super), 999 and
// ourselves, and the member 666.
func cacheGroup(b *Backend) {
	b.admins().setFromInfo(group, model.GroupInfo{JID: group, SelfIsMember: true, SelfIsAdmin: true, Members: []model.Member{
		{JID: "555@s.whatsapp.net", IsAdmin: true}, {JID: "556@s.whatsapp.net", IsAdmin: true, IsSuperAdmin: true},
		{JID: "666@s.whatsapp.net"}, {JID: "999@s.whatsapp.net", IsAdmin: true}, {JID: "777@s.whatsapp.net", IsAdmin: true},
	}}, b.clock())
}

func TestRevokeAuthorizer(t *testing.T) {
	b, g, _ := newGroupFake(t)
	cacheGroup(b)
	for _, c := range []struct {
		chat, revoker string
		want          bool
	}{
		{group, "555@s.whatsapp.net", true},
		{group, "556@s.whatsapp.net", true}, // super admin
		{group, "666@s.whatsapp.net", false},
		{group, "111@lid", true},             // LID of the admin 999
		{group, "778@lid", true},             // ourselves (admin) by LID
		{group, "123@s.whatsapp.net", false}, // known non-member
		{group, "", false},
		{group, "x@@", false},
		{dm, "555@s.whatsapp.net", false}, // direct chats never
		{"x@@", "555@s.whatsapp.net", false},
		{"9-9@g.us", "555@s.whatsapp.net", false}, // unknown group
	} {
		if got := adminMayRevoke(b, c.chat, "444@s.whatsapp.net", c.revoker); got != c.want {
			t.Errorf("adminMayRevoke(%s, %s) = %v", c.chat, c.revoker, got)
		}
	}
	// Through the handler: admins' revokes apply, others' do not.
	seedGroup(t, b)
	b.handleEvent(msgEvent(group, "666@s.whatsapp.net", "r1", false, t0, revokeOf("a")))
	b.handleEvent(msgEvent(group, "555@s.whatsapp.net", "r2", false, t0, revokeOf("b")))
	b.handleEvent(msgEvent(group, "111:2@lid", "r3", false, t0, revokeOf("c")))
	waitTasks(b)
	if mustMsg(t, b, group, "a").Deleted || !mustMsg(t, b, group, "b").Deleted || !mustMsg(t, b, group, "c").Deleted {
		t.Fatal("admin revoke outcome")
	}
	if evs := ofType(drain(b), model.EventMessageDeleted); len(evs) != 2 {
		t.Fatalf("delete events %+v", evs)
	}
	if g.count("GetGroupInfo") != 0 {
		t.Fatal("known admins fetched")
	}
}

func TestRevokeDeferredApplyOnce(t *testing.T) {
	withExtHooks(t)
	var (
		mu  sync.Mutex
		ops []string
	)
	registerOpAppliedHook(func(_ *Backend, _ *session, op appliedOp) {
		mu.Lock()
		ops = append(ops, fmt.Sprintf("%d:%s:%v", op.Kind, op.TargetID, op.Live))
		mu.Unlock()
	})
	b, g, _ := newGroupFake(t)
	seedGroup(t, b)
	g.groupInfo = groupWith("G", participant("555@s.whatsapp.net", "", true, false), participant("666@s.whatsapp.net", "", false, false))

	// Cold cache, admin revoker: applied in the background, exactly once,
	// even when the revoke is redelivered while the check runs.
	release := make(chan struct{})
	answer := g.groupInfo
	g.groupInfo = func(ctx context.Context, j types.JID) (*types.GroupInfo, error) {
		<-release
		return answer(ctx, j)
	}
	b.handleEvent(msgEvent(group, "555@s.whatsapp.net", "r1", false, t0, revokeOf("a")))
	b.handleEvent(msgEvent(group, "555@s.whatsapp.net", "r1b", false, t0, revokeOf("a"))) // redelivered
	close(release)
	waitTasks(b)
	g.groupInfo = answer
	if !mustMsg(t, b, group, "a").Deleted {
		t.Fatal("deferred revoke not applied")
	}
	evs := drain(b)
	if del := ofType(evs, model.EventMessageDeleted); len(del) != 1 || del[0].MessageIDs[0] != "a" {
		t.Fatalf("delete events %+v", evs)
	}
	if len(ofType(evs, model.EventChatUpdate)) != 1 {
		t.Fatalf("chat update %+v", evs)
	}
	if n := g.count("GetGroupInfo"); n != 1 {
		t.Fatalf("group fetches %d", n)
	}
	mu.Lock()
	if fmt.Sprint(ops) != fmt.Sprintf("[%d:a:true]", opRevoke) {
		t.Fatalf("op hooks %v", ops)
	}
	mu.Unlock()

	// Non-admin: nothing (now known, so no further fetch).
	forget := func() { // a cold cache again
		c := b.admins()
		c.mu.Lock()
		delete(c.groups, group)
		delete(c.infos, group)
		c.mu.Unlock()
	}
	forget()
	b.handleEvent(msgEvent(group, "666@s.whatsapp.net", "r2", false, t0, revokeOf("b")))
	waitTasks(b)
	b.handleEvent(msgEvent(group, "666@s.whatsapp.net", "r2b", false, t0, revokeOf("b")))
	waitTasks(b)
	if mustMsg(t, b, group, "b").Deleted || len(drain(b)) != 0 || g.count("GetGroupInfo") != 2 {
		t.Fatalf("non-admin revoke: fetches %d", g.count("GetGroupInfo"))
	}

	// Target missing or already deleted, or own revoke: no background check.
	forget()
	b.handleEvent(msgEvent(group, "555@s.whatsapp.net", "r3", false, t0, revokeOf("missing")))
	b.handleEvent(msgEvent(group, "555@s.whatsapp.net", "r4", false, t0, revokeOf("a")))
	b.handleEvent(msgEvent(group, "444@s.whatsapp.net", "r5", false, t0, revokeOf("c")))
	b.handleEvent(msgEvent(group, "555@s.whatsapp.net", "r6", false, t0, editOf("d", "x")))
	waitTasks(b)
	if g.count("GetGroupInfo") != 2 || !mustMsg(t, b, group, "c").Deleted {
		t.Fatalf("needless fetches %d", g.count("GetGroupInfo"))
	}
	drain(b)

	// Offline: nothing to check with, no background task.
	forget()
	fetches := g.count("GetGroupInfo")
	g.setConnected(false)
	b.handleEvent(msgEvent(group, "555@s.whatsapp.net", "r7", false, t0, revokeOf("d")))
	waitTasks(b)
	g.setConnected(true)
	// The check fails: undecided, the claim is released and a later revoke retries.
	g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) { return nil, errors.New("rate-overlimit") }
	b.handleEvent(msgEvent(group, "555@s.whatsapp.net", "r7b", false, t0, revokeOf("d")))
	waitTasks(b)
	if mustMsg(t, b, group, "d").Deleted || g.count("GetGroupInfo") != fetches+1 {
		t.Fatalf("applied while undecided (fetches %d)", g.count("GetGroupInfo")-fetches)
	}
	g.groupInfo = groupWith("G", participant("555@s.whatsapp.net", "", true, false))
	b.handleEvent(msgEvent(group, "555@s.whatsapp.net", "r8", false, t0, revokeOf("d")))
	waitTasks(b)
	if !mustMsg(t, b, group, "d").Deleted || len(ofType(drain(b), model.EventMessageDeleted)) != 1 {
		t.Fatal("retry after offline")
	}
}

func TestCheckAdminRevokeGuards(t *testing.T) {
	b, g, _ := newGroupFake(t)
	seedGroup(t, b)
	g.groupInfo = groupWith("G", participant("555@s.whatsapp.net", "", true, false))
	c := convert(msgEvent(group, "555@s.whatsapp.net", "r", false, t0, revokeOf("a")).Info, revokeOf("a"), b.canon)
	// A replaced session: nothing applied.
	b.checkAdminRevoke(&session{}, b.admins(), c)
	if mustMsg(t, b, group, "a").Deleted {
		t.Fatal("applied for another session")
	}
	// Already deleted by the time the check finishes.
	if err := b.st().MarkDeleted(group, "a"); err != nil {
		t.Fatal(err)
	}
	b.checkAdminRevoke(b.cur(), b.admins(), c)
	if evs := drain(b); len(evs) != 0 {
		t.Fatalf("double apply %+v", evs)
	}
	// Missing target.
	c.target = "gone"
	b.checkAdminRevoke(b.cur(), b.admins(), c)
	if evs := drain(b); len(evs) != 0 {
		t.Fatalf("missing target %+v", evs)
	}
}

func TestDeferAdminRevokeClosing(t *testing.T) {
	b, _, _ := newGroupFake(t)
	seedGroup(t, b)
	s := b.cur()
	b.taskMu.Lock()
	b.closing = true
	b.taskMu.Unlock()
	b.deferAdminRevoke(s, msgEvent(group, "555@s.whatsapp.net", "r", false, t0, revokeOf("a")))
	if !adminsOf(s).claim(group, "a") {
		t.Fatal("claim kept although no task started")
	}
	b.taskMu.Lock()
	b.closing = false
	b.taskMu.Unlock()
}

func TestGroupConcurrent(t *testing.T) {
	b, g, _ := newGroupFake(t)
	seedGroup(t, b)
	g.groupInfo = groupWith("G", participant("555@s.whatsapp.net", "", true, false), participant("777@s.whatsapp.net", "", true, false))
	g.userInfo = userInfoOf("about", false)
	ctx := context.Background()
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(4)
		go func() {
			defer wg.Done()
			if _, err := b.GroupDetails(ctx, group); err != nil {
				t.Error(err)
			}
		}()
		go func() {
			defer wg.Done()
			if err := b.LeaveGroup(ctx, fmt.Sprintf("%d-1@g.us", i)); err != nil {
				t.Error(err)
			}
		}()
		go func() {
			defer wg.Done()
			b.handleEvent(&events.GroupInfo{JID: jid(group), Promote: []types.JID{jid("666@s.whatsapp.net")}})
			_ = adminMayRevoke(b, group, dm, "666@s.whatsapp.net")
		}()
		go func() {
			defer wg.Done()
			if _, err := b.ContactDetails(ctx, dm); err != nil {
				t.Error(err)
			}
			_ = b.SetDisappearingTimer(ctx, group, 24*time.Hour)
		}()
	}
	wg.Wait()
	waitTasks(b)
	if errors.Is(ctx.Err(), context.Canceled) {
		t.Fatal("ctx")
	}
}

func TestGroupDetailsSingleflight(t *testing.T) {
	b, g, _ := newGroupFake(t)
	release := make(chan struct{})
	answer := groupWith("G", participant("555@s.whatsapp.net", "", true, false))
	g.groupInfo = func(ctx context.Context, j types.JID) (*types.GroupInfo, error) {
		<-release
		return answer(ctx, j)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if info, err := b.GroupDetails(context.Background(), group); err != nil || info.Name != "G" {
				t.Error(info, err)
			}
		}()
	}
	for g.count("GetGroupInfo") == 0 {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(10 * time.Millisecond)
	close(release)
	wg.Wait()
	if n := g.count("GetGroupInfo"); n != 1 {
		t.Fatalf("concurrent fetches %d", n)
	}
}

// Members known only by an unmapped LID (or raw form) still count.
func TestAdminRawKeys(t *testing.T) {
	b, g, _ := newGroupFake(t)
	g.groupInfo = groupWith("G", types.GroupParticipant{JID: jid("333@lid"), PhoneNumber: jid("444@s.whatsapp.net"), IsAdmin: true},
		participant("666@s.whatsapp.net", "", false, false))
	if _, err := b.GroupDetails(context.Background(), group); err != nil {
		t.Fatal(err)
	}
	for _, j := range []string{"333@lid", "333:7@lid", "444@s.whatsapp.net"} {
		if !adminMayRevoke(b, group, dm, j) {
			t.Errorf("%s not admin", j)
		}
	}
	if adminMayRevoke(b, group, dm, "666@s.whatsapp.net") {
		t.Fatal("member admin")
	}
	// A promotion by unmapped LID is known by that LID.
	b.handleEvent(&events.GroupInfo{JID: jid(group), Promote: []types.JID{jid("888:1@lid")}})
	if !adminMayRevoke(b, group, dm, "888@lid") {
		t.Fatal("promoted LID")
	}
	// And a mapped LID by both forms.
	b.handleEvent(&events.GroupInfo{JID: jid(group), Promote: []types.JID{jid("111@lid")}})
	if !adminMayRevoke(b, group, dm, "111@lid") || !adminMayRevoke(b, group, dm, "999@s.whatsapp.net") {
		t.Fatal("mapped LID promotion")
	}
}

func TestLeftGroupClearsMembers(t *testing.T) {
	b, g, clk := newGroupFake(t)
	b.storeGroup(group, "Team", types.EmptyJID, false, false)
	g.groupInfo = groupWith("Team", participant("777@s.whatsapp.net", "", true, false), participant("555@s.whatsapp.net", "", true, false))
	if _, err := b.GroupDetails(context.Background(), group); err != nil {
		t.Fatal(err)
	}
	clk.add(2 * groupDetailsTTL)
	g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) { return nil, whatsmeow.ErrNotInGroup }
	info, err := b.GroupDetails(context.Background(), group)
	if err != nil || info.Members != nil || info.SelfIsMember || info.Name != "Team" || info.ParticipantCount != 0 {
		t.Fatalf("not in group %+v %v", info, err)
	}
	if _, known := b.admins().isAdmin(group, "555@s.whatsapp.net"); known {
		t.Fatal("stale admin data after leaving")
	}
	if err := b.LeaveGroup(context.Background(), group); err != nil {
		t.Fatal(err)
	}
	if evs := ofType(drain(b), model.EventGroupUpdate); len(evs) != 1 || evs[0].Group.Members != nil {
		t.Fatalf("leave event %+v", evs)
	}
}
