// Helpers of the scrolling tests: they feed any GtkScrolledWindow scroll
// events through GTK's own controllers (see chatview_scroll_gtk_test.go for
// the chat view's own feed), read back what a widget painted, and show
// what the theme would paint.

//go:build !race

package gtkui

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"testing"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/graphene"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// swDrive feeds one scrolled window scroll events by emitting the signals
// of its controllers in the order a real event runs them: the app's own
// controllers on the scrolled window, then GTK's capture controller (it
// handles the scrolls of a running two-finger swipe), then GTK's bubble
// controller (it starts the swipe and handles wheel ticks). See
// gtkscrolledwindow.c.
//
// The pointer is not fed: GTK asks the windowing system for the pointer's
// real position after every layout, which undoes an emitted motion. The
// tests set what GTK sets instead (the "hovering" class, the thumb's state).
type swDrive struct {
	sw              *gtk.ScrolledWindow
	app             []*coreglib.Object // the app's scroll controllers on sw
	capture, bubble *coreglib.Object   // GTK's scroll controllers
}

// driveScrolled finds sw's controllers. GTK's own scroll controllers are
// the kinetic ones; the app's are not.
func driveScrolled(sw *gtk.ScrolledWindow) (*swDrive, error) {
	d := &swDrive{sw: sw}
	m := sw.ObserveControllers()
	for i := uint(0); i < m.NItems(); i++ {
		c, ok := m.Item(i).Cast().(*gtk.EventControllerScroll)
		switch {
		case !ok:
		case c.Flags()&gtk.EventControllerScrollKinetic == 0:
			d.app = append(d.app, coreglib.BaseObject(c))
		case c.PropagationPhase() == gtk.PhaseCapture:
			d.capture = coreglib.BaseObject(c)
		default:
			d.bubble = coreglib.BaseObject(c)
		}
	}
	if d.capture == nil || d.bubble == nil {
		return nil, errors.New("the scrolled window's own scroll controllers were not found")
	}
	return d, nil
}

// detent is GTK's wheel step in px along one axis: emitted deltas are in
// wheel units.
func (d *swDrive) detent(horizontal bool) float64 {
	adj := d.sw.VAdjustment()
	if horizontal {
		adj = d.sw.HAdjustment()
	}
	return math.Pow(adj.PageSize(), 2.0/3.0)
}

// scroll is one scroll event of dx, dy wheel units (negative = left, up).
// An emitted signal does not tell whether the capture controller took the
// event (gotk4 hands back no result), so the bubble controller always runs
// too: during a swipe an event moves the view twice as far.
func (d *swDrive) scroll(dx, dy float64) {
	for _, c := range d.app {
		c.Emit("scroll", dx, dy)
	}
	d.capture.Emit("scroll", dx, dy)
	d.bubble.Emit("scroll", dx, dy)
}

// begin puts two fingers on the touchpad.
func (d *swDrive) begin() {
	for _, c := range d.app {
		c.Emit("scroll-begin")
	}
	d.capture.Emit("scroll-begin")
	d.bubble.Emit("scroll-begin")
}

// move moves the fingers by dx, dy pixels.
func (d *swDrive) move(dx, dy float64) {
	d.scroll(dx/d.detent(true), dy/d.detent(false))
}

// end lifts the fingers without a fling: GTK lets a pulled end spring
// back ("decelerate" needs the swipe still running, so it comes before
// the bubble controller's "scroll-end").
func (d *swDrive) end() {
	for _, c := range d.app {
		c.Emit("scroll-end")
	}
	d.capture.Emit("scroll-end")
	d.capture.Emit("decelerate", 0.0, 0.0)
	d.bubble.Emit("scroll-end")
}

// sliderOf is the thumb of a scrollbar (scrollbar > range > trough >
// slider), nil when GTK's structure is not the expected one.
func sliderOf(sb *gtk.Scrollbar) *gtk.Widget {
	w := gtk.BaseWidget(sb)
	for range 3 {
		c := w.FirstChild()
		if c == nil {
			return nil
		}
		w = gtk.BaseWidget(c)
	}
	if w.CSSName() != "slider" {
		return nil
	}
	return w
}

// paintedImage is w as it was last painted (after a redraw was queued:
// once the next frame is out).
func paintedImage(w gtk.Widgetter, path string) (*image.NRGBA, error) {
	bw := gtk.BaseWidget(w)
	if err := saveWidgetPNG(w, bw.Width(), bw.Height(), path); err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		return nil, err
	}
	if img.Bounds().Empty() {
		return nil, fmt.Errorf("empty image %s", path)
	}
	if out, ok := img.(*image.NRGBA); ok { // what GTK writes
		return out, nil
	}
	out := image.NewNRGBA(img.Bounds())
	draw.Draw(out, out.Rect, img, out.Rect.Min, draw.Src)
	return out, nil
}

// scrollProbeCSS repeats, in magenta, every rule GTK's default theme has
// for the ends of a scrolled window and for scroll bars (Default-dark.css
// of GTK 4.24, scrollbar and scrolledwindow sections). Installed just
// above the theme, it shows through wherever the app's stylesheet leaves
// one of those properties to the theme, whatever theme the machine runs.
// (GTK installs its theme at the "settings" priority, not at "theme".)
const scrollProbeCSS = `
scrolledwindow > overshoot.top, scrolledwindow > overshoot.bottom,
scrolledwindow > overshoot.left, scrolledwindow > overshoot.right {
  background-image: linear-gradient(#ff00ff, #ff00ff); background-size: 100% 100%;
  background-color: #ff00ff; border: 2px solid #ff00ff; box-shadow: inset 0 0 0 3px #ff00ff; }
scrolledwindow > junction { background: #ff00ff; }
scrollbar { background-color: #ff00ff; }
scrollbar.top { border-bottom: 1px solid #ff00ff; }
scrollbar.bottom { border-top: 1px solid #ff00ff; }
scrollbar.left { border-right: 1px solid #ff00ff; }
scrollbar.right { border-left: 1px solid #ff00ff; }
scrollbar > range > trough > slider { min-width: 8px; min-height: 8px; margin: -1px;
  border: 4px solid #ff00ff; border-radius: 0; background-color: #ff00ff; }
scrollbar > range > trough > slider:hover { background-color: #ff00ff; }
scrollbar > range > trough > slider:hover:active { background-color: #ff00ff; }
scrollbar > range > trough > slider:disabled { background-color: #ff00ff; }
scrollbar > range.fine-tune > trough > slider { min-width: 6px; min-height: 6px; }
scrollbar > range.fine-tune.horizontal > trough > slider { border-width: 5px 4px; }
scrollbar > range.fine-tune.vertical > trough > slider { border-width: 4px 5px; }
scrollbar.overlay-indicator:not(.dragging):not(.hovering) { border-color: #ff00ff; background-color: #ff00ff; }
scrollbar.overlay-indicator:not(.dragging):not(.hovering) > range > trough > slider { margin: 0;
  min-width: 3px; min-height: 3px; background-color: #ff00ff; border: 1px solid #ff00ff; }
scrollbar.overlay-indicator:not(.dragging):not(.hovering).horizontal > range > trough > slider { margin: 0 2px; min-width: 40px; }
scrollbar.overlay-indicator:not(.dragging):not(.hovering).vertical > range > trough > slider { margin: 2px 0; min-height: 40px; }
scrollbar.overlay-indicator.dragging, scrollbar.overlay-indicator.hovering { background-color: #ff00ff; border: 1px solid #ff00ff; }
scrollbar.horizontal > range > trough > slider { min-width: 40px; }
scrollbar.vertical > range > trough > slider { min-height: 40px; }
`

// scrollControlClass on a scrolled window makes scrollControlCSS, above
// every other sheet, paint its pulled end: the positive control of the
// overshoot checks (the pull really is held past the end).
const (
	scrollControlClass = "w4l-test-overshoot"
	scrollControlCSS   = `
scrolledwindow.w4l-test-overshoot > overshoot.top, scrolledwindow.w4l-test-overshoot > overshoot.bottom,
scrolledwindow.w4l-test-overshoot > overshoot.left, scrolledwindow.w4l-test-overshoot > overshoot.right {
  background: #ff00ff; }
`
)

// useScrollProbe installs scrollProbeCSS just above the theme and
// scrollControlCSS above everything, for the test. GTK must be up
// (testUI).
func useScrollProbe(t *testing.T) {
	t.Helper()
	display := gdk.DisplayGetDefault()
	for _, s := range []struct {
		css      string
		priority uint
	}{
		{scrollProbeCSS, gtk.STYLE_PROVIDER_PRIORITY_SETTINGS + 1},
		{scrollControlCSS, gtk.STYLE_PROVIDER_PRIORITY_USER + 100},
	} {
		p := gtk.NewCSSProvider()
		if errs, warns := loadCSSChecked(p, s.css); len(errs)+len(warns) > 0 {
			t.Fatalf("probe css: %v %v", errs, warns)
		}
		gtk.StyleContextAddProviderForDisplay(display, p, s.priority)
		t.Cleanup(func() { gtk.StyleContextRemoveProviderForDisplay(display, p) })
	}
}

// probeColor reports whether c is the probe's magenta (also thinned by an
// opacity or an antialiased edge).
func probeColor(c color.NRGBA) bool {
	return c.A > 40 && int(c.R)-int(c.G) > 70 && int(c.B)-int(c.G) > 70
}

// newProbePixels counts the pixels that are probe magenta in now and were
// not in rest (the app has purple avatars and emoji of its own).
func newProbePixels(rest, now *image.NRGBA) int {
	if rest.Rect != now.Rect {
		return now.Rect.Dx() * now.Rect.Dy()
	}
	n := 0
	for y := now.Rect.Min.Y; y < now.Rect.Max.Y; y++ {
		for x := now.Rect.Min.X; x < now.Rect.Max.X; x++ {
			if probeColor(now.NRGBAAt(x, y)) && !probeColor(rest.NRGBAAt(x, y)) {
				n++
			}
		}
	}
	return n
}

// frameWait waits for two painted frames of the main window between
// steps: GTK restyles and lays out in a frame.
type frameWait struct {
	seen int
	on   bool
	h    coreglib.SignalHandle
}

func (f *frameWait) done(u *ui) bool {
	fc := gdk.BaseFrameClock(u.window.FrameClock())
	if !f.on {
		f.on, f.seen = true, 0
		f.h = fc.ConnectAfterPaint(func() { f.seen++ })
	}
	if f.seen < 2 {
		u.window.QueueDraw()
		return false
	}
	fc.HandlerDisconnect(f.h)
	f.on = false
	return true
}

// findScrolled is the first mapped scrolled window under root that ok
// accepts.
func findScrolled(root gtk.Widgetter, ok func(*gtk.ScrolledWindow) bool) *gtk.ScrolledWindow {
	if root == nil {
		return nil
	}
	w := gtk.BaseWidget(root)
	if sw, is := w.Cast().(*gtk.ScrolledWindow); is && w.Mapped() && ok(sw) {
		return sw
	}
	for c := w.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if sw := findScrolled(c, ok); sw != nil {
			return sw
		}
	}
	return nil
}

// pickedAt is the widget the pointer would be on in the middle of the
// pixel x, y of win (what a click there goes to), and whether that is bar
// or a part of it.
func pickedAt(win *gtk.Window, x, y int, bar gtk.Widgetter) (name string, inBar bool) {
	return pickedAtPoint(win, float64(x)+0.5, float64(y)+0.5, bar)
}

// pickedAtPoint is pickedAt for a point of win: a pointer is not always in
// the middle of a pixel, and one that moves in whole pixels is on their
// near edge.
func pickedAtPoint(win *gtk.Window, x, y float64, bar gtk.Widgetter) (name string, inBar bool) {
	p := win.Pick(x, y, gtk.PickDefault)
	if p == nil {
		return "nothing", false
	}
	w := gtk.BaseWidget(p)
	name = w.CSSName()
	for ; w != nil; w = parentOf(w) {
		if sameObject(w, bar) {
			return name, true
		}
	}
	return name, false
}

func parentOf(w *gtk.Widget) *gtk.Widget {
	if p := w.Parent(); p != nil {
		return gtk.BaseWidget(p)
	}
	return nil
}

// contentRect is w's content box (what it paints its background in, here
// the painted thumb of a slider with a clear border) in the coordinates
// of to: a widget's own size and origin are its content's.
func contentRect(w *gtk.Widget, to gtk.Widgetter) (image.Rectangle, bool) {
	p, ok := w.ComputePoint(to, graphene.NewPointAlloc().Init(0, 0))
	if !ok {
		return image.Rectangle{}, false
	}
	x, y := int(math.Round(float64(p.X()))), int(math.Round(float64(p.Y())))
	return image.Rect(x, y, x+w.Width(), y+w.Height()), true
}

// pointerIn is the real pointer's place in win's coordinates, when it is
// over the window.
func pointerIn(win *gtk.Window) (x, y float64, ok bool) {
	surf := win.Surface()
	seat := gdk.DisplayGetDefault().DefaultSeat()
	if surf == nil || seat == nil {
		return 0, 0, false
	}
	dev := gdk.BaseSeat(seat).Pointer()
	if dev == nil {
		return 0, 0, false
	}
	x, y, _, ok = gdk.BaseSurface(surf).DevicePosition(dev)
	tx, ty := win.SurfaceTransform()
	return x - tx, y - ty, ok
}
