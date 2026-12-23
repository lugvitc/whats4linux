package gtkui

import (
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// focusReturn gives the focus back to where it was before a popover
// opened. GtkPopover's popdown focuses the popover's parent when the focus
// was inside the popover (probed on GTK 4.24, also with focus-on-click
// off on the parent): after a mouse click on a hover button (the quick
// react 🙂) the button kept the focus, so its row kept :focus-within and
// the button stayed shown after the pointer left. With the focus taken
// before the open (the composer for a click on a button that does not
// take the focus on click, the button itself for a keyboard activation)
// put back, a click leaves the hover state to the pointer and a keyboard
// user stays on the button. Main thread only.
type focusReturn struct {
	win    *gtk.Window
	prev   *gtk.Widget // nil: nothing had the focus
	anchor *gtk.Widget // the popover's parent
	armed  bool
	gen    uint64 // bumps on every capture and drop: a queued restore of an older one does nothing
}

// capture records the window's focus before a popover anchored to anchor
// opens.
func (r *focusReturn) capture(anchor gtk.Widgetter) {
	r.drop()
	if anchor == nil {
		return
	}
	win := windowOf(anchor)
	if win == nil {
		return
	}
	r.win, r.anchor, r.armed = win, gtk.BaseWidget(anchor), true
	if f := win.Focus(); f != nil {
		r.prev = gtk.BaseWidget(f)
	}
}

// drop forgets the capture (and the widgets it holds); a restore queued
// for it does nothing.
func (r *focusReturn) drop() { *r = focusReturn{gen: r.gen + 1} }

// retarget moves an armed capture to the popover's new anchor (an open
// popover moved to another widget): GTK's popdown focuses that one. The
// recorded focus stays.
func (r *focusReturn) retarget(anchor gtk.Widgetter) {
	if r.armed && anchor != nil {
		r.anchor = gtk.BaseWidget(anchor)
	}
}

// forget drops the capture when its recorded focus is w (a widget being
// recycled for other content: giving it the focus back would be wrong).
func (r *focusReturn) forget(w gtk.Widgetter) {
	if r.armed && r.prev != nil && w != nil && sameObject(r.prev, w) {
		r.drop()
	}
}

// restore puts the recorded focus back after the popover closed (once per
// capture). The focus GTK gave the anchor (or a widget inside it; or,
// for an anchor that takes no focus, its nearest ancestor that does: the
// list around a bubble; or none, or one no longer shown) goes back to the
// recorded widget; a focus moved elsewhere since, or into another open
// popover, stays.
func (r *focusReturn) restore() {
	if !r.armed {
		return
	}
	win, prev, anchor := r.win, r.prev, r.anchor
	r.drop()
	if f := win.Focus(); f != nil {
		fw := gtk.BaseWidget(f)
		if inOpenPopover(fw) {
			return
		}
		if fw.Mapped() && !sameObject(fw, anchor) && !fw.IsAncestor(anchor) && !anchor.IsAncestor(fw) {
			return
		}
	}
	switch {
	case prev == nil:
		win.SetFocus(nil)
	case focusable(prev, win):
		prev.GrabFocus()
	}
}

// restoreSoon restores after the popdown under way: GTK moves the focus
// to the parent after the "closed" and "hide" handlers ran. A capture
// made (or dropped) before the idle runs, such as an open in the same
// main-loop iteration, cancels it.
func (r *focusReturn) restoreSoon() {
	gen := r.gen
	coreglib.IdleAddPriority(coreglib.PriorityHigh, func() {
		if r.gen == gen {
			r.restore()
		}
	})
}

// focusable reports whether w can take the focus back in win.
func focusable(w *gtk.Widget, win *gtk.Window) bool {
	root := w.Root()
	if root == nil || coreglib.InternObject(root).Native() != coreglib.InternObject(win).Native() {
		return false
	}
	return w.Mapped() && w.Focusable() && w.CanFocus() && w.IsSensitive()
}

// inOpenPopover reports whether w is inside a shown popover.
func inOpenPopover(w *gtk.Widget) bool {
	for p := gtk.Widgetter(w); p != nil; p = gtk.BaseWidget(p).Parent() {
		if pop := asPopover(p); pop != nil && pop.IsVisible() {
			return true
		}
	}
	return false
}
