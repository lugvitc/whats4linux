//go:build !race

package gtkui

import (
	"fmt"
	"slices"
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
	appCSS(t, win)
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
	pumpUntil(t, "row mapped", func() bool { return r.badge.Mapped() })
	bind(a)
	cls = popped("2 to 3", r.badge, cls, true)
	// The pop paints: the badge fades in. (The control for the remap
	// checks below: a replayed entrance would show the same way.)
	if !fadesWithin(t, win, r.badge, 120*time.Millisecond) {
		t.Fatal("the pop did not paint a fade")
	}
	pumpFor(300 * time.Millisecond) // past the 170ms pop

	// Remapping (Archived and back, a tab switch, the window restored
	// from the tray, scrolling) replays nothing: the classes stay, and
	// GTK does not restart their CSS animation either.
	for i := 0; i < 2; i++ {
		r.root.SetVisible(false)
		pumpFor(20 * time.Millisecond)
		r.root.SetVisible(true)
		pumpUntil(t, "row remapped", func() bool { return r.badge.Mapped() })
		cls = popped("remap", r.badge, cls, false)
		if fadesWithin(t, win, r.badge, 120*time.Millisecond) {
			t.Fatal("remapping replayed the pop")
		}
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

// badgeMark is the row showing a chat and its badge's entrance class.
type badgeMark struct {
	row *chatRow
	cls string
}

// badgeMarks is a badgeMark for every bound chat.
type badgeMarks map[string]badgeMark

func markBadges(s *Sidebar) badgeMarks {
	m := badgeMarks{}
	for id, r := range boundRows(s) {
		m[id] = badgeMark{r, entranceOf(r.badge)}
	}
	return m
}

// popped reports whether chat id's badge popped since m was taken: on
// the same row its entrance class changed; on another row (a recycle
// clears the class) it carries one.
func (m badgeMarks) popped(s *Sidebar, id string) bool {
	r := boundRows(s)[id]
	if r == nil {
		return false
	}
	if was, ok := m[id]; ok && was.row == r {
		return entranceOf(r.badge) != was.cls
	}
	return entranceOf(r.badge) != ""
}

// newMessage delivers a message to chat id at minute min after chatT0.
func newMessage(s *Sidebar, id string, min int) {
	s.Apply(model.Event{Type: model.EventNewMessage, Message: &model.Message{
		ID: fmt.Sprintf("m%s-%d", id, min), ChatID: id, Text: "hi", At: chatT0.Add(time.Duration(min) * time.Minute)}})
}

// A message to a chat lower in the list moves it to the top, onto
// another row widget: its badge pops all the same, and no other badge
// does though their rows shift.
func TestSidebarBadgePopsOnMoveToTop(t *testing.T) {
	testUI(t)
	s := NewSidebar(&Context{})
	chats := drawerChats(5, 0)
	for i := range chats {
		chats[i].Unread = i + 1
	}
	s.SetChats(chats)
	defer shownSidebar(t, s, 5)()
	for _, c := range chats {
		if markBadges(s)[c.ID].cls != "" {
			t.Fatalf("%s popped on the first load", c.ID)
		}
	}
	for n, i := range []int{2, 4, 1} { // each moves to the top in turn
		id := chats[i].ID
		marks := markBadges(s)
		newMessage(s, id, n+1)
		want := chats[i].Unread + 1
		chats[i].Unread = want
		if !iterate(func() bool { r := boundRows(s)[id]; return r != nil && r.unread == want }) {
			t.Fatalf("%s not rebound with %d unread", id, want)
		}
		if s.list.position(id) != 0 {
			t.Fatalf("%s at %d, want the top", id, s.list.position(id))
		}
		if !marks.popped(s, id) {
			t.Fatalf("move %d: the badge of %s moved to the top did not pop", n, id)
		}
		for _, c := range chats {
			if c.ID != id && marks.popped(s, c.ID) {
				t.Fatalf("move %d: the badge of %s popped as its row shifted", n, c.ID)
			}
		}
	}
}

// A count read elsewhere going down pops (the number changed), reading
// it all does not; a chat that left the list and comes back starts
// afresh; a logout forgets every chat.
func TestSidebarBadgePopEdges(t *testing.T) {
	testUI(t)
	s := NewSidebar(&Context{})
	chats := drawerChats(4, 0)
	for i := range chats {
		chats[i].Unread = 3
	}
	s.SetChats(chats)
	defer shownSidebar(t, s, 4)()
	set := func(what string, cs []model.Chat, rows int) badgeMarks {
		t.Helper()
		marks := markBadges(s)
		s.SetChats(cs)
		if !iterate(func() bool {
			b := boundRows(s)
			if len(b) != rows {
				return false
			}
			for _, c := range cs {
				if r := b[c.ID]; r == nil || r.unread != c.Unread {
					return false
				}
			}
			return true
		}) {
			t.Fatalf("%s: rows not rebound", what)
		}
		return marks
	}

	down := slices.Clone(chats)
	down[1].Unread = 1
	down[2].Unread = 0
	marks := set("read elsewhere", down, 4)
	if !marks.popped(s, down[1].ID) || marks.popped(s, down[2].ID) || marks.popped(s, down[0].ID) {
		t.Fatalf("3 to 1 pops %v, 3 to 0 pops %v, unchanged pops %v",
			marks.popped(s, down[1].ID), marks.popped(s, down[2].ID), marks.popped(s, down[0].ID))
	}

	// Removed (deleted, left), then back with another count: no pop.
	gone := slices.Clone(down[:3])
	set("removed", gone, 3)
	if _, ok := s.unread.seen[down[3].ID]; ok {
		t.Fatal("a removed chat stays in the unread memory")
	}
	back := slices.Clone(down)
	back[3].Unread = 9
	marks = set("re-added", back, 4)
	if marks.popped(s, back[3].ID) {
		t.Fatal("a re-added chat popped")
	}

	// Logout, then the same account's chats again: nothing pops.
	s.Reset()
	if len(s.unread.seen) != 0 {
		t.Fatalf("logout kept %d chats in the unread memory", len(s.unread.seen))
	}
	again := slices.Clone(back)
	again[0].Unread = 7
	marks = set("login", again, 4)
	for _, c := range again {
		if marks.popped(s, c.ID) {
			t.Fatalf("%s popped after a logout", c.ID)
		}
	}
}

// A chat moving to the top while the list is scrolled down pops, at once
// or when it scrolls into view if the list unbound its row meanwhile (its
// count changed since it was last shown); scrolling never pops a badge,
// the moved chat's included once it has popped.
func TestSidebarBadgeMoveWhileScrolled(t *testing.T) {
	testUI(t)
	s := NewSidebar(&Context{})
	chats := drawerChats(200, 0) // far taller than any window
	for i := range chats {
		chats[i].Unread = i%3 + 1
	}
	s.SetChats(chats)
	win := gtk.NewWindow()
	win.SetDefaultSize(380, 700)
	win.SetChild(s.Root)
	win.Present()
	defer win.Destroy()
	if !iterate(func() bool { return boundRows(s)[chats[0].ID] != nil }) {
		t.Fatal("top rows not bound")
	}
	adj := s.inbox.view.VAdjustment()
	scrollTo := func(what string, bottom bool, id string) {
		t.Helper()
		if !iterate(func() bool {
			v := 0.0
			if bottom {
				v = adj.Upper() - adj.PageSize()
			}
			adj.SetValue(v)
			return adj.Value() == v && boundRows(s)[id] != nil
		}) {
			t.Fatalf("%s: %s not bound at %v", what, id, adj.Value())
		}
		pumpFor(30 * time.Millisecond)
	}
	unpopped := func(what string, marks badgeMarks, skip string) {
		t.Helper()
		for id := range boundRows(s) {
			if id != skip && marks.popped(s, id) {
				t.Fatalf("%s: the badge of %s popped", what, id)
			}
		}
	}
	marks := markBadges(s)
	scrollTo("down", true, chats[199].ID)
	unpopped("scrolled down", marks, "")
	moved := chats[197].ID
	if boundRows(s)[moved] == nil {
		t.Fatal("the chat to move is not shown")
	}
	marks = markBadges(s)
	newMessage(s, moved, 1)
	if !iterate(func() bool { return s.list.position(moved) == 0 }) {
		t.Fatalf("moved chat at %d", s.list.position(moved))
	}
	pumpFor(30 * time.Millisecond)
	unpopped("moved", marks, moved)
	scrollTo("up", false, moved)
	unpopped("scrolled up", marks, moved)
	if r := boundRows(s)[moved]; r.unread != chats[197].Unread+1 || entranceOf(r.badge) == "" {
		t.Fatalf("the moved chat did not pop: %d unread, entrance %q", r.unread, entranceOf(r.badge))
	}
	marks = markBadges(s)
	scrollTo("down again", true, chats[199].ID)
	scrollTo("up again", false, moved)
	unpopped("scrolled down and up", marks, "")
}
