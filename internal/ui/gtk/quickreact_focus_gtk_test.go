// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"fmt"
	"testing"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// pointerClick clicks w as GtkButton's click gesture does: the press
// focuses a button that takes the focus on click, then "clicked" runs.
func pointerClick(b *gtk.Button) {
	if b.FocusOnClick() && b.Focusable() && b.CanFocus() {
		b.GrabFocus()
	}
	b.Emit("clicked")
}

// focusName names the window's focus widget for failure messages.
func focusName(win *gtk.Window) string {
	f := win.Focus()
	if f == nil {
		return "<none>"
	}
	w := gtk.BaseWidget(f)
	return fmt.Sprintf("%s.%v", w.Type().Name(), w.CSSClasses())
}

func isFocus(win *gtk.Window, w gtk.Widgetter) bool {
	f := win.Focus()
	return f != nil && coreglib.InternObject(gtk.BaseWidget(f)).Native() == coreglib.InternObject(gtk.BaseWidget(w)).Native()
}

// The hover 🙂 button shows while the pointer is on the row or the row
// holds the focus (keyboard users). A mouse click must not leave the
// focus on it once the picker closes (it stayed visible until another
// message was selected); keyboard users keep it focused.
func TestQuickReactFocusAfterPicker(t *testing.T) {
	isolateExtensions(t)
	memoryEmojiState(t)
	registerReactions()
	b := &reactUIBackend{extBackend: newExtBackend()}
	var (
		p    *quickReactPart
		win  *gtk.Window
		row  *gtk.Box
		rp   *reactionPicker
		wait int
	)
	settle := func(name string, ok func() bool, detail func() string) uiStep {
		return uiStep{name, func(u *ui) bool {
			if ok() {
				wait = 0
				return true
			}
			if wait++; wait > 25 {
				failf("%s: %s", name, detail())
			}
			return false
		}}
	}
	var composer *gtk.TextView
	focusDetail := func() string {
		return fmt.Sprintf("focus %s, row focus-within %v (window active %v)", focusName(win),
			row.StateFlags()&gtk.StateFlagFocusWithin != 0, win.IsActive())
	}
	backOnComposer := func() bool {
		// Focus state flags follow the focus only in the active window
		// (another test process may hold the activation).
		return isFocus(win, composer) && (!win.IsActive() || row.StateFlags()&gtk.StateFlagFocusWithin == 0)
	}
	pickerMapped := func() bool { return rp.pop != nil && rp.pop.Mapped() }
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(reactChat),
		uiStep{"part bound", func(u *ui) bool {
			var ok bool
			if p, ok = quickPartOf(u, reactKeyB); !ok {
				return false
			}
			win = windowOf(p.btn)
			row = u.chatView.bound[reactKeyB].row
			composer = u.chatView.input.view
			rp = reactionPickerOf(u.c.Host())
			composer.GrabFocus()
			return win != nil && p.btn.Mapped()
		}},
		settle("composer focused", func() bool { return isFocus(win, composer) }, func() string { return focusName(win) }),
		uiStep{"pointer click opens the picker", func(*ui) bool { pointerClick(p.btn); return true }},
		settle("picker mapped", pickerMapped, func() string { return "not mapped" }),
		// The open picker moves to another message's 🙂: its close gives
		// the focus back from that anchor.
		uiStep{"click another message's button", func(u *ui) bool {
			for key := range u.chatView.bound {
				if q, ok := quickPartOf(u, key); ok && key != reactKeyB && q.btn.Mapped() {
					pointerClick(q.btn)
					if !rp.focus.armed || rp.focus.anchor == nil || !sameObject(rp.focus.anchor, q.btn) {
						failf("the focus capture still anchored to the first button")
					}
					return true
				}
			}
			failf("no other message with a quick react button")
			return true
		}},
		settle("picker moved", pickerMapped, func() string { return "not mapped" }),
		uiStep{"close", func(u *ui) bool { closeReactionPicker(u.c.Host()); return true }},
		settle("focus back on the composer", backOnComposer, focusDetail),
		// GTK's own popdown (autohide: a click outside, Escape).
		uiStep{"pointer click again", func(*ui) bool { pointerClick(p.btn); return true }},
		settle("picker mapped again", pickerMapped, func() string { return "not mapped" }),
		uiStep{"popdown", func(*ui) bool { rp.pop.Popdown(); return true }},
		settle("focus back on the composer after popdown", backOnComposer, focusDetail),
		// Keyboard: Tab reaches the button (the side slot hands it the
		// focus), the row shows it, activation keeps the focus on it.
		uiStep{"tab to the button", func(*ui) bool {
			side := gtk.BaseWidget(p.btn).Parent()
			if !gtk.BaseWidget(side).ChildFocus(gtk.DirTabForward) || !isFocus(win, p.btn) {
				failf("Tab does not reach the hover button: %s", focusName(win))
			}
			if win.IsActive() && row.StateFlags()&gtk.StateFlagFocusWithin == 0 {
				failf("row without focus-within while its button is focused")
			}
			p.btn.Emit("activate")
			return true
		}},
		settle("keyboard picker mapped", pickerMapped, func() string { return "not mapped" }),
		uiStep{"focus inside the open picker stays", func(*ui) bool {
			rp.quick[0].GrabFocus()
			r := rp.focus // a copy: the picker keeps its own
			r.restore()
			if !isFocus(win, rp.quick[0]) {
				failf("restore took the focus out of an open popover: %s", focusName(win))
			}
			return true
		}},
		uiStep{"close from the keyboard", func(u *ui) bool { closeReactionPicker(u.c.Host()); return true }},
		settle("focus stays on the button", func() bool { return isFocus(win, p.btn) }, focusDetail),
		uiStep{"no focus on click", func(u *ui) bool {
			if p.btn.FocusOnClick() {
				failf("the hover button takes the focus on click")
			}
			if c := u.chatView.bound[reactKeyB].menu.chevron; c.FocusOnClick() {
				failf("the hover menu chevron takes the focus on click")
			}
			return true
		}},
	)...)
}

func TestFocusReturn(t *testing.T) {
	testUI(t)
	box := gtk.NewBox(gtk.OrientationVertical, 0)
	entry := gtk.NewText()
	anchor := gtk.NewButton()
	inner := gtk.NewLabel("x") // inside the anchor, not focusable
	anchor.SetChild(inner)
	other := gtk.NewButton()
	hidden := gtk.NewButton()
	hidden.SetVisible(false)
	for _, w := range []gtk.Widgetter{entry, anchor, other, hidden} {
		box.Append(w)
	}
	win := showInWindow(t, box)

	var r focusReturn
	r.capture(nil)
	if r.armed {
		t.Fatal("armed without an anchor")
	}
	r.capture(gtk.NewButton()) // not in a window
	if r.armed {
		t.Fatal("armed outside a window")
	}
	r.restore() // unarmed: nothing

	cases := []struct {
		name     string
		prev     gtk.Widgetter // focus at capture (nil: none)
		after    gtk.Widgetter // focus GTK left after the close (nil: none)
		unmap    bool          // prev hidden before the restore
		want     gtk.Widgetter // focus after restore (nil: none)
		wantNone bool
	}{
		{name: "anchor focused: back to prev", prev: entry, after: anchor, want: entry},
		{name: "no focus: back to prev", prev: entry, after: nil, want: entry},
		{name: "moved elsewhere: stays", prev: entry, after: other, want: other},
		{name: "nothing focused before: none", prev: nil, after: anchor, wantNone: true},
		{name: "keyboard: prev is the anchor", prev: anchor, after: anchor, want: anchor},
		{name: "prev gone: GTK's choice stays", prev: other, after: anchor, unmap: true, want: anchor},
	}
	for _, c := range cases {
		other.SetVisible(true)
		win.SetFocus(c.prev)
		r.capture(anchor)
		if !r.armed {
			t.Fatalf("%s: not armed", c.name)
		}
		win.SetFocus(c.after)
		if c.unmap {
			other.SetVisible(false)
		}
		r.restore()
		switch {
		case c.wantNone:
			if win.Focus() != nil {
				t.Fatalf("%s: focus %s", c.name, focusName(win))
			}
		case !isFocus(win, c.want):
			t.Fatalf("%s: focus %s", c.name, focusName(win))
		}
		if r.armed {
			t.Fatalf("%s: still armed", c.name)
		}
	}
	other.SetVisible(true)

	// A focus GTK left on a widget no longer shown also goes back.
	win.SetFocus(entry)
	r.capture(anchor)
	win.SetFocus(other)
	other.SetVisible(false)
	r.restore()
	if !isFocus(win, entry) {
		t.Fatalf("unmapped focus: %s", focusName(win))
	}
	other.SetVisible(true)

	// The restore after a popdown runs on idle.
	win.SetFocus(entry)
	r.capture(anchor)
	win.SetFocus(anchor)
	r.restoreSoon()
	pumpUntil(t, "idle restore", func() bool { return isFocus(win, entry) })

	// The picker moved to another message: the focus GTK leaves on the
	// new anchor goes back too (prev is kept).
	win.SetFocus(entry)
	r.capture(anchor)
	r.retarget(other)
	win.SetFocus(other)
	r.restore()
	if !isFocus(win, entry) {
		t.Fatalf("retargeted restore: focus %s", focusName(win))
	}
	r.retarget(anchor) // unarmed: nothing
	if r.armed || r.anchor != nil {
		t.Fatal("retarget armed a spent capture")
	}
	r.capture(anchor)
	r.retarget(nil) // no anchor: the capture stays as it was
	if !r.armed || r.anchor == nil || !sameObject(r.anchor, anchor) {
		t.Fatal("retarget to nil changed the capture")
	}

	// A restore queued by a close does not consume the capture of an open
	// in the same main-loop iteration.
	win.SetFocus(entry)
	r.capture(anchor)
	win.SetFocus(anchor)
	r.restoreSoon()
	win.SetFocus(other)
	r.capture(anchor) // the newer open (prev: other)
	win.SetFocus(anchor)
	pumpFor(100 * time.Millisecond)
	if !r.armed || !isFocus(win, anchor) {
		t.Fatalf("a stale idle restore ran: armed %v, focus %s", r.armed, focusName(win))
	}
	r.restore()
	if !isFocus(win, other) {
		t.Fatalf("newer capture: focus %s", focusName(win))
	}

	// A recycled prev (a hover button unbound for another message) is
	// forgotten, also by a restore already queued.
	win.SetFocus(anchor)
	r.capture(anchor)
	r.forget(other) // not prev: kept
	if !r.armed {
		t.Fatal("forget dropped a capture of another widget")
	}
	r.restoreSoon()
	r.forget(anchor)
	win.SetFocus(entry)
	pumpFor(100 * time.Millisecond)
	if r.armed || !isFocus(win, entry) {
		t.Fatalf("forgotten capture restored: armed %v, focus %s", r.armed, focusName(win))
	}
	r.forget(anchor) // unarmed: nothing
	win.SetFocus(nil)
	r.capture(anchor) // nothing focused: prev nil
	r.forget(anchor)
	if !r.armed {
		t.Fatal("forget dropped a capture without prev")
	}
	r.restore()

	// A prev in another window is not taken back.
	win2 := showInWindow(t, gtk.NewButton())
	if focusable(gtk.BaseWidget(entry), win2) || focusable(gtk.BaseWidget(gtk.NewButton()), win) {
		t.Fatal("focusable across windows / outside a window")
	}
	if inOpenPopover(gtk.BaseWidget(entry)) {
		t.Fatal("entry in a popover")
	}
}
