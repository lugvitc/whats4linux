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
// that reports child's natural size.
func shrinkable(child gtk.Widgetter, h, v gtk.PolicyType) *gtk.ScrolledWindow {
	sw := gtk.NewScrolledWindow()
	sw.AddCSSClass("shrinkable")
	sw.SetPolicy(h, v)
	sw.SetPropagateNaturalWidth(true)
	sw.SetPropagateNaturalHeight(true)
	sw.SetChild(child)
	return sw
}

// fitToMonitors clamps a default window size to the smallest connected
// monitor (logical pixels), so the first size we ask for never exceeds a
// screen (1280×800 by default, on a 1366×768 laptop). No monitors known:
// w×h unchanged.
func fitToMonitors(w, h int, mons []monitorInfo) (int, int) {
	for _, m := range mons {
		if m.width > 0 {
			w = min(w, m.width)
		}
		if m.height > 0 {
			h = min(h, m.height)
		}
	}
	return w, h
}
