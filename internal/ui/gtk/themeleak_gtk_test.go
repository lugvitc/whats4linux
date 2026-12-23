// Helpers for painted-pixel checks: does the stock theme still paint a
// widget the app styles itself?

//go:build !race

package gtkui

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// themeLeakColor is what a themeLeakProbe rule paints.
const themeLeakColor = "#ff00ff"

// themeLeakProbe installs css for the test just above the theme (GTK
// loads it at the settings priority) and below the app's stylesheet:
// rules that copy a stock Adwaita selector and paint themeLeakColor.
// Where the app does not override the stock rule, magenta shows,
// whatever theme the machine has and in both the light and the dark
// variant.
func themeLeakProbe(t *testing.T, css string) {
	t.Helper()
	testUI(t)
	p := gtk.NewCSSProvider()
	if errs, _ := loadCSSChecked(p, css); len(errs) > 0 {
		t.Fatalf("probe css: %v", errs)
	}
	d := gdk.DisplayGetDefault()
	gtk.StyleContextAddProviderForDisplay(d, p, gtk.STYLE_PROVIDER_PRIORITY_SETTINGS+1)
	t.Cleanup(func() { gtk.StyleContextRemoveProviderForDisplay(d, p) })
}

// paintedSeq numbers the files paintedNRGBA writes.
var paintedSeq int

// painted is a widget as it paints now, addressed in the widget's own
// coordinates. saveWidgetPNG draws the border box into the content size,
// so a widget with CSS padding comes out scaled down: flat areas keep
// their exact colour, edges are resampled.
type painted struct {
	img    *image.NRGBA
	x0, y0 float64 // the border box's origin in widget coordinates
	sx, sy float64 // image pixels per widget pixel
}

// paintedNRGBA is w as it paints now (its own render node: what lies
// beneath w is not part of it, so a translucent background keeps its
// alpha). The PNG goes to dir, or to $W4L_PAINT_DIR when that is set.
func paintedNRGBA(w gtk.Widgetter, dir string) (*painted, error) {
	bw := gtk.BaseWidget(w)
	box, ok := bw.ComputeBounds(w)
	if !ok || box.Width() <= 0 || box.Height() <= 0 || bw.Width() <= 0 || bw.Height() <= 0 {
		return nil, fmt.Errorf("widget has no size")
	}
	paintedSeq++
	if keep := os.Getenv("W4L_PAINT_DIR"); keep != "" {
		dir = keep // keeps the renders for a look
	}
	path := filepath.Join(dir, fmt.Sprintf("painted-%d.png", paintedSeq))
	if err := saveWidgetPNG(w, bw.Width(), bw.Height(), path); err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	src, err := png.Decode(f)
	if err != nil {
		return nil, err
	}
	img := image.NewNRGBA(src.Bounds())
	draw.Draw(img, img.Bounds(), src, src.Bounds().Min, draw.Src)
	return &painted{img: img, x0: float64(box.X()), y0: float64(box.Y()),
		sx: float64(bw.Width()) / float64(box.Width()), sy: float64(bw.Height()) / float64(box.Height())}, nil
}

// at is the colour painted at the widget pixel (x, y).
func (p *painted) at(x, y int) color.NRGBA {
	return p.img.NRGBAAt(int((float64(x)+0.5-p.x0)*p.sx), int((float64(y)+0.5-p.y0)*p.sy))
}

// each calls f for every image pixel that lies inside the widget
// rectangle r.
func (p *painted) each(r image.Rectangle, f func(c color.NRGBA)) {
	m := image.Rect(int(math.Ceil((float64(r.Min.X)-p.x0)*p.sx)), int(math.Ceil((float64(r.Min.Y)-p.y0)*p.sy)),
		int(math.Floor((float64(r.Max.X)-p.x0)*p.sx)), int(math.Floor((float64(r.Max.Y)-p.y0)*p.sy))).Intersect(p.img.Bounds())
	for y := m.Min.Y; y < m.Max.Y; y++ {
		for x := m.Min.X; x < m.Max.X; x++ {
			f(p.img.NRGBAAt(x, y))
		}
	}
}

// leak counts the pixels a themeLeakProbe rule painted (magenta, also
// blended at half strength or more).
func (p *painted) leak() int {
	n := 0
	for i := 0; i < len(p.img.Pix); i += 4 {
		r, g, b, a := int(p.img.Pix[i]), int(p.img.Pix[i+1]), int(p.img.Pix[i+2]), p.img.Pix[i+3]
		if a >= 0x40 && r > g+90 && b > g+90 {
			n++
		}
	}
	return n
}

// count is the number of pixels inside the widget rectangle r within
// tol of c, and the number of pixels looked at.
func (p *painted) count(r image.Rectangle, c color.NRGBA, tol int) (n, of int) {
	p.each(r, func(got color.NRGBA) {
		of++
		if rgbNear(got, c, tol) {
			n++
		}
	})
	return n, of
}

// all reports whether every pixel inside the widget rectangle r is
// within tol of c (false for an empty rectangle).
func (p *painted) all(r image.Rectangle, c color.NRGBA, tol int) bool {
	n, of := p.count(r, c, tol)
	return of > 0 && n == of
}

// rgbHex is "#rrggbb" as an opaque color.
func rgbHex(s string) color.NRGBA {
	var r, g, b uint8
	if _, err := fmt.Sscanf(s, "#%02x%02x%02x", &r, &g, &b); err != nil {
		panic("rgbHex: " + s)
	}
	return color.NRGBA{r, g, b, 0xff}
}

// rgbNear reports whether a and b differ by at most tol in every channel
// (alpha included).
func rgbNear(a, b color.NRGBA, tol int) bool {
	d := func(x, y uint8) bool { return int(x)-int(y) <= tol && int(y)-int(x) <= tol }
	return d(a.R, b.R) && d(a.G, b.G) && d(a.B, b.B) && d(a.A, b.A)
}

// paintRectIn is w's rectangle in ancestor's coordinates.
func paintRectIn(w, ancestor gtk.Widgetter) (image.Rectangle, bool) {
	b, ok := gtk.BaseWidget(w).ComputeBounds(ancestor)
	if !ok {
		return image.Rectangle{}, false
	}
	x, y := int(b.X()), int(b.Y())
	return image.Rect(x, y, x+int(b.Width()), y+int(b.Height())), true
}

// stepShotState drives the UI into the --show state name and waits for
// a few painted frames after it reported done.
func stepShotState(name string) []uiStep {
	var finished bool
	var shotErr error
	return []uiStep{
		{"show " + name, func(u *ui) bool {
			fn := extensions.shots[name]
			if fn == nil {
				failf("no screenshot action %q", name)
				return true
			}
			fn(u.c.host(), func(err error) { finished, shotErr = true, err })
			return true
		}},
		{"shown " + name, func(u *ui) bool {
			if finished && shotErr != nil {
				failf("%s: %v", name, shotErr)
			}
			return finished
		}},
		stepSettle("paint", 300*time.Millisecond),
	}
}
