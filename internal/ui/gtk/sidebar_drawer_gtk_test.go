//go:build !race

package gtkui

import (
	"fmt"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

// drawerChats is n inbox chats followed by archived ones.
func drawerChats(n, archived int) []model.Chat {
	chats := make([]model.Chat, n+archived)
	for i := range chats {
		chats[i] = model.Chat{ID: fmt.Sprintf("555%04d@s.whatsapp.net", i), Name: fmt.Sprintf("Chat %d", i), LastAt: chatT0.Add(-time.Duration(i) * time.Minute), Archived: i >= n}
	}
	return chats
}

// applyShown applies ev and waits until the list shows it (refreshSoon).
func applyShown(t *testing.T, s *Sidebar, ev model.Event) {
	t.Helper()
	s.Apply(ev)
	pumpUntil(t, "event shown", func() bool { return s.arrivalTimer == 0 })
}

// wantDrawer fails unless the drawer shows page with transition typ for ms.
func wantDrawer(t *testing.T, s *Sidebar, what, page string, typ gtk.StackTransitionType, ms uint) {
	t.Helper()
	if got := s.drawer.VisibleChildName(); got != page {
		t.Fatalf("%s: drawer shows %q, want %q", what, got, page)
	}
	if got := s.drawer.TransitionType(); got != typ {
		t.Fatalf("%s: transition %v, want %v", what, got, typ)
	}
	if typ != gtk.StackTransitionTypeNone && s.drawer.TransitionDuration() != ms {
		t.Fatalf("%s: duration %d, want %d", what, s.drawer.TransitionDuration(), ms)
	}
}

// Everything of the archive (back row, list, empty text) slides in as one
// page over the inbox; the inbox's chips and archived entry stay put
// under it rather than popping.
func TestSidebarArchiveDrawer(t *testing.T) {
	testUI(t)
	s := NewSidebar(&Context{})
	chats := drawerChats(4, 2)
	s.SetChats(chats)
	defer shownSidebar(t, s, 4)()

	// Structure: the inbox page holds the chips, the entry and its list.
	for name, w := range map[string]gtk.Widgetter{"chips": s.filters.root, "entry": s.archivedEntry, "body": s.inbox.body} {
		if !gtk.BaseWidget(w).IsAncestor(s.inbox.root) {
			t.Fatalf("%s outside the inbox page", name)
		}
	}
	if s.drawer.ChildByName(sidebarList) == nil || !sameObject(s.drawer.ChildByName(sidebarList), s.inbox.root) {
		t.Fatal("inbox page not in the drawer")
	}
	if s.archive != nil || s.archivedHeader.Parent() != nil {
		t.Fatal("archive built before use")
	}
	inboxRows := boundRows(s)

	s.archivedEntry.Emit("clicked")
	wantDrawer(t, s, "open", sidebarArchive, gtk.StackTransitionTypeOverRight, motionPage)
	if !sameObject(s.drawer.ChildByName(sidebarArchive), s.archive.root) || !s.archivedHeader.IsAncestor(s.archive.root) || !s.archive.body.IsAncestor(s.archive.root) {
		t.Fatal("archive header and list are not one sliding page")
	}
	if !s.archive.root.HasCSSClass(drawerPageClass) {
		t.Fatal("archive page is not opaque")
	}
	if animationsEnabled() && !s.drawer.TransitionRunning() {
		t.Fatal("archive did not animate")
	}
	// Nothing in the covered inbox changes while the drawer slides.
	if !s.filters.root.Visible() || !s.archivedEntry.Visible() || !s.archivedHeader.Visible() {
		t.Fatal("chips, entry or header popped")
	}
	// The slide's end waits for frames the compositor may throttle: wait
	// for what the start of the slide does (mapping the page) instead.
	pumpUntil(t, "archive shown", func() bool { return len(boundRows(s)) == 2 })

	s.archivedHeader.Emit("clicked")
	wantDrawer(t, s, "back", sidebarList, gtk.StackTransitionTypeUnderLeft, motionExit(motionPage))
	if !s.filters.root.Visible() || !s.archivedEntry.Visible() {
		t.Fatal("inbox not in its final state while uncovered")
	}
	pumpUntil(t, "inbox shown", func() bool { return s.inbox.view.Mapped() })

	// Rapid toggling: each switch picks the direction of its own target
	// and the inbox keeps its rows.
	s.ShowArchived(true)
	s.ShowArchived(false)
	wantDrawer(t, s, "quick back", sidebarList, gtk.StackTransitionTypeUnderLeft, motionExit(motionPage))
	s.ShowArchived(true)
	wantDrawer(t, s, "quick reopen", sidebarArchive, gtk.StackTransitionTypeOverRight, motionPage)
	s.ShowArchived(true) // already open: the running slide is left alone
	wantDrawer(t, s, "reopen no-op", sidebarArchive, gtk.StackTransitionTypeOverRight, motionPage)
	s.ShowArchived(false)
	pumpUntil(t, "settled", func() bool { return s.inbox.view.Mapped() })
	for id, r := range inboxRows {
		if boundRows(s)[id] != r {
			t.Fatalf("inbox row %s rebuilt by toggling", id)
		}
	}

	// A data refresh while open does not slide again.
	s.ShowArchived(true)
	s.Apply(model.Event{Type: model.EventChatMuted, ChatID: chats[4].ID, Muted: true})
	wantDrawer(t, s, "refresh", sidebarArchive, gtk.StackTransitionTypeOverRight, motionPage)
	s.ShowArchived(false)
}

// The archive's own empty state slides in with it; a search stays shared.
func TestSidebarArchiveDrawerSearch(t *testing.T) {
	testUI(t)
	s := NewSidebar(&Context{})
	s.SetChats(drawerChats(4, 2))
	defer shownSidebar(t, s, 4)()

	s.search.SetText("zzz")
	pumpUntil(t, "inbox no-match", func() bool {
		return s.inbox.body.VisibleChildName() == sidebarEmpty
	})
	s.ShowArchived(true)
	wantDrawer(t, s, "empty archive", sidebarArchive, gtk.StackTransitionTypeOverRight, motionPage)
	if s.archive.body.VisibleChildName() != sidebarEmpty || s.archive.empty.Text() != emptyNoMatches || !s.archive.empty.IsAncestor(s.archive.root) {
		t.Fatalf("archive no-match = %q", s.archive.empty.Text())
	}
	if s.search.Text() != "zzz" {
		t.Fatal("search text not shared")
	}
	// Typing in the archive switches its body without moving the drawer.
	s.search.SetText("Chat 5")
	pumpUntil(t, "archive search result", func() bool {
		return s.archive.body.VisibleChildName() == sidebarArchive && s.ids.NItems() == 1
	})
	wantDrawer(t, s, "search in archive", sidebarArchive, gtk.StackTransitionTypeOverRight, motionPage)
	s.ShowArchived(false)
	wantDrawer(t, s, "back with search", sidebarList, gtk.StackTransitionTypeUnderLeft, motionExit(motionPage))
	// The inbox search also finds the archived chat (tagged).
	if s.body.VisibleChildName() != sidebarList || s.ids.NItems() != 1 || s.ids.String(0) != "5550005@s.whatsapp.net" {
		t.Fatal("inbox search not applied on return")
	}
	s.search.SetText("")
	pumpUntil(t, "inbox restored after search", func() bool {
		return s.inbox.body.VisibleChildName() == sidebarList && s.ids.NItems() == 4
	})
}

// Unarchiving the last archived chat closes the drawer the same way as
// the back row; a logout jumps back without sliding.
func TestSidebarArchiveDrawerEmptied(t *testing.T) {
	testUI(t)
	s := NewSidebar(&Context{})
	chats := drawerChats(3, 2)
	s.SetChats(chats)
	defer shownSidebar(t, s, 3)()

	s.ShowArchived(true)
	first := chats[3]
	first.Archived = false
	applyShown(t, s, model.Event{Type: model.EventChatUpdate, Chat: &first})
	wantDrawer(t, s, "one left", sidebarArchive, gtk.StackTransitionTypeOverRight, motionPage)
	last := chats[4]
	last.Archived = false
	applyShown(t, s, model.Event{Type: model.EventChatUpdate, Chat: &last})
	wantDrawer(t, s, "emptied", sidebarList, gtk.StackTransitionTypeUnderLeft, motionExit(motionPage))
	if s.Archived() || s.archivedEntry.Visible() || s.ids.NItems() != 5 {
		t.Fatal("inbox after the archive emptied")
	}
	s.ShowArchived(true) // nothing archived: ignored
	wantDrawer(t, s, "empty open", sidebarList, gtk.StackTransitionTypeUnderLeft, motionExit(motionPage))

	last.Archived = true
	s.Apply(model.Event{Type: model.EventChatUpdate, Chat: &last})
	s.ShowArchived(true)
	s.Reset()
	wantDrawer(t, s, "logout", sidebarList, gtk.StackTransitionTypeNone, 0)
	if s.drawer.TransitionRunning() {
		t.Fatal("logout slid the archive away")
	}
}

// The keyboard focus follows the drawer: into the archive's back row, and
// back to the archived entry (or the list) when the archive closes.
func TestSidebarArchiveDrawerFocus(t *testing.T) {
	testUI(t)
	s := NewSidebar(&Context{})
	chats := drawerChats(3, 2)
	s.SetChats(chats)
	defer shownSidebar(t, s, 3)()
	win := windowOf(s.Root)

	if !s.archivedEntry.GrabFocus() {
		t.Fatal("entry not focusable")
	}
	s.archivedEntry.Emit("clicked")
	if f := win.Focus(); f == nil || !gtk.BaseWidget(f).IsAncestor(s.archive.root) && !sameObject(f, s.archivedHeader) {
		t.Fatal("focus stayed on the covered inbox")
	}
	pumpUntil(t, "archive rows", func() bool { return len(boundRows(s)) == 2 })
	if !gtk.BaseWidget(s.archive.view).ChildFocus(gtk.DirTabForward) {
		t.Fatal("archive list not focusable")
	}
	if !s.escape() {
		t.Fatal("escape did not close the archive")
	}
	if !sameObject(win.Focus(), s.archivedEntry) {
		t.Fatalf("focus after escape on %T", win.Focus())
	}

	// Focus on the back row, then the archive empties: the entry is gone,
	// so the focus goes to the inbox list.
	s.ShowArchived(true)
	if !s.archivedHeader.GrabFocus() {
		t.Fatal("header not focusable")
	}
	for _, c := range chats[3:] {
		c.Archived = false
		applyShown(t, s, model.Event{Type: model.EventChatUpdate, Chat: &c})
	}
	if f := win.Focus(); s.Archived() || f == nil || !gtk.BaseWidget(f).IsAncestor(s.inbox.body) {
		t.Fatal("focus left behind in the closed archive")
	}

	// A focus outside the archive is left alone.
	last := chats[4]
	s.Apply(model.Event{Type: model.EventChatUpdate, Chat: &last})
	s.ShowArchived(true)
	if !s.search.GrabFocus() {
		t.Fatal("search not focusable")
	}
	s.ShowArchived(false)
	if f := win.Focus(); f == nil || !sameObject(f, s.search) && !gtk.BaseWidget(f).IsAncestor(s.searchBar) {
		t.Fatal("a focus outside the archive moved")
	}
	if focusWithin(gtk.NewLabel(""), s.inbox.root) {
		t.Fatal("focusWithin outside a window")
	}
}
