// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// tabChip is the pill of tab id.
func tabChip(u *ui, id string) *gtk.Button {
	for _, t := range u.sidebar.tabs {
		if t.spec.ID == id {
			return t.button
		}
	}
	failf("no tab %s", id)
	return nil
}

// focusShown reports whether the window's focus is on a widget on screen.
func focusShown(u *ui) bool {
	f := u.window.Focus()
	return f != nil && gtk.BaseWidget(f).Mapped()
}

// stepFocusComposer focuses the open chat's composer.
func stepFocusComposer() uiStep {
	return uiStep{"focus composer", func(u *ui) bool {
		if !u.chatView.input.view.Mapped() {
			return false
		}
		u.chatView.input.view.GrabFocus()
		return isFocus(&u.window.Window, u.chatView.input.view)
	}}
}

// stepTabMovesOn presses Tab (the window's move-focus) and checks the
// focus lands on a shown widget.
func stepTabMovesOn(name string) uiStep {
	return uiStep{name, func(u *ui) bool {
		u.window.ChildFocus(gtk.DirTabForward)
		if !focusShown(u) {
			failf("%s: Tab left the focus on %s", name, focusName(&u.window.Window))
		}
		return true
	}}
}

// A tab switch that hides the focused widget (the composer of the chat
// the Communities welcome page replaces, a row of the chat list) moves
// the focus to a shown widget: the activated pill, else the chat when it
// shows, else the new tab's search field or list. Tab then moves on
// (it did nothing while the focus stayed on the hidden composer).
func TestTabSwitchMovesHiddenFocus(t *testing.T) {
	setupCommunities(t)
	registerStatus()
	probe := newATSPIProbe(t)
	active := false
	runUISteps(t, newM5(t), Options{}, steps(
		patient(stepLoaded, 3),
		stepOpenSlow(fake.M5GroupID),
		stepFocusComposer(),
		uiStep{"click Communities", func(u *ui) bool {
			active = u.window.IsActive()
			tabChip(u, communitiesTabID).Emit("clicked")
			return u.sidebar.CurrentTab() == communitiesTabID
		}},
		uiStep{"chat hidden", func(u *ui) bool { return !u.chatView.input.view.Mapped() }},
		uiStep{"focus on the pill", func(u *ui) bool {
			return isFocus(&u.window.Window, tabChip(u, communitiesTabID))
		}},
		// Assistive technologies see it (only an active window has a
		// focused node; the compositor may not activate test windows).
		stepATSPI(probe, "focused node", func() []string {
			if !active {
				return []string{"ping"}
			}
			return []string{"focused"}
		}, func(u *ui, r atspiReply) {
			if active && (!r.Found || r.Name != "Communities" || r.Role != "button") {
				failf("AT-SPI focused node: %+v", r)
			}
		}),
		stepTabMovesOn("Tab on Communities"),

		// Back to the chat: the composer takes the focus it had.
		uiStep{"click Chats", func(u *ui) bool {
			tabChip(u, tabChats).Emit("clicked")
			return u.sidebar.CurrentTab() == tabChats && u.chatView.input.view.Mapped()
		}},
		stepFocusComposer(),

		// Not from a pill (Escape from a community's group goes back
		// this way): the tab's search field.
		uiStep{"show Communities", func(u *ui) bool { u.sidebar.ShowTab(communitiesTabID); return true }},
		uiStep{"focus on the search", func(u *ui) bool { return isFocus(&u.window.Window, u.sidebar.search) }},
		stepTabMovesOn("Tab after ShowTab"),

		// The chat list hidden by Channels: the channels search.
		stepTab(tabChats),
		uiStep{"focus the chat list", func(u *ui) bool {
			if !u.sidebar.view.Mapped() {
				return false
			}
			u.sidebar.view.GrabFocus()
			return focusShown(u) && gtk.BaseWidget(u.window.Focus()).IsAncestor(u.sidebar.view)
		}},
		stepTab(channelsTabID),
		uiStep{"focus on the channels search", func(u *ui) bool {
			return isFocus(&u.window.Window, u.sidebar.search) && u.sidebar.search.PlaceholderText() == "Search channels"
		}},

		// Opening a channel from its row hides the row (the Chats tab
		// shows the chat): the opened chat takes the focus.
		patient(stepChanState(tabStateList), 3),
		uiStep{"open a channel by keyboard", func(u *ui) bool {
			r := chanTab(u).rows[0].row
			r.GrabFocus()
			r.Activate()
			return u.sidebar.CurrentTab() == tabChats
		}},
		uiStep{"focus in the opened chat", func(u *ui) bool {
			if !focusShown(u) {
				return false
			}
			if !gtk.BaseWidget(u.window.Focus()).IsAncestor(u.chatView.Root) {
				failf("focus on %s", focusName(&u.window.Window))
			}
			return true
		}},

		// Status has no search: its list, or its pill while it loads.
		stepTab(tabChats),
		uiStep{"focus the chat list again", func(u *ui) bool {
			u.sidebar.view.GrabFocus()
			return focusShown(u) && gtk.BaseWidget(u.window.Focus()).IsAncestor(u.sidebar.view)
		}},
		stepTab(statusTabID),
		uiStep{"focus in the status tab", func(u *ui) bool {
			if !focusShown(u) {
				return false
			}
			root := statusTabIn(u).Root()
			f := gtk.BaseWidget(u.window.Focus())
			if !f.IsAncestor(root) && !isFocus(&u.window.Window, root) && !isFocus(&u.window.Window, tabChip(u, statusTabID)) {
				failf("focus on %s", focusName(&u.window.Window))
			}
			return true
		}},
		stepTabMovesOn("Tab on Status"),
	)...)
}

// The fallbacks of the focus fix: a tab without a search field or
// anything focusable gives the focus to its pill; a shown focus is left
// alone; a sidebar out of a window is not touched; the last switch's
// pill wins when switches come quicker than the fix.
func TestTabSwitchRefocusFallbacks(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	for i, id := range []string{"bare", "other"} {
		registerSidebarTab(SidebarTabSpec{ID: id, Label: id, Order: 10 + i, New: func(*Host) SidebarTab {
			return &probeTab{root: gtk.NewLabel(id)}
		}})
	}
	registerSidebarTab(SidebarTabSpec{ID: "scroll", Label: "scroll", Order: 20, New: func(*Host) SidebarTab {
		return &scrollTab{}
	}})
	lone, _ := newTestSidebar(t, newSidebarBackend())
	lone.refocus(nil, 0) // no window: nothing to do

	s, _ := newTestSidebar(t, newSidebarBackend())
	s.SetChats([]model.Chat{{ID: "a@s.whatsapp.net", Name: "Alice"}, {ID: "b@s.whatsapp.net", Name: "Bob"}})
	win := showInWindow(t, s.Root)
	pumpFrames(t, win, 1)
	pill := func(id string) *gtk.Button {
		for _, tab := range s.tabs {
			if tab.spec.ID == id {
				return tab.button
			}
		}
		t.Fatalf("no tab %s", id)
		return nil
	}

	// The chat list hidden by a tab with nothing to focus: its pill.
	s.view.GrabFocus()
	pumpFor(20 * time.Millisecond)
	if f := win.Focus(); f == nil || !gtk.BaseWidget(f).IsAncestor(s.view) {
		t.Fatalf("chat list not focused: %s", focusName(win))
	}
	s.ShowTab("bare")
	if !focusHidden(win) {
		t.Fatal("the switch did not hide the focus")
	}
	pumpFor(20 * time.Millisecond)
	if !isFocus(win, pill("bare")) {
		t.Fatalf("focus on %s, want the bare pill", focusName(win))
	}

	// A shown focus stays (the pill of the tab switched from); unknown
	// tabs are ignored.
	s.ShowTab("nope")
	s.ShowTab("other")
	pumpFor(20 * time.Millisecond)
	if !isFocus(win, pill("bare")) || s.CurrentTab() != "other" {
		t.Fatalf("focus on %s, want the bare pill", focusName(win))
	}

	// Two switches before the fix runs: the last pill.
	s.ShowTab(tabChats)
	pumpFor(20 * time.Millisecond)
	s.view.GrabFocus()
	pumpFor(20 * time.Millisecond)
	s.showTab("bare", pill("bare"))
	s.showTab("other", pill("other"))
	pumpFor(20 * time.Millisecond)
	if !isFocus(win, pill("other")) {
		t.Fatalf("focus on %s, want the other pill", focusName(win))
	}

	// The old page held the focus: GtkStack moves it into the new page
	// (here onto a focusable scrolled window), which
	// is placed like a hidden focus: the pill that switched, else the
	// tab's pill (its page has nothing else).
	focusChatList := func() {
		t.Helper()
		s.ShowTab(tabChats)
		pumpFor(20 * time.Millisecond)
		s.view.GrabFocus()
		pumpFor(20 * time.Millisecond)
	}
	focusChatList()
	s.showTab("scroll", pill("scroll"))
	if f := win.Focus(); f == nil || !gtk.BaseWidget(f).Mapped() || isFocus(win, pill("scroll")) {
		t.Fatalf("the stack did not move the focus into the page: %s", focusName(win))
	}
	pumpFor(20 * time.Millisecond)
	if !isFocus(win, pill("scroll")) {
		t.Fatalf("focus on %s, want the scroll pill", focusName(win))
	}
	focusChatList()
	s.ShowTab("scroll")
	pumpFor(20 * time.Millisecond)
	if !isFocus(win, pill("scroll")) {
		t.Fatalf("focus on %s, want the scroll pill", focusName(win))
	}
	// A focus the caller set after the switch stays.
	focusChatList()
	s.ShowTab("scroll")
	pill("bare").GrabFocus()
	pumpFor(20 * time.Millisecond)
	if !isFocus(win, pill("bare")) {
		t.Fatalf("focus on %s, want the bare pill", focusName(win))
	}
}

// scrollTab is a tab whose page's first focusable widget is a plain
// scrolled window (it takes the focus itself; minsize.go's wrappers no
// longer do around text).
type scrollTab struct{ root *gtk.ScrolledWindow }

func (p *scrollTab) Root() gtk.Widgetter {
	if p.root == nil {
		p.root = gtk.NewScrolledWindow()
		p.root.SetChild(gtk.NewLabel("text"))
	}
	return p.root
}
func (p *scrollTab) Shown()        {}
func (p *scrollTab) Hidden()       {}
func (p *scrollTab) Filter(string) {}
