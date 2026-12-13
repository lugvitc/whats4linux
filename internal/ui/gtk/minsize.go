package gtkui

import "github.com/diamondburned/gotk4/pkg/gtk/v4"

// Fixed blocks (empty states, welcome panes, the login card, the tab
// strip) must not set the window's minimum size: tiling compositors give
// windows sizes like 975×498, and GTK lays a window out at no less than
// its minimum, so the rest (the composer) was clipped off the bottom. The
// wrappers below keep a block's natural size — the look at normal window
// sizes is unchanged — and let it scroll when the window is smaller.

// vScrollable wraps child so that it scrolls vertically instead of
// raising the minimum height (its minimum width still applies).
func vScrollable(child gtk.Widgetter) *gtk.ScrolledWindow {
	return shrinkable(child, gtk.PolicyNever, gtk.PolicyAutomatic)
}

// hScrollable wraps child so that it scrolls horizontally instead of
// raising the minimum width (its minimum height still applies).
func hScrollable(child gtk.Widgetter) *gtk.ScrolledWindow {
	return shrinkable(child, gtk.PolicyAutomatic, gtk.PolicyNever)
}

// shrinkable wraps child in a scrolled window with the given policies
// that reports child's natural size. It is no Tab stop of its own (see
// tabThrough).
func shrinkable(child gtk.Widgetter, h, v gtk.PolicyType) *gtk.ScrolledWindow {
	sw := gtk.NewScrolledWindow()
	sw.AddCSSClass("shrinkable")
	sw.SetPolicy(h, v)
	sw.SetPropagateNaturalWidth(true)
	sw.SetPropagateNaturalHeight(true)
	sw.SetChild(child)
	tabThrough(sw, child)
	return sw
}

// tabThrough keeps sw out of the focus chain while nothing in child can
// take the focus. A GtkScrolledWindow whose child takes no focus takes it
// itself: around a text (a welcome pane, an empty state) it was a Tab
// stop that screen readers read as an empty "scroll pane". Unsetting its
// "focusable" does not help (GTK then ends the Tab there: the focus stays
// where it was); "can-focus" false leaves the whole subtree out, so it is
// set only while none of child's focusable widgets is visible (a Retry
// button shows and hides).
func tabThrough(sw *gtk.ScrolledWindow, child gtk.Widgetter) {
	focusables := focusablesIn(gtk.BaseWidget(child))
	sync := func() {
		for _, f := range focusables {
			if visibleWithin(f, gtk.BaseWidget(child)) {
				sw.SetCanFocus(true)
				return
			}
		}
		sw.SetCanFocus(false)
	}
	for _, f := range focusables {
		f.NotifyProperty("visible", sync)
	}
	sync()
}

// focusablesIn is w and its descendants that can take the focus.
func focusablesIn(w *gtk.Widget) []*gtk.Widget {
	var out []*gtk.Widget
	if w.Focusable() {
		out = append(out, w)
	}
	for c := w.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		out = append(out, focusablesIn(gtk.BaseWidget(c))...)
	}
	return out
}

// visibleWithin reports whether w and its ancestors up to top are
// visible.
func visibleWithin(w, top *gtk.Widget) bool {
	for {
		if !w.Visible() {
			return false
		}
		p := w.Parent()
		if p == nil || sameObject(w, top) {
			return true
		}
		w = gtk.BaseWidget(p)
	}
}

// Room left around the default size for window decorations (server-side
// title bars are not part of our size) and the compositor's panels.
const (
	defaultSizeMarginW = 32
	defaultSizeMarginH = 64
)

// fitToMonitors clamps a default window size to the monitor the window is
// expected to open on, less defaultSizeMarginW×defaultSizeMarginH, so the
// first size we ask for fits that screen (1280×800 by default, on a
// 1366×768 laptop). The monitor is unknown before the window is mapped
// (GDK4 has neither a primary monitor nor, on Wayland, the pointer
// position), so it is the largest one: a small secondary screen does not
// shrink the window on a big primary. A monitor smaller than twice the
// margin keeps half of each side. No monitor geometry known: w×h unchanged.
func fitToMonitors(w, h int, mons []monitorInfo) (int, int) {
	target, ok := largestMonitor(mons)
	if !ok {
		return w, h
	}
	maxW := max(target.width-defaultSizeMarginW, target.width/2)
	maxH := max(target.height-defaultSizeMarginH, target.height/2)
	return min(w, maxW), min(h, maxH)
}

// largestMonitor is the monitor of mons with the largest logical area,
// ignoring ones with unknown geometry (ok = false when none is left).
func largestMonitor(mons []monitorInfo) (best monitorInfo, ok bool) {
	for _, m := range mons {
		if m.width <= 0 || m.height <= 0 {
			continue
		}
		if !ok || m.width*m.height > best.width*best.height {
			best, ok = m, true
		}
	}
	return best, ok
}
