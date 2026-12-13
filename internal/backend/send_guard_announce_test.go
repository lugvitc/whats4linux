package backend

import (
	"context"
	"errors"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/types"
)

// N2: a community's announcement group whose row came from history sync
// (no community flags) counted as left; a fetch of its details stores
// the links. An announcement group of a community we left is refused.

const (
	annParent = "120363000000000099@g.us"
	annGroup  = "120363000000000098@g.us"
)

// annInfo is the fetched metadata of annGroup: the community's default
// sub-group, without us among its (partial) participants.
func annInfo() *types.GroupInfo {
	return &types.GroupInfo{
		JID: jid(annGroup), GroupName: types.GroupName{Name: "Announcements"},
		GroupLinkedParent: types.GroupLinkedParent{LinkedParentJID: jid(annParent)},
		GroupIsDefaultSub: types.GroupIsDefaultSub{IsDefaultSubGroup: true},
		Participants:      []types.GroupParticipant{{JID: jid("111@lid"), PhoneNumber: jid("999@s.whatsapp.net")}},
	}
}

// annSetup stores the community row and a history-synced announcement row
// (same name, no links) and applies a joined list without the group.
func annSetup(t *testing.T) (*Backend, *groupFakeWA) {
	t.Helper()
	b, g, _ := newGroupFake(t)
	b.storeGroup(annParent, "Community", types.EmptyJID, true, false)
	b.storeGroup(annGroup, "Announcements", types.EmptyJID, false, false)
	j := joinedOf(b.cur())
	j.replace([]*types.GroupInfo{{JID: jid(rosterGroup)}}, j.snapshot())
	if !b.groupLeft(b.cur(), annGroup) {
		t.Fatal("setup: the unlinked row should count as left")
	}
	g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) { return annInfo(), nil }
	drain(b)
	return b, g
}

func TestAnnouncementLinksStoredOnFetch(t *testing.T) {
	ctx := context.Background()
	check := func(t *testing.T, b *Backend) {
		t.Helper()
		c, err := b.st().Chat(annGroup)
		if err != nil || !c.IsDefaultSub || c.ParentJID != annParent || c.Name != "Announcements" {
			t.Fatalf("stored row %+v %v", c, err)
		}
		if b.groupLeft(b.cur(), annGroup) {
			t.Fatal("announcement group still counts as left")
		}
		if err := b.React(ctx, annGroup, "x", "👍"); errors.Is(err, model.ErrNotAllowed) {
			t.Fatalf("react refused: %v", err)
		}
		var updates int
		for _, ev := range drain(b) {
			if ev.Type == model.EventChatUpdate && ev.ChatID == annGroup {
				updates++
			}
		}
		if updates == 0 {
			t.Fatal("no chat update for the new links")
		}
	}
	t.Run("GroupDetails", func(t *testing.T) {
		b, _ := annSetup(t)
		if _, err := b.GroupDetails(ctx, annGroup); err != nil {
			t.Fatal(err)
		}
		check(t, b)
	})
	t.Run("roster", func(t *testing.T) {
		b, _ := annSetup(t)
		if _, err := b.roster(ctx, annGroup, 0); err != nil {
			t.Fatal(err)
		}
		check(t, b)
	})
	t.Run("unchanged row is not written again", func(t *testing.T) {
		b, _ := annSetup(t)
		if _, err := b.GroupDetails(ctx, annGroup); err != nil {
			t.Fatal(err)
		}
		drain(b)
		b.admins().invalidate(annGroup)
		if _, err := b.GroupDetails(ctx, annGroup); err != nil {
			t.Fatal(err)
		}
		for _, ev := range drain(b) {
			if ev.Type == model.EventChatUpdate {
				t.Fatalf("unchanged details published %+v", ev)
			}
		}
	})
}

func TestAnnouncementOfLeftCommunityRefused(t *testing.T) {
	b, g, _ := newGroupFake(t)
	ctx := context.Background()
	b.storeGroup(annParent, "Community", types.EmptyJID, true, false)
	b.storeGroup(annGroup, "Announcements", jid(annParent), false, true)
	j := joinedOf(b.cur())
	j.replace([]*types.GroupInfo{{JID: jid(rosterGroup)}}, j.snapshot())
	if b.groupLeft(b.cur(), annGroup) {
		t.Fatal("announcement group of a joined community counts as left")
	}
	g.leave = func(context.Context, types.JID) error { return nil }
	if err := b.LeaveGroup(ctx, annParent); err != nil {
		t.Fatal(err)
	}
	if !b.groupLeft(b.cur(), annGroup) {
		t.Fatal("announcement group of a left community counts as joined")
	}
	if err := b.React(ctx, annGroup, "x", "👍"); !errors.Is(err, model.ErrNotAllowed) {
		t.Fatalf("react: %v", err)
	}
}
