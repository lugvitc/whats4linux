package gtkui

import (
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// Viewport visibility for the animation budget (R-M4-1, M4 Task 8): the
// timeline's GtkListView maps rows beyond the visible area, so "mapped"
// alone would let GIFs nobody sees take budget slots and decode. A GIF
// plays only while its bubble intersects its scrolled window's visible
// area; the check runs again after the view scrolled (once per frame,
// after layout, so nothing runs while the view is still).

// rectsIntersect reports whether two rectangles (x, y, w, h) overlap with
// a positive area. Pure.
func rectsIntersect(ax, ay, aw, ah, bx, by, bw, bh float64) bool {
	if aw <= 0 || ah <= 0 || bw <= 0 || bh <= 0 {
		return false
	}
	return ax < bx+bw && bx < ax+aw && ay < by+bh && by < ay+ah
}

// scrollerOf is w's nearest GtkScrolledWindow ancestor (nil: none).
func scrollerOf(w gtk.Widgetter) *gtk.ScrolledWindow {
	anc := gtk.BaseWidget(w).Ancestor(gtk.GTypeScrolledWindow)
	if anc == nil {
		return nil
	}
	if sw, ok := anc.(*gtk.ScrolledWindow); ok {
		return sw
	}
	if sw, ok := coreglib.InternObject(anc).Cast().(*gtk.ScrolledWindow); ok {
		return sw
	}
	return nil
}

// inViewport reports whether w is mapped and shows inside its scrolled
// window's visible area (true for a mapped widget outside any scrolled
// window). Main thread.
func inViewport(w gtk.Widgetter) bool {
	base := gtk.BaseWidget(w)
	if !base.Mapped() {
		return false
	}
	sw := scrollerOf(w)
	if sw == nil {
		return true
	}
	r, ok := base.ComputeBounds(sw)
	if !ok || r == nil {
		return false
	}
	return rectsIntersect(float64(r.X()), float64(r.Y()), float64(r.Width()), float64(r.Height()),
		0, 0, float64(sw.Width()), float64(sw.Height()))
}

// viewportWatch calls f (on the main thread, at most once per frame)
// after the watched widget's scrolled window scrolled or resized, and once
// after watch, each time after the frame's layout (when the rows have
// their new allocation). Main thread only.
type viewportWatch struct {
	w       gtk.Widgetter
	adj     *gtk.Adjustment
	handles []coreglib.SignalHandle
	clock   *gdk.FrameClock // after-paint pending on it (nil: none)
	paint   coreglib.SignalHandle
	idle    glib.SourceHandle // fallback without a frame clock
	f       func()
}

// watch starts watching w's scroller (no-op outside a scrolled window).
func (vw *viewportWatch) watch(w gtk.Widgetter, f func()) {
	vw.stop()
	sw := scrollerOf(w)
	if sw == nil {
		return
	}
	vw.w, vw.adj, vw.f = w, sw.VAdjustment(), f
	vw.handles = append(vw.handles,
		vw.adj.ConnectValueChanged(vw.schedule),
		vw.adj.ConnectChanged(vw.schedule)) // page size (resize) or content height
	vw.schedule()
}

// schedule runs f once after the next frame's paint (one frame is asked
// for, so a still view gets its check too).
func (vw *viewportWatch) schedule() {
	if vw.f == nil || vw.clock != nil || vw.idle != 0 {
		return
	}
	fc := gtk.BaseWidget(vw.w).FrameClock()
	if fc == nil {
		vw.idle = glib.IdleAdd(func() { vw.idle = 0; vw.fire() })
		return
	}
	vw.clock = gdk.BaseFrameClock(fc)
	vw.paint = vw.clock.ConnectAfterPaint(func() {
		vw.clearClock()
		vw.fire()
	})
	vw.clock.RequestPhase(gdk.FrameClockPhaseAfterPaint)
}

func (vw *viewportWatch) fire() {
	if vw.f != nil {
		vw.f()
	}
}

func (vw *viewportWatch) clearClock() {
	if vw.clock != nil {
		vw.clock.HandlerDisconnect(vw.paint)
		vw.clock = nil
	}
}

// watching reports whether a scroller is watched.
func (vw *viewportWatch) watching() bool { return vw.adj != nil }

// stop disconnects and drops a pending check.
func (vw *viewportWatch) stop() {
	vw.clearClock()
	if vw.idle != 0 {
		glib.SourceRemove(vw.idle)
		vw.idle = 0
	}
	for _, h := range vw.handles {
		vw.adj.HandlerDisconnect(h)
	}
	vw.handles, vw.adj, vw.f, vw.w = nil, nil, nil, nil
}
