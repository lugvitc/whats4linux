// Helpers of the GTK display tests that check where widgets were laid out
// (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"fmt"
	"math"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// stepFrames waits until the window painted n more frames: styles and
// allocations of what the steps before it changed have settled. It keeps
// state: build a new one for every use, never wrap it in patient.
func stepFrames(n int) uiStep {
	var fc *gdk.FrameClock
	var h coreglib.SignalHandle
	frames := 0
	return uiStep{fmt.Sprintf("%d frames", n), func(u *ui) bool {
		if fc == nil {
			fc = gdk.BaseFrameClock(u.window.FrameClock())
			h = fc.ConnectAfterPaint(func() { frames++ })
		}
		if frames < n {
			fc.RequestPhase(gdk.FrameClockPhaseLayout)
			return false
		}
		fc.HandlerDisconnect(h)
		return true
	}}
}

// box is a widget's border box in the coordinates of another widget.
type box struct{ x, y, w, h float64 }

func (b box) right() float64  { return b.x + b.w }
func (b box) bottom() float64 { return b.y + b.h }

// boxIn is w's box in the coordinates of ref (ok false: not laid out
// under ref).
func boxIn(w, ref gtk.Widgetter) (box, bool) {
	r, ok := gtk.BaseWidget(w).ComputeBounds(ref)
	if !ok || r == nil {
		return box{}, false
	}
	return box{float64(r.X()), float64(r.Y()), float64(r.Width()), float64(r.Height())}, true
}

// span is a range on one axis; an infinite one is a direction the user
// can scroll in.
type span struct{ lo, hi float64 }

var anySpan = span{math.Inf(-1), math.Inf(1)}

func (s span) holds(lo, hi float64) bool { return lo >= s.lo-0.5 && hi <= s.hi+0.5 }

func (s span) cut(lo, hi float64) span { return span{math.Max(s.lo, lo), math.Min(s.hi, hi)} }

// unreachable lists the mapped widgets under root that reach outside
// what the user can see or scroll to: the window, and every scrolled
// window on the way down in the directions it does not scroll in. One
// line per outermost offender (its descendants are skipped).
func unreachable(u *ui, root gtk.Widgetter) []string {
	var out []string
	win := gtk.BaseWidget(u.window)
	var walk func(w *gtk.Widget, hs, vs span)
	walk = func(w *gtk.Widget, hs, vs span) {
		if !w.Mapped() || !w.ChildVisible() {
			return
		}
		if _, ok := w.Cast().(*gtk.Scrollbar); ok {
			return // its slider may reach a pixel past the edge it lies on
		}
		b, ok := boxIn(w, win)
		if !ok {
			return
		}
		if b.w > 0 && b.h > 0 && (!hs.holds(b.x, b.right()) || !vs.holds(b.y, b.bottom())) {
			out = append(out, fmt.Sprintf("%s at x %.0f..%.0f y %.0f..%.0f (visible x %.0f..%.0f y %.0f..%.0f)",
				widgetName(w), b.x, b.right(), b.y, b.bottom(), hs.lo, hs.hi, vs.lo, vs.hi))
			return
		}
		if sw, ok := w.Cast().(*gtk.ScrolledWindow); ok {
			hp, vp := sw.Policy()
			hs, vs = hs.cut(b.x, b.right()), vs.cut(b.y, b.bottom())
			if hp == gtk.PolicyAutomatic || hp == gtk.PolicyAlways {
				hs = anySpan
			}
			if vp == gtk.PolicyAutomatic || vp == gtk.PolicyAlways {
				vs = anySpan
			}
		}
		for c := w.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			walk(gtk.BaseWidget(c), hs, vs)
		}
	}
	walk(gtk.BaseWidget(root), span{0, float64(u.window.Width())}, span{0, float64(u.window.Height())})
	return out
}

// scrollsSideways reports whether sw has more content than it is wide.
func scrollsSideways(sw *gtk.ScrolledWindow) bool {
	a := sw.HAdjustment()
	return a.Upper()-a.PageSize() > 0.5
}
