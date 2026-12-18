//go:build !race

package gtkui

import (
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

// entranceOf is the entranceReplay class w carries ("" = none). Every
// replay changes it, so an unchanged value means no pop.
func entranceOf(w gtk.Widgetter) string {
	b := gtk.BaseWidget(w)
	switch {
	case b.HasCSSClass("motion-in") && b.HasCSSClass("motion-again"):
		return "both"
	case b.HasCSSClass("motion-in"):
		return "in"
	case b.HasCSSClass("motion-again"):
		return "again"
	}
	return ""
}

// noAnimations turns gtk-enable-animations off for the test.
func noAnimations(t *testing.T) {
	t.Helper()
	settings := gtk.SettingsGetDefault()
	was := animationsEnabled()
	settings.SetObjectProperty("gtk-enable-animations", false)
	t.Cleanup(func() { settings.SetObjectProperty("gtk-enable-animations", was) })
	if animationsEnabled() {
		t.Fatal("animations still enabled")
	}
}

// The unread badge pops when its chat's count changes, never because the
// row was mapped again or recycled for another chat.
func TestChatRowBadgePop(t *testing.T) {
	testUI(t)
	r := newChatRow(&Context{Now: time.Now})
	win := gtk.NewWindow()
	win.SetChild(r.root)
	win.Present()
	defer win.Destroy()
	bind := func(c model.Chat) { r.bind(c, false, false, chatT0) }
	popped := func(what string, w gtk.Widgetter, before string, want bool) string {
		t.Helper()
		got := entranceOf(w)
		if got == "both" || (got != before) != want || (want && got == "") {
			t.Fatalf("%s: entrance %q -> %q, want pop=%v", what, before, got, want)
		}
		return got
	}

	a := model.Chat{ID: "a@s.whatsapp.net", Name: "Ann"}
	bind(a)
	cls := popped("first bind", r.badge, "", false)
	a.Unread = 2
	bind(a)
	cls = popped("0 to 2", r.badge, cls, true)
	bind(a)
	cls = popped("same count", r.badge, cls, false)
	a.Unread = 3
	bind(a)
	cls = popped("2 to 3", r.badge, cls, true)

	// Remapping (Archived and back, a tab switch, the window restored
	// from the tray, scrolling) replays nothing.
	pumpUntil(t, "row mapped", func() bool { return r.badge.Mapped() })
	for i := 0; i < 2; i++ {
		r.root.SetVisible(false)
		pumpFor(20 * time.Millisecond)
		r.root.SetVisible(true)
		pumpUntil(t, "row remapped", func() bool { return r.badge.Mapped() })
		cls = popped("remap", r.badge, cls, false)
	}

	a.Unread = 0
	bind(a)
	cls = popped("read", r.badge, cls, false)
	if r.badge.Visible() {
		t.Fatal("badge shown at 0")
	}
	a.Unread = 1
	bind(a)
	popped("0 to 1 again", r.badge, cls, true)

	// Recycled for another chat: its badge shows without a pop, and the
	// previous chat's pop is dropped.
	b := model.Chat{ID: "b@s.whatsapp.net", Name: "Bo", Unread: 5}
	bind(b)
	cls = popped("recycled", r.badge, "", false)
	if cls != "" || !r.badge.Visible() || r.badge.Text() != "5" {
		t.Fatalf("recycled badge %q %q", cls, r.badge.Text())
	}
	bind(a) // back to a, same count it had: still a recycle
	popped("recycled back", r.badge, "", false)
}

// The marked-unread dot follows the same rule.
func TestChatRowDotPop(t *testing.T) {
	testUI(t)
	r := newChatRow(&Context{Now: time.Now})
	bind := func(c model.Chat) { r.bind(c, false, false, chatT0) }
	a := model.Chat{ID: "a@s.whatsapp.net", Name: "Ann"}
	bind(a)
	a.MarkedUnread = true
	bind(a)
	cls := entranceOf(r.dot)
	if cls == "" || !r.dot.Visible() || entranceOf(r.badge) != "" {
		t.Fatalf("marked unread: dot %q badge %q", cls, entranceOf(r.badge))
	}
	bind(a)
	if entranceOf(r.dot) != cls {
		t.Fatal("dot popped on a rebind")
	}
	// A count replaces the dot: the badge pops, the dot hides.
	a.Unread = 1
	bind(a)
	if r.dot.Visible() || entranceOf(r.badge) == "" || entranceOf(r.dot) != cls {
		t.Fatal("dot to badge")
	}
	z := model.Chat{ID: "z@s.whatsapp.net", Name: "Zed", MarkedUnread: true}
	bind(z)
	if !r.dot.Visible() || entranceOf(r.dot) != "" || entranceOf(r.badge) != "" {
		t.Fatal("recycled dot popped or kept a pop")
	}
}

// Leaving Archived remaps every inbox row: no badge replays.
func TestSidebarBadgesStillOnReturn(t *testing.T) {
	testUI(t)
	s := NewSidebar(&Context{})
	chats := drawerChats(4, 1)
	for i := range chats {
		chats[i].Unread = i + 1
	}
	s.SetChats(chats)
	defer shownSidebar(t, s, 4)()
	// Without animations the drawer switches at once, so the inbox unmaps
	// and maps again without waiting for frames.
	noAnimations(t)
	before := map[*chatRow]string{}
	for _, r := range boundRows(s) {
		before[r] = entranceOf(r.badge)
	}
	s.ShowArchived(true)
	pumpUntil(t, "archive shown", func() bool { return !s.inbox.view.Mapped() && s.archive.view.Mapped() })
	s.ShowArchived(false)
	pumpUntil(t, "inbox shown", func() bool { return s.inbox.view.Mapped() && !s.archive.view.Mapped() })
	for r, cls := range before {
		if got := entranceOf(r.badge); got != cls {
			t.Fatalf("badge of %s replayed: %q -> %q", r.id, cls, got)
		}
	}
	// A new message still pops its chat's badge.
	s.Apply(model.Event{Type: model.EventNewMessage, Message: &model.Message{ID: "m1", ChatID: chats[0].ID, Text: "hi", At: chatT0.Add(time.Minute)}})
	r := boundRows(s)[chats[0].ID]
	if r == nil || r.unread != 2 || entranceOf(r.badge) == before[r] {
		t.Fatal("new message did not pop the badge")
	}
}
