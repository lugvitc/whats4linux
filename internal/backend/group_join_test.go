package backend

import (
	"context"
	"errors"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/types"
)

const testInviteCode = "Abcdefghij0123456789KL"

type joinFake struct {
	*fakeWA
	to             types.JID
	last           waBinary.Node
	writes         int
	result         *waBinary.Node
	err            error
	beforeResponse func()
}

func (f *joinFake) readGroup(_ context.Context, to types.JID, n waBinary.Node) (*waBinary.Node, error) {
	f.to, f.last = to, n
	return f.result, f.err
}
func (f *joinFake) writeGroup(ctx context.Context, to types.JID, n waBinary.Node) (*waBinary.Node, error) {
	f.writes++
	if f.beforeResponse != nil {
		f.beforeResponse()
	}
	return f.readGroup(ctx, to, n)
}
func joinFixture(t *testing.T) (*Backend, *joinFake) {
	b, f := newPairedFake(t)
	c := &joinFake{fakeWA: f}
	setClient(b, c)
	return b, c
}
func joinResult(nodes ...waBinary.Node) *waBinary.Node {
	return &waBinary.Node{Tag: "iq", Attrs: waBinary.Attrs{"type": "result"}, Content: nodes}
}
func joinExample() waBinary.Node {
	return waBinary.Node{Tag: "group", Attrs: waBinary.Attrs{"id": "345", "subject": "Chess", "size": "12"}, Content: []waBinary.Node{
		{Tag: "membership_approval_mode", Content: []waBinary.Node{{Tag: "group_join", Attrs: waBinary.Attrs{"state": "on"}}}},
		{Tag: "description", Content: []waBinary.Node{{Tag: "body", Content: []byte("Play games")}}},
		{Tag: "linked_parent", Attrs: waBinary.Attrs{"jid": jid("123@g.us")}},
	}}
}
func TestInviteRequestAndCancel(t *testing.T) {
	b, f := joinFixture(t)
	ctx := context.Background()
	f.result = joinResult(joinExample())
	v, err := b.PreviewGroupInvite(ctx, testInviteCode)
	if err != nil || v.Group.JID != "345@g.us" || v.Group.Name != "Chess" || v.Group.MemberCount != 12 || !v.Group.ApprovalRequired || v.Topic != "Play games" || v.ParentJID != "123@g.us" || v.Code != testInviteCode || f.writes != 0 {
		t.Fatalf("preview %+v %v", v, err)
	}
	f.result = joinResult(waBinary.Node{Tag: "membership_approval_request", Attrs: waBinary.Attrs{"jid": jid(v.Group.JID)}})
	for range 2 {
		if pending, err := b.JoinGroup(ctx, v); err != nil || !pending {
			t.Fatalf("pending=%v: %v", pending, err)
		}
	}
	if f.writes != 1 || f.last.Tag != "invite" || f.last.Attrs["code"] != testInviteCode || f.to != types.GroupServerJID {
		t.Fatal("incorrect or repeated submission")
	}
	if _, err = b.st().Chat(v.Group.JID); err == nil || b.joinedLookup(v.ParentJID)(v.Group.JID, false) {
		t.Fatal("request created a chat or granted access")
	}
	f.result = joinResult(joinExample())
	v, err = b.PreviewGroupInvite(ctx, testInviteCode)
	if err != nil || !v.Group.Pending || v.Group.IsJoined {
		t.Fatalf("request lost: %+v %v", v, err)
	}
	f.result = joinResult(waBinary.Node{Tag: "cancel_membership_requests", Content: []waBinary.Node{{Tag: "participant", Attrs: waBinary.Attrs{"jid": b.self().PN}}}})
	if err = b.CancelJoinRequest(ctx, v.Group.JID); err != nil {
		t.Fatal(err)
	}
	me := f.last.GetChildByTag("participant")
	if f.to.String() != v.Group.JID || f.last.Tag != "cancel_membership_requests" || !b.self().has(me.AttrGetter().JID("jid")) || joinedOf(b.cur()).pendingRequest(v.Group.JID) {
		t.Fatal("cancellation did not target current account or clear request")
	}
}
func TestCommunityJoinGroup(t *testing.T) {
	b, f := joinFixture(t)
	ctx := context.Background()
	f.result = joinResult(waBinary.Node{Tag: "sub_groups", Content: []waBinary.Node{joinExample()}})
	d, err := b.CommunityInfo(ctx, "123@g.us")
	if err != nil || len(d.Groups) != 1 || !d.Groups[0].ApprovalRequired || d.Groups[0].MemberCount != 12 {
		t.Fatalf("%+v %v", d, err)
	}
	v := model.GroupInvite{Group: d.Groups[0], ParentJID: d.JID}
	f.result = joinResult(waBinary.Node{Tag: "membership_approval_request"})
	if pending, err := b.JoinGroup(ctx, v); !pending || err != nil {
		t.Fatalf("linked request: %v %v", pending, err)
	}
	if f.to.String() != d.JID || f.last.Tag != "join_linked_group" || f.last.Attrs["type"] != "sub_group" || f.last.Attrs["jid"] != jid(v.Group.JID) {
		t.Fatalf("bad group target: %s %+v", f.to, f.last)
	}
	joinedOf(b.cur()).set(v.Group.JID, true)
	if joinedOf(b.cur()).pendingRequest(v.Group.JID) {
		t.Fatal("approval left request pending")
	}
	v.Group = model.CommunityGroup{JID: "888@g.us", Name: "News", IsAnnouncement: true}
	f.result = joinResult()
	if pending, err := b.JoinGroup(ctx, v); pending || err != nil {
		t.Fatalf("announcement: %v %v", pending, err)
	}
	chat, err := b.st().Chat(v.Group.JID)
	if err != nil || !chat.IsDefaultSub || chat.ParentJID != v.ParentJID || f.last.Attrs["type"] != "default_sub_group" {
		t.Fatalf("bad chat %+v %v", chat, err)
	}
}
func TestGroupInviteResult(t *testing.T) {
	b, f := joinFixture(t)
	ctx := context.Background()
	v := model.GroupInvite{Code: testInviteCode, Group: model.CommunityGroup{JID: "345@g.us", Name: "Chess", ApprovalRequired: true}}
	if _, err := b.PreviewGroupInvite(ctx, "bad"); !errors.Is(err, model.ErrInvalid) || f.last.Tag != "" {
		t.Fatal("invalid link sent")
	}
	f.err = whatsmeow.ErrIQGone
	if _, err := b.PreviewGroupInvite(ctx, v.Code); !errors.Is(err, model.ErrExpired) {
		t.Fatal(err)
	}
	f.err = nil
	for _, result := range []*waBinary.Node{nil, joinResult(), joinResult(waBinary.Node{Tag: "group", Attrs: waBinary.Attrs{"jid": jid("other@g.us")}})} {
		f.result = result
		if _, err := b.JoinGroup(ctx, v); err == nil {
			t.Fatal("unverified group accepted")
		}
	}
	f.result = joinResult(waBinary.Node{Tag: "group", Attrs: waBinary.Attrs{"jid": jid(v.Group.JID)}})
	f.beforeResponse = func() { joinedOf(b.cur()).set(v.Group.JID, false) }
	if _, err := b.JoinGroup(ctx, v); err == nil {
		t.Fatal("stale reply overrode newer removal")
	}
	f.beforeResponse = nil
	if pending, err := b.JoinGroup(ctx, v); err != nil || pending {
		t.Fatalf("join %v %v", pending, err)
	}
	chat, err := b.st().Chat(v.Group.JID)
	if err != nil || chat.Name != "Chess" || chat.Kind != model.ChatGroup {
		t.Fatalf("bad group %+v %v", chat, err)
	}
}
