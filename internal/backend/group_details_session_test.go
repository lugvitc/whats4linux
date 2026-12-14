package backend

import (
	"context"
	"testing"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
)

// TestGroupDetailsKeepsItsSession pins N7: GroupDetails works on the
// session it started on. A logout and login while the fetch runs (here:
// the session swapped in the fetch) must not write the answer into the
// new session's joined set, caches or store.
func TestGroupDetailsKeepsItsSession(t *testing.T) {
	ctx := context.Background()
	swap := func(t *testing.T, b *Backend) (old, next *session) {
		other, _ := newTestBackend(t)
		old = b.cur()
		next = &session{store: other.st(), wa: old.wa}
		return old, next
	}
	t.Run("member", func(t *testing.T) {
		b, g, _ := newGroupFake(t)
		old, next := swap(t, b)
		g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) {
			b.sess.Store(next)
			gi := lidGroupInfo(false)
			gi.Name = "Renamed"
			return gi, nil
		}
		info, err := b.GroupDetails(ctx, rosterGroup)
		b.sess.Store(old)
		if err != nil || !info.SelfIsMember {
			t.Fatalf("%+v %v", info, err)
		}
		if _, ok := joinedOf(next).recorded(rosterGroup); ok {
			t.Fatal("joined state went into the new session")
		}
		if _, ok := adminsOf(next).details(rosterGroup, b.clock()); ok {
			t.Fatal("details cached in the new session")
		}
		if _, ok := rosterCacheOf(next).m[rosterGroup]; ok {
			t.Fatal("roster cached in the new session")
		}
		if _, err := next.store.Chat(rosterGroup); err == nil {
			t.Fatal("group stored in the new session's store")
		}
	})
	t.Run("not in group", func(t *testing.T) {
		b, g, _ := newGroupFake(t)
		old, next := swap(t, b)
		joinedOf(old).set(rosterGroup, true)
		g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) {
			b.sess.Store(next)
			return nil, whatsmeow.ErrNotInGroup
		}
		info, err := b.GroupDetails(ctx, rosterGroup)
		b.sess.Store(old)
		if err != nil || info.SelfIsMember {
			t.Fatalf("%+v %v", info, err)
		}
		if _, ok := joinedOf(next).recorded(rosterGroup); ok {
			t.Fatal("left state went into the new session")
		}
		if _, ok := adminsOf(next).details(rosterGroup, b.clock()); ok {
			t.Fatal("left details cached in the new session")
		}
		joinedState(t, b, rosterGroup, false) // recorded in its own session
	})
	t.Run("not found", func(t *testing.T) {
		b, g, _ := newGroupFake(t)
		old, next := swap(t, b)
		g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) {
			b.sess.Store(next)
			return nil, whatsmeow.ErrGroupNotFound
		}
		_, err := b.GroupDetails(ctx, rosterGroup)
		b.sess.Store(old)
		if err == nil {
			t.Fatal("no error")
		}
		if _, ok := joinedOf(next).recorded(rosterGroup); ok {
			t.Fatal("gone state went into the new session")
		}
	})
}
