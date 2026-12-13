package backend

import (
	"context"
	"errors"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
)

// joinedState asserts the joined set's recorded state of id.
func joinedState(t *testing.T, b *Backend, id string, want bool) {
	t.Helper()
	if member, ok := joinedOf(b.cur()).recorded(id); !ok || member != want {
		t.Fatalf("joined %s = %v (recorded %v), want %v", id, member, ok, want)
	}
}

// TestMarkLeftUpdatesJoined pins L2: every path that marks a group left
// also records it in the joined set, so the send guard and community
// details agree with the group details.
func TestMarkLeftUpdatesJoined(t *testing.T) {
	ctx := context.Background()
	t.Run("GroupDetails not in group", func(t *testing.T) {
		b, g, _ := newGroupFake(t)
		joinedOf(b.cur()).set(rosterGroup, true)
		g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) { return nil, whatsmeow.ErrNotInGroup }
		if info, err := b.GroupDetails(ctx, rosterGroup); err != nil || info.SelfIsMember {
			t.Fatalf("%+v %v", info, err)
		}
		joinedState(t, b, rosterGroup, false)
	})
	t.Run("GroupDetails not found", func(t *testing.T) {
		b, g, _ := newGroupFake(t)
		joinedOf(b.cur()).set(rosterGroup, true)
		g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) { return nil, whatsmeow.ErrGroupNotFound }
		if _, err := b.GroupDetails(ctx, rosterGroup); !errors.Is(err, model.ErrNotFound) {
			t.Fatal(err)
		}
		joinedState(t, b, rosterGroup, false)
	})
	t.Run("LeaveGroup", func(t *testing.T) {
		b, g, _ := newGroupFake(t)
		joinedOf(b.cur()).set(rosterGroup, true)
		g.leave = func(context.Context, types.JID) error { return nil }
		if err := b.LeaveGroup(ctx, rosterGroup); err != nil {
			t.Fatal(err)
		}
		joinedState(t, b, rosterGroup, false)
		if err := b.React(ctx, rosterGroup, "x", "👍"); !errors.Is(err, model.ErrNotAllowed) {
			t.Fatalf("react after leaving: %v", err)
		}
	})
	t.Run("LeaveGroup failure", func(t *testing.T) {
		b, g, _ := newGroupFake(t)
		joinedOf(b.cur()).set(rosterGroup, true)
		g.leave = func(context.Context, types.JID) error { return errors.New("boom") }
		if err := b.LeaveGroup(ctx, rosterGroup); err == nil {
			t.Fatal("no error")
		}
		joinedState(t, b, rosterGroup, true)
	})
	t.Run("fetched as member again", func(t *testing.T) {
		b, g, _ := newGroupFake(t)
		joinedOf(b.cur()).set(rosterGroup, false)
		g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) { return lidGroupInfo(false), nil }
		if info, err := b.GroupDetails(ctx, rosterGroup); err != nil || !info.SelfIsMember {
			t.Fatalf("%+v %v", info, err)
		}
		joinedState(t, b, rosterGroup, true)
		joinedOf(b.cur()).set(rosterGroup, false)
		if r, err := b.roster(ctx, rosterGroup, 0); err != nil || !r.SelfMember {
			t.Fatalf("%+v %v", r, err)
		}
		joinedState(t, b, rosterGroup, true)
	})
	t.Run("roster not in group", func(t *testing.T) {
		b, g, _ := newGroupFake(t)
		joinedOf(b.cur()).set(rosterGroup, true)
		g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) { return nil, whatsmeow.ErrNotInGroup }
		if r, err := b.roster(ctx, rosterGroup, 0); err != nil || r.SelfMember {
			t.Fatalf("%+v %v", r, err)
		}
		joinedState(t, b, rosterGroup, false)
	})
}
