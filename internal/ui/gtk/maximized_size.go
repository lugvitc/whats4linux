package gtkui

import (
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// GTK's Windows backend resizes a window to its default size in every layout
// pass that did not start with that window (4.20 to 4.24,
// gdk_win32_toplevel_compute_size). Menus and tooltips cause such passes:
// they share the window's frame clock. GTK keeps the default size equal to
// the window's size, but not while it is maximized: opening a menu then
// shrank the content to the size from before, inside a window that was still
// maximized. keepMaximizedSize makes the default size follow the window while
// it is maximized. Other platforms must not use it: there the default size
// is what a window is restored to.

type windowSize struct{ w, h int }

// maximizedSize decides on the default size of a window that is maximized
// and restored.
type maximizedSize struct {
	on     bool
	before windowSize // the default size when the window was maximized
}

// changed takes the window's new maximized state and its default size. After
// a restore it returns the default size from before the window was maximized,
// when that is to be set again.
func (m *maximizedSize) changed(on bool, def windowSize) (windowSize, bool) {
	was := m.on
	m.on = on
	switch {
	case on && !was:
		m.before = def
	case !on && was:
		return m.before, m.before != def
	}
	return windowSize{}, false
}

// laidOut takes the size the window was laid out with and its default size;
// it returns the default size to set, if any.
func (m *maximizedSize) laidOut(size, def windowSize) (windowSize, bool) {
	if !m.on || size.w <= 0 || size.h <= 0 {
		return windowSize{}, false
	}
	return size, size != def
}

// keepMaximizedSize applies maximizedSize to w, which is not realized yet.
func keepMaximizedSize(w *gtk.Window) {
	var m maximizedSize
	def := func() windowSize {
		dw, dh := w.DefaultSize()
		return windowSize{dw, dh}
	}
	w.NotifyProperty("maximized", func() {
		if s, ok := m.changed(w.IsMaximized(), def()); ok {
			w.SetDefaultSize(s.w, s.h)
		}
	})
	w.ConnectRealize(func() {
		// The window's own size is still the old one when "maximized"
		// changes; the surface reports the new one with its layout.
		gdk.BaseSurface(w.Surface()).ConnectLayout(func(width, height int) {
			if s, ok := m.laidOut(windowSize{width, height}, def()); ok {
				w.SetDefaultSize(s.w, s.h)
			}
		})
	})
}
