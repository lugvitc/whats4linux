package gtkui

import (
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestUnreadPops(t *testing.T) {
	for _, c := range []struct {
		name      string
		old, cur  unreadState
		badge, dt bool
	}{
		{"first bind", unreadState{}, unreadState{"a", 3, false}, false, false},
		{"first bind dot", unreadState{}, unreadState{"a", 0, true}, false, false},
		{"0 to N", unreadState{"a", 0, false}, unreadState{"a", 2, false}, true, false},
		{"N to M", unreadState{"a", 2, false}, unreadState{"a", 5, false}, true, false},
		{"N to fewer", unreadState{"a", 5, false}, unreadState{"a", 1, false}, true, false},
		{"unchanged", unreadState{"a", 2, false}, unreadState{"a", 2, false}, false, false},
		{"read", unreadState{"a", 2, false}, unreadState{"a", 0, false}, false, false},
		{"still read", unreadState{"a", 0, false}, unreadState{"a", 0, false}, false, false},
		{"marked unread", unreadState{"a", 0, false}, unreadState{"a", 0, true}, false, true},
		{"still marked", unreadState{"a", 0, true}, unreadState{"a", 0, true}, false, false},
		{"unmarked", unreadState{"a", 0, true}, unreadState{"a", 0, false}, false, false},
		{"dot to count", unreadState{"a", 0, true}, unreadState{"a", 1, false}, true, false},
		{"count to dot", unreadState{"a", 4, false}, unreadState{"a", 0, true}, false, true},
		{"recycled to unread", unreadState{"a", 0, false}, unreadState{"b", 7, false}, false, false},
		{"recycled same count", unreadState{"a", 7, false}, unreadState{"b", 7, false}, false, false},
		{"recycled to dot", unreadState{"a", 0, false}, unreadState{"b", 0, true}, false, false},
		{"negative count", unreadState{"a", 0, false}, unreadState{"a", -1, false}, false, false},
	} {
		badge, dot := unreadPops(c.old, c.cur)
		if badge != c.badge || dot != c.dt {
			t.Errorf("%s: unreadPops = %v %v, want %v %v", c.name, badge, dot, c.badge, c.dt)
		}
	}
}

func TestUnreadMemory(t *testing.T) {
	chat := func(id string, unread int, marked bool) model.Chat {
		return model.Chat{ID: id, Unread: unread, MarkedUnread: marked}
	}
	m := newUnreadMemory()
	shown := func(what string, c model.Chat, badge, dot bool) {
		t.Helper()
		b, d := m.shown(unreadStateOf(c))
		if b != badge || d != dot {
			t.Fatalf("%s: shown = %v %v, want %v %v", what, b, d, badge, dot)
		}
	}

	// Unknown chats (the first load) never pop; known ones pop when their
	// own count or dot changed, whichever row shows them.
	shown("first sight", chat("a", 3, false), false, false)
	shown("first sight dot", chat("d", 0, true), false, false)
	shown("same count", chat("a", 3, false), false, false)
	shown("count up", chat("a", 4, false), true, false)
	shown("count down", chat("a", 1, false), true, false)
	shown("read", chat("a", 0, false), false, false)
	shown("unread again", chat("a", 1, false), true, false)
	shown("dot kept", chat("d", 0, true), false, false)
	shown("dot cleared", chat("d", 0, false), false, false)
	shown("dot back", chat("d", 0, true), false, true)
	shown("marked with a count shows the badge", chat("d", 2, true), true, false)

	// sync records chats no row has shown yet, so a chat first bound
	// after its count changed (deep in the list, moved to the top) pops;
	// it keeps the last shown state of known chats.
	m.sync([]model.Chat{chat("a", 9, false), chat("d", 2, true), chat("n", 1, false)})
	if got := m.seen["n"]; got != (unreadState{"n", 1, false}) {
		t.Fatalf("new chat recorded as %+v", got)
	}
	if got := m.seen["a"]; got.unread != 1 {
		t.Fatalf("sync overwrote a known chat: %+v", got)
	}
	shown("never shown, unchanged", chat("n", 1, false), false, false)
	m.sync([]model.Chat{chat("a", 9, false), chat("d", 2, true), chat("n", 2, false)})
	shown("never shown before its count changed", chat("n", 2, false), true, false)
	shown("changed since last shown", chat("a", 9, false), true, false)

	// A chat that left the list is forgotten: back again, it starts
	// afresh without a pop.
	m.sync([]model.Chat{chat("a", 9, false)})
	if len(m.seen) != 1 {
		t.Fatalf("pruned memory = %v", m.seen)
	}
	m.sync([]model.Chat{chat("a", 9, false), chat("d", 5, false)})
	shown("re-added", chat("d", 5, false), false, false)

	// Logout forgets everything.
	m.reset()
	if len(m.seen) != 0 {
		t.Fatalf("reset kept %v", m.seen)
	}
	shown("after reset", chat("a", 12, false), false, false)
	m.sync(nil)
	if len(m.seen) != 0 {
		t.Fatalf("sync(nil) kept %v", m.seen)
	}
}

func TestUnreadStateOf(t *testing.T) {
	for _, c := range []struct {
		chat model.Chat
		want unreadState
	}{
		{model.Chat{ID: "a"}, unreadState{"a", 0, false}},
		{model.Chat{ID: "a", Unread: 2}, unreadState{"a", 2, false}},
		{model.Chat{ID: "a", MarkedUnread: true}, unreadState{"a", 0, true}},
		{model.Chat{ID: "a", Unread: 2, MarkedUnread: true}, unreadState{"a", 2, false}},
		{model.Chat{ID: "a", Unread: -1, MarkedUnread: true}, unreadState{"a", -1, true}},
	} {
		if got := unreadStateOf(c.chat); got != c.want {
			t.Errorf("unreadStateOf(%+v) = %+v, want %+v", c.chat, got, c.want)
		}
	}
}
