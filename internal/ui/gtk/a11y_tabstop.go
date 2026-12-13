package gtkui

import (
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// One Tab stop per long list. The chat list is a GtkListView with
// GTK_LIST_TAB_ITEM: Tab leaves it, the arrows move between its rows and
// Tab back into it returns to the row that had the focus. A GtkListBox
// has no such mode (Tab walks every row: 20+ Tabs to get past the
// communities), nor has a box of row buttons (a community's groups).
// singleTabStop gives a container that behaviour; its rows must have no
// focusable children of their own (Tab never stops inside a row).
//
// Tab is taken in the capture phase on the window: when the focus is in a
// registered container, the container is made unfocusable for a moment
// and the window moves the focus on (as Tab would, wrapping at the end),
// so the move skips the container's other rows. A Tab that brings the
// focus back into the container hands it to the row that last had it,
// right after GTK put it on the first (or last) row. Arrows are GTK's
// (GtkListBox moves its cursor, the window moves the focus between
// buttons). Main thread only.

// tabStop is one registered container.
type tabStop struct {
	w *gtk.Widget
	// last is the native pointer of the widget in w that last had the
	// focus (0 = none): a pointer, not a wrapper, so that a removed row is
	// not kept alive. It is looked up among w's descendants before use.
	last   uintptr
	inside bool      // the focus is in w
	t      *tabStops // where it is registered (nil = nowhere)
}

// tabStops is a window's mapped tab stops.
type tabStops struct {
	keys    *gtk.EventControllerKey // on the window: tells a stale entry
	stops   []*tabStop
	tabbing bool // a Tab key is being handled
	clear   bool // the reset of tabbing is queued
}

// windowTabStops holds a tabStops per window with a mapped tab stop
// (dropped when the window is destroyed).
var windowTabStops = map[uintptr]*tabStops{}

// singleTabStop makes container one Tab stop (see above). It registers
// with its window while mapped (an unmapped container cannot hold the
// focus); the row to return to survives an unmap (a tab switch).
func singleTabStop(container gtk.Widgetter) {
	s := &tabStop{w: gtk.BaseWidget(container)}
	s.w.ConnectMap(func() {
		if t := tabStopsFor(windowOf(s.w)); t != nil {
			t.add(s)
		}
	})
	s.w.ConnectUnmap(func() {
		if s.t != nil {
			s.t.remove(s)
		}
	})
	if s.w.Mapped() {
		if t := tabStopsFor(windowOf(s.w)); t != nil {
			t.add(s)
		}
	}
}

// nativeOf is w's GObject pointer (0 for nil).
func nativeOf(w gtk.Widgetter) uintptr {
	if w == nil {
		return 0
	}
	if win, ok := w.(*gtk.Window); ok && win == nil {
		return 0
	}
	return coreglib.InternObject(w).Native()
}

// tabStopsFor is win's tab stops, created with the window's Tab and
// focus watchers on first use (nil without a window).
func tabStopsFor(win *gtk.Window) *tabStops {
	if win == nil {
		return nil
	}
	key := nativeOf(win)
	if t := windowTabStops[key]; t != nil {
		if sameObject(t.keys.Widget(), win) {
			return t
		}
		// A destroyed window's entry (its destroy handler did not run)
		// at a reused address: start again.
		t.drop()
	}
	keys := gtk.NewEventControllerKey()
	t := &tabStops{keys: keys}
	windowTabStops[key] = t
	keys.SetPropagationPhase(gtk.PhaseCapture)
	keys.ConnectKeyPressed(func(keyval, _ uint, state gdk.ModifierType) bool {
		return t.key(windowOf(keys.Widget()), keyval, state)
	})
	win.AddController(keys)
	win.NotifyProperty("focus-widget", t.focusChanged)
	win.ConnectDestroy(func() { t.windowGone(key) })
	return t
}

// windowGone forgets t, the tab stops of the window at key (destroyed).
func (t *tabStops) windowGone(key uintptr) {
	if windowTabStops[key] == t {
		delete(windowTabStops, key)
	}
	t.drop()
}

// drop unregisters every tab stop of t.
func (t *tabStops) drop() {
	for _, s := range t.stops {
		s.inside, s.t = false, nil
	}
	t.stops = nil
}

func (t *tabStops) add(s *tabStop) {
	if s.t == t {
		return
	}
	if s.t != nil {
		s.t.remove(s) // moved to another window
	}
	s.t = t
	t.stops = append(t.stops, s)
}

func (t *tabStops) remove(s *tabStop) {
	for i, o := range t.stops {
		if o == s {
			t.stops = append(t.stops[:i:i], t.stops[i+1:]...)
			s.inside, s.t = false, nil
			return
		}
	}
}

// tabDirection is the focus direction of a Tab key press (ok false for
// other keys and for Tab with Ctrl, Alt or Super, which GTK and the
// widgets use for other moves).
func tabDirection(keyval uint, state gdk.ModifierType) (dir gtk.DirectionType, ok bool) {
	if state&(gdk.ControlMask|gdk.AltMask|gdk.SuperMask|gdk.MetaMask|gdk.HyperMask) != 0 {
		return 0, false
	}
	switch keyval {
	case gdk.KEY_ISO_Left_Tab:
		return gtk.DirTabBackward, true
	case gdk.KEY_Tab, gdk.KEY_KP_Tab:
		if state&gdk.ShiftMask != 0 {
			return gtk.DirTabBackward, true
		}
		return gtk.DirTabForward, true
	}
	return 0, false
}

// key handles a key press on win (capture phase): a Tab inside a tab
// stop leaves it; any Tab is remembered until it was handled, so that a
// Tab into a tab stop can be told from a click or a grab.
func (t *tabStops) key(win *gtk.Window, keyval uint, state gdk.ModifierType) bool {
	dir, ok := tabDirection(keyval, state)
	if !ok || win == nil {
		return false
	}
	t.tabbing = true
	if !t.clear {
		t.clear = true
		glib.IdleAddPriority(glib.PriorityHigh, func() { t.tabbing, t.clear = false, false })
	}
	f := win.Focus()
	if f == nil {
		return false
	}
	for _, s := range t.stops {
		if s.contains(f) {
			s.leave(win, dir)
			return true
		}
	}
	return false
}

// contains reports whether f is s's container or in it.
func (s *tabStop) contains(f gtk.Widgetter) bool {
	return sameObject(f, s.w) || gtk.BaseWidget(f).IsAncestor(s.w)
}

// leave moves the focus from s to the next widget outside it in dir.
// While the container cannot take the focus GTK's own move skips it; at
// the end of the window the move wraps (no focus when nothing else can
// take it, as GTK does).
func (s *tabStop) leave(win *gtk.Window, dir gtk.DirectionType) {
	s.w.SetCanFocus(false)
	win.ChildFocus(dir)
	s.w.SetCanFocus(true)
}

// focusChanged follows the window's focus: it records the row of each
// tab stop holding it and sends a Tab entering a tab stop to that
// stop's last row.
func (t *tabStops) focusChanged() {
	if len(t.stops) == 0 {
		return
	}
	win := windowOf(t.stops[0].w)
	if win == nil {
		return
	}
	f := win.Focus()
	for _, s := range t.stops {
		in := f != nil && s.contains(f)
		entered := in && !s.inside
		s.inside = in
		switch {
		case !in:
		case entered && t.tabbing && s.last != 0 && s.last != nativeOf(f):
			s.returnFocus(s.last)
		default:
			s.last = nativeOf(f)
		}
	}
}

// returnFocus gives the focus to the widget last (a native pointer) in
// s once the Tab is handled (not from within the focus change), if it
// is still there and shown and the focus is still in s.
func (s *tabStop) returnFocus(last uintptr) {
	glib.IdleAddPriority(glib.PriorityHigh, func() {
		win := windowOf(s.w)
		if win == nil {
			return
		}
		f := win.Focus()
		if f == nil || !s.contains(f) {
			return
		}
		if w := findDescendant(s.w, last); w != nil && w.Mapped() && w.GrabFocus() {
			return
		}
		s.last = nativeOf(f) // gone: stay where GTK put it
	})
}

// findDescendant is the descendant of w whose native pointer is p (nil
// when none is).
func findDescendant(w *gtk.Widget, p uintptr) *gtk.Widget {
	for c := w.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		cw := gtk.BaseWidget(c)
		if nativeOf(c) == p {
			return cw
		}
		if d := findDescendant(cw, p); d != nil {
			return d
		}
	}
	return nil
}
