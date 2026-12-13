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
// picker, then no menu would open). Two popovers open at once or a grab
// the compositor refuses lead there.
//
// A parent unmapped while its popover is open leaves the popover visible
// with its surface hidden. When the parent is mapped again,
// gtk_widget_real_map maps the visible popover: gtk_popover_map presents
// it, ignores a refused present and still maps the widget and adds a GTK
// grab, leaving a mapped popover with no surface that holds the input
// grab (and a relayout while the parent is still unmapped can present the
// ghost above).
//
// So every popover the app creates is guarded (guardPopover,
// guardMenuButton): one whose parent is unmapped is closed, opening one
// (showPopover, a guarded menu button) pops the open one down first, and
// a refused one is hidden at once. A refusal means some other popover
// holds the grab, possibly one GTK made itself (a label's or entry's
// context menu, a drop-down) that the guards never see: the refusal
// sweeps all windows, destroys ghost surfaces (unrealizing their
// popovers), hides visible-but-unmapped popovers and pops down other open
// ones, then retries the refused popover once on idle. The sweep runs on
// any failed present (a grab the compositor refused, a parent surface not
// ready), not only on "non-top most parent" refusals. Owners whose
// popover content goes stale (a message menu whose row is rebound) drop
// a pending retry with cancelPopoverRetry.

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
// parent is unmapped and tracks it as the open popover; the menu items of
// a popover menu get their labels as names (a11y_menu.go). It returns p.
func guardPopover(p *gtk.Popover) *gtk.Popover {
	if p != nil {
		p.Connect("show", popoverNameItems)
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

// popRetry is the popover being shown again after a refusal (main
// thread only): it is not retried twice.
var popRetry uintptr

// popPending holds the popovers with a retry scheduled (main thread
// only); cancelPopoverRetry drops one.
var popPending = map[uintptr]struct{}{}

// cancelPopoverRetry drops a pending retry of p (its content no longer
// fits: the row was rebound or closed).
func cancelPopoverRetry(p *gtk.Popover) {
	if p != nil {
		delete(popPending, coreglib.InternObject(p).Native())
	}
}

func popoverShown(w gtk.Widgetter) {
	p := asPopover(w)
	if p == nil {
		return
	}
	if p.Mapped() {
		popCur = p
		return
	}
	// Refused: do not stay visible but unmapped.
	p.SetVisible(false)
	native := coreglib.InternObject(p).Native()
	retry := native != popRetry && clearStrayPopovers(p) > 0
	if retry {
		popPending[native] = struct{}{}
	}
	coreglib.IdleAdd(func() {
		_, pending := popPending[native]
		if retry && pending {
			delete(popPending, native)
			retryPopover(p)
			return
		}
		resetMenuButton(p)
	})
}

// retryPopover shows the refused p again (through its menu button, if
// any) unless it was reopened or its parent is gone meanwhile.
func retryPopover(p *gtk.Popover) {
	parent := p.Parent()
	if p.IsVisible() || parent == nil || !gtk.BaseWidget(parent).Mapped() {
		resetMenuButton(p)
		return
	}
	popRetry = coreglib.InternObject(p).Native()
	defer func() { popRetry = 0 }()
	if mb, ok := parent.(*gtk.MenuButton); ok {
		mb.Popup()
		return
	}
	popupPopover(p)
}

// resetMenuButton clears the expanded state a menu button announced for
// its popover when that popover was refused (GtkMenuButton sets it after
// the popup call returns, so after the refusal closed it).
func resetMenuButton(p *gtk.Popover) {
	if mb, ok := p.Parent().(*gtk.MenuButton); ok && !mb.Active() && !p.IsVisible() {
		mb.ResetState(gtk.AccessibleStateExpanded)
	}
}

// clearStrayPopovers clears, in every window, the popovers that can hold
// the grab p was refused under: ghosts and visible-but-unmapped popovers
// are cleared (clearGhost), other open autohide popovers popped down.
// Popovers holding p are kept. It returns how many it changed.
func clearStrayPopovers(p *gtk.Popover) int {
	n := 0
	var walk func(w gtk.Widgetter)
	walk = func(w gtk.Widgetter) {
		for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			if o := popoverOf(c); o != nil && !samePopover(o, p) && !p.IsAncestor(o) {
				switch {
				case popoverGhost(o) || (o.IsVisible() && !o.Mapped()):
					clearGhost(o)
					n++
				case o.Mapped() && o.Autohide():
					o.Popdown()
					n++
				}
			}
			walk(c)
		}
	}
	for _, top := range gtk.WindowListToplevels() {
		walk(top)
	}
	return n
}

// popoverOf is w as a *gtk.Popover when it is one (any subclass,
// GTK-internal ones included), else nil.
func popoverOf(w gtk.Widgetter) *gtk.Popover {
	if p := asPopover(w); p != nil {
		return p
	}
	obj := coreglib.InternObject(w)
	if !obj.Type().IsA(gtk.GTypePopover) {
		return nil
	}
	p, _ := obj.CastType(gtk.GTypePopover).(*gtk.Popover)
	return p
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
