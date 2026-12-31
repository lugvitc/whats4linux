// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"slices"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
)

// shownMenuEntry is the shown message-menu entry labelled text (nil = none).
func shownMenuEntry(u *ui, text string) *gtk.Button {
	for i := 0; ; i++ {
		w := nthMapped("button.msg-action", i)(u)
		if w == nil {
			return nil
		}
		if slices.Contains(labels(w), text) {
			b, _ := gtk.BaseWidget(w).Cast().(*gtk.Button)
			return b
		}
	}
}

// A dialog opened from a message's menu gives the keyboard focus back to
// where it was before the menu opened: the message's menu button for a
// keyboard user (who goes on acting on that message), the composer after
// a right click. Forward first opens the selection bar, so its picker
// returns focus to the button in that bar.
func TestMessageMenuDialogsGiveFocusBack(t *testing.T) {
	var row *timelineRow
	var at time.Time
	notOnList := func(u *ui, what string) {
		if f := u.window.Focus(); f != nil {
			switch gtk.BaseWidget(f).CSSName() {
			case "listview", "scrolledwindow":
				failf("%s: the focus rests on %s, which shows nothing", what, focusName(&u.window.Window))
			}
		}
	}
	// flow opens the menu (from the chevron with the keyboard focus on
	// it, or at a point of the bubble as a right click does with the
	// focus in the composer), activates entry, waits for its dialog,
	// closes that and checks where the focus is.
	flow := func(name, entry string, keyboard bool, shown func(u *ui) bool, closeIt func(u *ui)) []uiStep {
		want := func(u *ui) gtk.Widgetter {
			if s := u.chatView.selection; entry == "Forward" && s != nil {
				return s.forward
			}
			if keyboard {
				return row.menu.chevron
			}
			return u.chatView.input.view
		}
		return []uiStep{
			{name + ": focus", func(u *ui) bool {
				row = boundRowOf(u.c.host(), fake.M3MsgOwnRecent)
				if row == nil || row.menu == nil || !row.menu.chevron.Mapped() {
					return false
				}
				gtk.BaseWidget(want(u)).GrabFocus()
				return isFocus(&u.window.Window, want(u))
			}},
			{name + ": open the menu", func(u *ui) bool {
				row.menu.ensurePopover().SetAutohide(false) // no input serial for a grab
				if keyboard {
					row.menu.chevron.Activate()
				} else {
					r := gdk.NewRectangle(10, 10, 1, 1)
					row.menu.open(&r)
				}
				return true
			}},
			// As an open menu has it: the focus is on an entry, inside
			// the popover (GTK then moves it when the menu closes).
			{name + ": focus on " + entry, func(u *ui) bool {
				b := shownMenuEntry(u, entry)
				if b == nil || !row.menu.popover.Mapped() {
					return false
				}
				b.GrabFocus()
				return isFocus(&u.window.Window, b)
			}},
			{name + ": pick " + entry, func(u *ui) bool {
				shownMenuEntry(u, entry).Activate()
				return true
			}},
			{name + ": dialog shown", shown},
			{name + ": close it", func(u *ui) bool { closeIt(u); at = time.Now(); return true }},
			{name + ": focus is back", func(u *ui) bool {
				if time.Since(at) < 300*time.Millisecond {
					return false // GTK's own focus moves and the restores are done
				}
				notOnList(u, name)
				if !isFocus(&u.window.Window, want(u)) {
					failf("%s: after the dialog closed the focus is on %s, want %s", name, focusName(&u.window.Window), stopName(gtk.BaseWidget(want(u))))
				}
				return true
			}},
		}
	}
	deleteShown := func(u *ui) bool { return u.fullPages.top() == deletePageID }
	deleteClose := func(u *ui) {
		if !pressShortcut(u.window, "Escape") {
			u.fullPages.close("")
		}
	}
	forwardStarted := false
	forwardShown := func(u *ui) bool {
		s := u.chatView.selection
		if s == nil || !s.selected[fake.M3MsgOwnRecent] || !s.forward.Mapped() {
			return false
		}
		if !forwardStarted {
			s.forward.GrabFocus()
			s.forward.Activate()
			forwardStarted = true
		}
		return forwardStateOf(u.c.host()).dialog != nil
	}
	forwardClose := func(u *ui) { pollStateOf(u.c.host()).modal.close() }
	runUISteps(t, newM3(t), Options{}, steps(
		patient(stepLoaded, 3),
		stepOpen(fake.M3DirectID),
		flow("Delete from the menu button", "Delete", true, deleteShown, deleteClose),
		flow("Delete after a right click", "Delete", false, deleteShown, deleteClose),
		flow("Forward from the menu button", "Forward", true, forwardShown, forwardClose),
		uiStep{"clear selection", func(u *ui) bool {
			u.chatView.selectMessages(false)
			return true
		}},
		// The menu closed without a choice (Escape): the same.
		uiStep{"menu only: focus", func(u *ui) bool {
			row.menu.chevron.GrabFocus()
			return isFocus(&u.window.Window, row.menu.chevron)
		}},
		uiStep{"menu only: open", func(u *ui) bool { row.menu.chevron.Activate(); return true }},
		uiStep{"menu only: shown, focus inside", func(u *ui) bool {
			b := shownMenuEntry(u, "Reply")
			if b == nil || !row.menu.popover.Mapped() {
				return false
			}
			b.GrabFocus()
			return isFocus(&u.window.Window, b)
		}},
		uiStep{"menu only: Escape", func(u *ui) bool { row.menu.popover.Popdown(); at = time.Now(); return true }},
		uiStep{"menu only: focus is back", func(u *ui) bool {
			if time.Since(at) < 300*time.Millisecond {
				return false
			}
			notOnList(u, "menu closed")
			if !isFocus(&u.window.Window, row.menu.chevron) {
				failf("after the menu closed the focus is on %s, want its menu button", focusName(&u.window.Window))
			}
			return true
		}},
	)...)
}

// When the widget that had the focus before a page is gone, the focus
// does not come to rest on a list or scroll area around it (they take
// the focus and show nothing): the page host's fallback gets it.
func TestPageFocusReturnSkipsScrollAreas(t *testing.T) {
	testUI(t)
	entry := gtk.NewButtonWithLabel("composer") // stands for the composer
	inner := gtk.NewButtonWithLabel("in the list")
	holder := gtk.NewBox(gtk.OrientationVertical, 0)
	holder.Append(inner)
	scroll := gtk.NewScrolledWindow()
	scroll.SetVExpand(true)
	scroll.SetChild(holder)
	mainBox := gtk.NewBox(gtk.OrientationVertical, 0)
	mainBox.Append(entry)
	mainBox.Append(scroll)
	h := newPageHost()
	h.refocus = func() { entry.GrabFocus() }
	ov := gtk.NewOverlay()
	ov.SetChild(mainBox)
	ov.AddOverlay(h.layer)
	win := showLaidOut(t, ov)

	focusTo(t, win, inner)
	page := gtk.NewBox(gtk.OrientationVertical, 0)
	ok := gtk.NewButtonWithLabel("OK")
	page.Append(ok)
	h.show(FullPage{ID: "p", Body: page})
	pumpFrames(t, win, 1)
	focusTo(t, win, ok)
	inner.SetVisible(false) // what the page was opened from is gone
	h.close("p")
	pumpFor(50 * time.Millisecond)
	if f := win.Focus(); f != nil && gtk.BaseWidget(f).CSSName() == "scrolledwindow" {
		t.Fatalf("the focus came to rest on the scroll area")
	}
	wantFocus(t, win, entry)
}
