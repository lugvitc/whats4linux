package backend

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
)

type managementWA struct {
	*communityWriteFake
	groupWriter
	targets     []types.JID
	participant whatsmeow.ParticipantChange
	request     whatsmeow.ParticipantRequestChange
	reset       bool
	mode        types.GroupMemberAddMode
}

func (f *managementWA) UpdateGroupParticipants(_ context.Context, _ types.JID, js []types.JID, op whatsmeow.ParticipantChange) ([]types.GroupParticipant, error) {
	f.participant = op
	f.targets = js
	return []types.GroupParticipant{{JID: js[0], Error: 403}}, nil
}

func (f *managementWA) UpdateGroupRequestParticipants(_ context.Context, _ types.JID, js []types.JID, op whatsmeow.ParticipantRequestChange) ([]types.GroupParticipant, error) {
	f.request = op
	return []types.GroupParticipant{{JID: js[0]}}, nil
}

func (f *managementWA) SetGroupMemberAddMode(_ context.Context, _ types.JID, mode types.GroupMemberAddMode) error {
	f.mode = mode
	return nil
}

func (f *managementWA) GetGroupInviteLink(_ context.Context, _ types.JID, reset bool) (string, error) {
	f.reset = reset
	return "https://chat.whatsapp.com/abc", nil
}

func TestGroupMemberChanges(t *testing.T) {
	b, _ := newPairedFake(t)
	now := b.clock()
	const id = "club@g.us"
	const member = "123456@s.whatsapp.net"
	b.groupNotice(id, "leave", member, now.AddDate(0, 0, -61), "Old event")
	b.groupNotice(id, "leave", member, now.AddDate(0, 0, -59), "Alex left")
	// The older departure should still be found on the second page.
	for i := 1; i <= 100; i++ {
		b.groupNotice(id, "join", member, now.Add(-time.Duration(i)*time.Minute), "Alex joined")
	}
	b.groupNotice(id, "leave", member, now, "Lee removed Alex")
	b.groupNotice("another@g.us", "leave", member, now, "Other chat")
	events, err := b.GroupMemberChanges(context.Background(), id)
	if err != nil || len(events) != 2 || events[0].Text != "Lee removed Alex" || events[1].Text != "Alex left" {
		t.Fatalf("member history: %v, %d events", err, len(events))
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := b.GroupMemberChanges(ctx, id); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled history: %v", err)
	}
}

func TestManageGroup(t *testing.T) {
	b, f := newPairedFake(t)
	client := &managementWA{communityWriteFake: &communityWriteFake{fakeWA: f}}
	setClient(b, client)
	ctx := context.Background()
	const who = "123456@s.whatsapp.net"
	const other = "456@lid"
	const id = "club@g.us"
	for _, targets := range [][]string{nil, {id}, {who, who}, {"777@s.whatsapp.net"}, {"778@lid"}} {
		if _, _, err := b.CreateGroup(ctx, model.NewGroup{Name: "Club", Members: targets}); !errors.Is(err, model.ErrInvalid) {
			t.Fatalf("invalid creation: %v", err)
		}
	}
	c, n, err := b.CreateGroup(ctx, model.NewGroup{Name: " Team ", Members: []string{who}, Settings: model.GroupSettings{AdminAddOnly: true, AdminSendOnly: true, ApproveNewMembers: true}})
	if err != nil || n != 0 || c.Name != "Team" || c.Kind != model.ChatGroup || len(client.creates) != 1 {
		t.Fatalf("create: %v %+v", err, c)
	}
	if req := client.creates[0]; req.IsParent || !req.IsAnnounce || !req.IsJoinApprovalRequired || req.MemberAddMode != types.GroupMemberAddModeAdmin || req.Participants[0].String() != who {
		t.Fatalf("create options: %+v", req)
	}
	g := model.GroupInfo{JID: id, Name: "Club", SelfIsMember: true, Locked: true, AdminAddOnly: true, Members: []model.Member{{JID: who}, {JID: other, IsSuperAdmin: true}}}
	cache := func() { b.admins().setFromInfo(id, g, b.clock()) }
	cache()
	if _, err = b.GroupInviteLink(ctx, id, true); !errors.Is(err, model.ErrNotAllowed) || client.reset {
		t.Fatalf("non-admin reset: %v", err)
	}
	if _, err = b.ChangeGroup(ctx, id, model.GroupChange{Action: model.AddMembers, Members: []string{who}}); !errors.Is(err, model.ErrNotAllowed) {
		t.Fatalf("non-admin add: %v", err)
	}
	g.SelfIsAdmin = true
	cache()
	shared, err := b.GroupsInCommon(ctx, who)
	if err != nil || len(shared) != 1 || shared[0].ID != id {
		t.Fatalf("shared: %+v %v", shared, err)
	}
	if _, err = b.GroupInviteLink(ctx, id, true); err != nil || !client.reset {
		t.Fatalf("reset: %v", err)
	}
	if _, err = b.ChangeGroup(ctx, id, model.GroupChange{Action: model.RemoveMember, Members: []string{other}}); !errors.Is(err, model.ErrNotAllowed) {
		t.Fatalf("owner removed: %v", err)
	}
	if _, err = b.ChangeGroup(ctx, id, model.GroupChange{Action: model.RestrictAdding, Enabled: true}); err != nil || client.mode != types.GroupMemberAddModeAdmin {
		t.Fatalf("mode: %v", err)
	}
	if _, ok := b.admins().details(id, b.clock()); ok {
		t.Fatal("stale roles after change")
	}
	for action, want := range map[model.GroupAction]whatsmeow.ParticipantChange{model.RemoveMember: "remove", model.PromoteMember: "promote", model.DemoteMember: "demote", model.AddMembers: "add"} {
		cache()
		failed, err := b.ChangeGroup(ctx, id, model.GroupChange{Action: action, Members: []string{who}})
		if err != nil || failed != 1 || client.participant != want {
			t.Fatalf("%s, failure count %d err %v", client.participant, failed, err)
		}
	}
	const second = "234567@s.whatsapp.net"
	g.Members = append(g.Members, model.Member{JID: second})
	cache()
	client.targets = nil
	for _, action := range []model.GroupAction{model.PromoteMember, model.DemoteMember} {
		_, err := b.ChangeGroup(ctx, id, model.GroupChange{Action: action, Members: []string{who, other}})
		if !errors.Is(err, model.ErrNotAllowed) || client.targets != nil {
			t.Fatalf("included the owner in a bulk change: %v", err)
		}
	}
	if _, err := b.ChangeGroup(ctx, id, model.GroupChange{Action: model.RemoveMember, Members: []string{who, second}}); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("bulk removal should be rejected: %v", err)
	}
	for action, want := range map[model.GroupAction]whatsmeow.ParticipantChange{model.PromoteMember: "promote", model.DemoteMember: "demote"} {
		cache()
		failed, err := b.ChangeGroup(ctx, id, model.GroupChange{Action: action, Members: []string{who, second}})
		if err != nil || failed != 1 || client.participant != want || len(client.targets) != 2 || client.targets[1].String() != second {
			t.Fatalf("role change %s: failed %d, targets %v, err %v", want, failed, client.targets, err)
		}
	}
	for action, want := range map[model.GroupAction]whatsmeow.ParticipantRequestChange{model.ApproveMember: "approve", model.RejectMember: "reject"} {
		cache()
		failed, err := b.ChangeGroup(ctx, id, model.GroupChange{Action: action, Members: []string{who}})
		if err != nil || failed != 0 || client.request != want {
			t.Fatalf("%s, failure count %d err %v", client.request, failed, err)
		}
	}
}
