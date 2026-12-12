package gtkui

import (
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// Popovers: one app popover at a time, and never a ghost grab.
//
// On Wayland GDK maps a grabbing (autohide) popup only when its parent is
// the top-most grabbing popup; otherwise it logs "Tried to map a grabbing
// popup with a non-top most parent" and refuses. GtkPopover then stays
// visible but unmapped (gtk_popover_show returns before mapping), and
// popdown hides only a mapped popover. A visible, unmapped popover is
// presented again by the next relayout of its parent (GtkLayoutManager
// presents native children), SetPointingTo or SetPosition: GDK maps its
// surface with a grab while the widget stays unmapped and draws nothing.
// That invisible popup is then the top-most grab for good, so every other
// popover fails the same way until restart (real-account bug: emoji
// picker, then no menu would open). Two popovers open at once, a grab
// the compositor refuses, or a parent unmapped while its popover is open
// all lead there.
//
// So every popover the app creates is guarded (guardPopover,
// guardMenuButton): a refused popover is hidden at once, one whose parent
// is unmapped is closed, and opening one (showPopover, a guarded menu
// button) pops the open one down first. A ghost found anyway is cleared
// by unrealizing its popover (the surface is destroyed with its grab).

// popCur is the open guarded popover (main thread only).
var popCur *gtk.Popover

// popupPopover pops a popover up (tests replace it: a programmatic popup
// without an input event can block on some compositors). Callers go
// through showPopover.
var popupPopover = (*gtk.Popover).Popup

// showPopover shows p after popping down the other open popover (unless
// p is inside it) and clearing a stale state of p.
func showPopover(p *gtk.Popover) {
	closeOtherPopover(p)
	clearGhost(p)
	popupPopover(p)
}

// closeOtherPopover pops down the open guarded popover unless it is p or
// holds p.
func closeOtherPopover(p *gtk.Popover) {
	cur := popCur
	if cur == nil || samePopover(cur, p) || (p != nil && p.IsAncestor(cur)) {
		return
	}
	popCur = nil
	if cur.IsVisible() {
		cur.Popdown()
	}
	clearGhost(cur)
}

// guardPopover hides p when GDK refuses to map it, closes it when its
// parent is unmapped and tracks it as the open popover. It returns p.
func guardPopover(p *gtk.Popover) *gtk.Popover {
	if p != nil {
		p.ConnectAfter("show", popoverShown)
		p.ConnectAfter("unmap", popoverUnmapped)
		p.ConnectAfter("hide", popoverHidden)
	}
	return p
}

// guardMenuButton guards mb's popover and pops down the open popover
// before mb opens its own.
func guardMenuButton(mb *gtk.MenuButton) {
	mb.SetCreatePopupFunc(func(mb *gtk.MenuButton) { closeOtherPopover(mb.Popover()) })
	guardPopover(mb.Popover())
}

// The handlers take the instance (no closure over the popover: a closure
// holding its own widget keeps it alive in gotk4).

func popoverShown(w gtk.Widgetter) {
	p := asPopover(w)
	if p == nil {
		return
	}
	if !p.Mapped() { // refused: do not stay visible but unmapped
		p.SetVisible(false)
		return
	}
	popCur = p
}

func popoverUnmapped(w gtk.Widgetter) {
	if p := asPopover(w); p != nil && p.IsVisible() { // parent unmapped
		p.SetVisible(false)
	}
}

func popoverHidden(w gtk.Widgetter) {
	if p := asPopover(w); samePopover(popCur, p) {
		popCur = nil
	}
}

// asPopover is w as a *gtk.Popover (popover menus included), else nil.
func asPopover(w gtk.Widgetter) *gtk.Popover {
	switch v := w.(type) {
	case *gtk.Popover:
		return v
	case *gtk.PopoverMenu:
		return &v.Popover
	}
	return nil
}

// samePopover reports whether a and b are the same (non-nil) popover.
func samePopover(a, b *gtk.Popover) bool {
	return a != nil && b != nil && coreglib.InternObject(a).Native() == coreglib.InternObject(b).Native()
}

// clearGhost hides p if it is visible but unmapped and destroys its
// surface if GDK maps it without p (a ghost grab).
func clearGhost(p *gtk.Popover) {
	if p == nil {
		return
	}
	if p.IsVisible() && !p.Mapped() {
		p.SetVisible(false)
	}
	if popoverGhost(p) {
		gtk.BaseWidget(p).Unrealize()
	}
}

// popoverGhost reports whether p's surface is mapped while p is not: GDK
// holds a (grabbing) popup GTK will never hide.
func popoverGhost(p *gtk.Popover) bool {
	if p == nil || p.Mapped() || !p.Realized() {
		return false
	}
	s := p.Surface()
	return s != nil && gdk.BaseSurface(s).Mapped()
}
