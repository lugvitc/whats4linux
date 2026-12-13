package backend

import (
	"context"
	"testing"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// N4: the joined set keeps changes that events made while a group sync
// or a group info fetch was in flight (generation snapshots).

func TestJoinedReplaceKeepsNewerEvents(t *testing.T) {
	j := newJoinedGroups()
	j.set("old@g.us", true) // before the snapshot: the list decides
	snap := j.snapshot()
	j.set("joined@g.us", true) // a join event while the list was fetched
	j.set("left@g.us", false)  // a leave event too
	j.replace([]*types.GroupInfo{{JID: jid("left@g.us")}, {JID: jid("listed@g.us")}}, snap)
	for id, want := range map[string]bool{"joined@g.us": true, "left@g.us": false, "listed@g.us": true} {
		if member, ok := j.recorded(id); !ok || member != want {
			t.Errorf("%s: member %v recorded %v, want %v", id, member, ok, want)
		}
	}
	if _, ok := j.recorded("old@g.us"); ok {
		t.Error("an entry older than the snapshot survived the list")
	}
	// A list fetched before the last one applied is staler: ignored.
	j.replace(nil, snap-1)
	if member, ok := j.recorded("listed@g.us"); !ok || !member {
		t.Error("a staler list replaced a newer one")
	}
}

func TestJoinedSetSince(t *testing.T) {
	j := newJoinedGroups()
	snap := j.snapshot()
	if !j.setSince("a@g.us", false, snap) {
		t.Fatal("nothing newer, not recorded")
	}
	snap = j.snapshot()
	j.set("a@g.us", true) // join event after the snapshot
	if j.setSince("a@g.us", false, snap) {
		t.Fatal("a stale result overrode a newer event")
	}
	if member, _ := j.recorded("a@g.us"); !member {
		t.Fatal("join lost")
	}
	if !j.setSince("b@g.us", true, snap) || j.setSince("", true, j.snapshot()) {
		t.Fatal("other ids: unrelated events block them / empty id recorded")
	}
	// A complete list applied after the snapshot is newer too.
	snap = j.snapshot()
	j.set("x@g.us", true)
	j.replace([]*types.GroupInfo{{JID: jid("c@g.us")}}, j.snapshot())
	if j.setSince("c@g.us", false, snap) {
		t.Fatal("a result older than the list overrode it")
	}
}

// A JoinedGroup event between the GetJoinedGroups answer and replace is
// kept (Groups and the login sync).
func TestJoinedSyncKeepsJoinDuringFetch(t *testing.T) {
	for _, name := range []string{"Groups", "syncGroups"} {
		t.Run(name, func(t *testing.T) {
			b, g, _ := newGroupFake(t)
			const joined = "120363000000000077@g.us"
			g.joinedGroups = func(context.Context) ([]*types.GroupInfo, error) {
				b.handleEvent(&events.JoinedGroup{GroupInfo: types.GroupInfo{JID: jid(joined)}})
				return []*types.GroupInfo{{JID: jid(rosterGroup), GroupName: types.GroupName{Name: "R"}}}, nil
			}
			var err error
			if name == "Groups" {
				_, err = b.Groups(context.Background())
			} else {
				err = b.syncGroups(context.Background())
			}
			if err != nil {
				t.Fatal(err)
			}
			joinedState(t, b, joined, true)
			joinedState(t, b, rosterGroup, true)
			if b.groupLeft(b.cur(), joined) {
				t.Fatal("a group joined during the sync counts as left")
			}
		})
	}
}

// A group info fetch answering "not in group" after a join event arrived
// during the fetch does not mark the group left again (GroupDetails and
// the roster).
func TestJoinedStaleNotInGroup(t *testing.T) {
	ctx := context.Background()
	join := func(b *Backend) {
		b.handleEvent(&events.JoinedGroup{GroupInfo: *lidGroupInfo(false)})
	}
	t.Run("GroupDetails", func(t *testing.T) {
		b, g, _ := newGroupFake(t)
		joinedOf(b.cur()).set(rosterGroup, false)
		g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) {
			join(b)
			return nil, whatsmeow.ErrNotInGroup
		}
		if info, err := b.GroupDetails(ctx, rosterGroup); err != nil || info.SelfIsMember {
			t.Fatalf("%+v %v", info, err)
		}
		joinedState(t, b, rosterGroup, true)
		if cached, ok := b.admins().details(rosterGroup, b.clock()); !ok || !cached.SelfIsMember {
			t.Fatalf("the stale answer replaced the joined details: %+v %v", cached, ok)
		}
	})
	t.Run("GroupDetails not found", func(t *testing.T) {
		b, g, _ := newGroupFake(t)
		g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) {
			join(b)
			return nil, whatsmeow.ErrGroupNotFound
		}
		if _, err := b.GroupDetails(ctx, rosterGroup); err == nil {
			t.Fatal("no error")
		}
		joinedState(t, b, rosterGroup, true)
	})
	t.Run("GroupDetails member after a leave", func(t *testing.T) {
		b, g, _ := newGroupFake(t)
		g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) {
			joinedOf(b.cur()).set(rosterGroup, false) // leave event during the fetch
			return lidGroupInfo(false), nil
		}
		if _, err := b.GroupDetails(ctx, rosterGroup); err != nil {
			t.Fatal(err)
		}
		joinedState(t, b, rosterGroup, false)
	})
	t.Run("roster", func(t *testing.T) {
		b, g, _ := newGroupFake(t)
		joinedOf(b.cur()).set(rosterGroup, false)
		g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) {
			join(b)
			return nil, whatsmeow.ErrNotInGroup
		}
		if _, err := b.roster(ctx, rosterGroup, 0); err != nil {
			t.Fatal(err)
		}
		joinedState(t, b, rosterGroup, true)
	})
	t.Run("roster member after a leave", func(t *testing.T) {
		b, g, _ := newGroupFake(t)
		g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) {
			joinedOf(b.cur()).set(rosterGroup, false)
			return lidGroupInfo(false), nil
		}
		if _, err := b.roster(ctx, rosterGroup, 0); err != nil {
			t.Fatal(err)
		}
		joinedState(t, b, rosterGroup, false)
	})
}
