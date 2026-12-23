// Helpers for the popup tests (popups_*_gtk_test.go): painted pixels of a
// real, mapped popover and its place in the window.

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
	"strings"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// popShotsDir is where the popup tests leave their renders for a person
// to look at ("" = nowhere): W4L_POPUPS_SHOTS.
func popShotsDir() string { return os.Getenv("W4L_POPUPS_SHOTS") }

// popContents is p's contents node: the painted box inside the shadow
// margin of the popover's surface.
func popContents(p *gtk.Popover) *gtk.Widget {
	for c := gtk.BaseWidget(p).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if gtk.BaseWidget(c).CSSName() == "contents" {
			return gtk.BaseWidget(c)
		}
	}
	return nil
}

// popBoundsIn is w's bounds in ancestor's coordinates.
func popBoundsIn(w, ancestor gtk.Widgetter) (image.Rectangle, bool) {
	b, ok := gtk.BaseWidget(w).ComputeBounds(ancestor)
	if !ok {
		return image.Rectangle{}, false
	}
	x, y := int(b.X()), int(b.Y())
	return image.Rect(x, y, x+int(b.Width()), y+int(b.Height())), true
}

// popRender paints w (a popover or the window's content) and returns the
// image; dir holds the temporary file.
func popRender(w gtk.Widgetter, dir string) (*image.NRGBA, error) {
	bw := gtk.BaseWidget(w)
	path := filepath.Join(dir, fmt.Sprintf("pop-%p.png", bw))
	if err := saveWidgetPNG(w, bw.Width(), bw.Height(), path); err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	defer os.Remove(path)
	src, err := png.Decode(f)
	if err != nil {
		return nil, err
	}
	out := image.NewNRGBA(src.Bounds())
	draw.Draw(out, out.Bounds(), src, src.Bounds().Min, draw.Src)
	return out, nil
}

// popMainColor is the most frequent colour in r of img: the background
// of a box whatever is drawn on it.
func popMainColor(img *image.NRGBA, r image.Rectangle) color.NRGBA {
	r = r.Intersect(img.Bounds())
	count := map[color.NRGBA]int{}
	var best color.NRGBA
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			c := img.NRGBAAt(x, y)
			count[c]++
			if count[c] > count[best] {
				best = c
			}
		}
	}
	return best
}

// popNear reports whether a and b differ by at most tol in each channel.
func popNear(a, b color.NRGBA, tol int) bool {
	d := func(x, y uint8) bool { return int(x)-int(y) <= tol && int(y)-int(x) <= tol }
	return d(a.R, b.R) && d(a.G, b.G) && d(a.B, b.B) && d(a.A, b.A)
}

// popHex is "#rrggbb" as an opaque colour.
func popHex(s string) color.NRGBA {
	var r, g, b uint8
	if _, err := fmt.Sscanf(s, "#%02x%02x%02x", &r, &g, &b); err != nil {
		panic("popHex: " + s)
	}
	return color.NRGBA{r, g, b, 255}
}

// popOver is c drawn over the opaque colour under.
func popOver(c, under color.NRGBA) color.NRGBA {
	mix := func(a, b uint8) uint8 { return uint8((int(a)*int(c.A) + int(b)*(255-int(c.A)) + 127) / 255) }
	return color.NRGBA{mix(c.R, under.R), mix(c.G, under.G), mix(c.B, under.B), 255}
}

// popContrast is the WCAG contrast ratio of two opaque colours (1 to 21).
func popContrast(a, b color.NRGBA) float64 {
	lum := func(c color.NRGBA) float64 {
		lin := func(v uint8) float64 {
			s := float64(v) / 255
			if s <= 0.04045 {
				return s / 12.92
			}
			return math.Pow((s+0.055)/1.055, 2.4)
		}
		return 0.2126*lin(c.R) + 0.7152*lin(c.G) + 0.0722*lin(c.B)
	}
	la, lb := lum(a), lum(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// popWindowRect is where p's contents box is in win's coordinates, as the
// compositor placed the popup.
func popWindowRect(win *gtk.Window, p *gtk.Popover) (image.Rectangle, bool) {
	c := popContents(p)
	s := p.NativeSurface.Surface()
	if c == nil || s == nil || !p.Mapped() {
		return image.Rectangle{}, false
	}
	r, ok := popBoundsIn(c, p)
	if !ok {
		return image.Rectangle{}, false
	}
	popup := &gdk.Popup{Surface: *gdk.BaseSurface(s)}
	px, py := p.NativeSurface.SurfaceTransform()
	wx, wy := win.NativeSurface.SurfaceTransform()
	return r.Add(image.Pt(popup.PositionX()+int(px-wx), popup.PositionY()+int(py-wy))), true
}

// popSave writes the window with p drawn at its place to
// $W4L_POPUPS_SHOTS/name.png (nothing without the variable). It reports
// false when the window could not be painted yet (a pending resize):
// try again in a later frame.
func popSave(t *testing.T, win *gtk.Window, p *gtk.Popover, name string) bool {
	dir := popShotsDir()
	if dir == "" {
		return true
	}
	base, err := popRender(win, t.TempDir())
	if err != nil {
		return false
	}
	// The popup may hang outside the window: give the picture room.
	const room = 260
	out := image.NewNRGBA(image.Rect(0, 0, base.Bounds().Dx()+room, base.Bounds().Dy()+room))
	draw.Draw(out, out.Bounds(), image.NewUniform(color.NRGBA{120, 0, 0, 255}), image.Point{}, draw.Src)
	draw.Draw(out, base.Bounds(), base, image.Point{}, draw.Src)
	if p != nil && p.Mapped() {
		if pimg, err := popRender(p, t.TempDir()); err != nil {
			t.Logf("%s: popover: %v", name, err)
		} else if at, ok := popWindowRect(win, p); ok {
			c, _ := popBoundsIn(popContents(p), p)
			draw.Draw(out, pimg.Bounds().Add(at.Min.Sub(c.Min)), pimg, image.Point{}, draw.Over)
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Logf("%s: %v", name, err)
		return true
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Logf("%s: %v", name, err)
		return true
	}
	defer f.Close()
	if err := png.Encode(f, out); err != nil {
		t.Logf("%s: %v", name, err)
	}
	return true
}

// popWalk calls f for every descendant of root (popovers included) until
// f returns true, and returns that widget.
func popWalk(root gtk.Widgetter, f func(w gtk.Widgetter) bool) gtk.Widgetter {
	for c := gtk.BaseWidget(root).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if f(c) {
			return c
		}
		if w := popWalk(c, f); w != nil {
			return w
		}
	}
	return nil
}

// popByClass is the first descendant of root with the CSS class.
func popByClass(root gtk.Widgetter, class string) gtk.Widgetter {
	return popWalk(root, func(w gtk.Widgetter) bool { return gtk.BaseWidget(w).HasCSSClass(class) })
}

// popProblems collects what a test finds wrong while the UI runs, so one
// run reports every problem (failf stops at the first).
type popProblems struct{ list []string }

func (b *popProblems) addf(format string, args ...any) {
	b.list = append(b.list, fmt.Sprintf(format, args...))
}

// report fails t with the collected problems, if any.
func (b *popProblems) report(t *testing.T) {
	t.Helper()
	if len(b.list) > 0 {
		t.Error(strings.Join(b.list, "\n"))
	}
}

// popFind is the first popover under root (its own popover children and
// those of its descendants) for which ok is true.
func popFind(root gtk.Widgetter, ok func(p *gtk.Popover) bool) *gtk.Popover {
	for c := gtk.BaseWidget(root).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if p := popoverOf(c); p != nil && ok(p) {
			return p
		}
		if p := popFind(c, ok); p != nil {
			return p
		}
	}
	return nil
}
