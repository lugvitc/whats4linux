package backend

import (
	"context"
	"errors"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
)

type communityWriteFake struct {
	*fakeWA
	creates       []whatsmeow.ReqCreateGroup
	parent, child types.JID
}

func (f *communityWriteFake) CreateGroup(_ context.Context, req whatsmeow.ReqCreateGroup) (*types.GroupInfo, error) {
	f.creates = append(f.creates, req)
	id := jid("child@g.us")
	if req.IsParent {
		id = jid("club@g.us")
	}
	return &types.GroupInfo{JID: id}, nil
}

func (f *communityWriteFake) LinkGroup(_ context.Context, p, g types.JID) error {
	f.parent, f.child = p, g
	return nil
}

func TestCommunityManagement(t *testing.T) {
	b, fk := newPairedFake(t)
	f := &communityWriteFake{fakeWA: fk}
	setClient(b, f)
	ctx := context.Background()
	if _, err := b.CreateCommunity(ctx, "   "); !errors.Is(err, model.ErrInvalid) {
		t.Fatal(err)
	}
	if err := b.CreateCommunityGroup(ctx, "", "Bad"); !errors.Is(err, model.ErrInvalid) {
		t.Fatal(err)
	}
	if err := b.LinkCommunityGroup(ctx, "club@g.us", "club@g.us"); !errors.Is(err, model.ErrInvalid) {
		t.Fatal(err)
	}
	if len(f.creates) != 0 || !f.parent.IsEmpty() {
		t.Fatal("invalid action reached the client")
	}
	c, err := b.CreateCommunity(ctx, " Club ")
	if err != nil || c.JID != "club@g.us" || c.Name != "Club" {
		t.Fatalf("create: %+v %v", c, err)
	}
	if err = b.CreateCommunityGroup(ctx, c.JID, "Walking"); err != nil {
		t.Fatal(err)
	}
	if len(f.creates) != 2 || !f.creates[0].IsParent || !f.creates[0].LinkedParentJID.IsEmpty() || f.creates[1].IsParent || f.creates[1].LinkedParentJID.String() != c.JID {
		t.Fatalf("wrong targets: %+v", f.creates)
	}
	child, err := b.Chat(ctx, "child@g.us")
	if err != nil || child.ParentJID != c.JID || child.ParentName != c.Name {
		t.Fatalf("child: %+v %v", child, err)
	}
	seed(t, b, child.ID, "1@s.whatsapp.net", "msg", t0, "test")
	rows, err := b.ListChats(ctx)
	if err != nil || len(rows) != 1 || rows[0].ParentName != "Club" {
		t.Fatalf("inbox: %+v %v", rows, err)
	}
	if err = b.LinkCommunityGroup(ctx, c.JID, "existing@g.us"); err != nil || f.parent.String() != c.JID || f.child.String() != "existing@g.us" {
		t.Fatalf("link: %v %v %v", f.parent, f.child, err)
	}
}

func TestCommunityExitKeepsHistory(t *testing.T) {
	b, _, _ := newGroupFake(t)
	ctx := context.Background()
	b.storeGroup("club@g.us", "Club", types.EmptyJID, true, false)
	if err := b.LeaveGroup(ctx, "club@g.us"); err != nil {
		t.Fatal(err)
	}
	list, err := b.ListCommunities(ctx)
	if err != nil || len(list) != 0 {
		t.Fatalf("left community in list: %+v %v", list, err)
	}
	if _, err = b.Chat(ctx, "club@g.us"); err != nil {
		t.Fatalf("lost community metadata: %v", err)
	}
}
