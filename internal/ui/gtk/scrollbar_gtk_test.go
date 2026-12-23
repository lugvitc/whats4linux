// GTK display tests of the app's scroll bar: a thin round thumb in the
// palette's secondary colour, no trough, the same in every list (see
// sidebar_gtk_test.go for why they skip -race). With W4L_SHOTS_DIR set, a
// picture of every state is written there.

//go:build !race

package gtkui

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// The scroll bar of css/base-scroll.css.
const (
	thumbThin   = 4  // px across, over the content at rest
	thumbWide   = 6  // px across, within the pointer's reach and where bars are always shown
	thumbBorder = 3  // px of clear border around the thumb, and between the bar and the edge
	barMinimum  = 46 // px, the least length of a scroll bar: GTK's own, layouts are built on it
	stockActive = 0x1b6acb
)

// thumbColors are the thumb's colour (the palette's @secondary pair) and
// its opacity at rest, under the pointer and while pressed.
func thumbColors(dark bool) (c color.NRGBA, rest, hover, pressed float64) {
	if dark {
		return color.NRGBA{0xab, 0xab, 0xab, 0xff}, 0.5, 0.7, 0.9
	}
	return color.NRGBA{0x54, 0x65, 0x6f, 0xff}, 0.45, 0.65, 0.85
}

// barStage is a scrolled window of a fixed size over empty content, on a
// background of the app's, in a window with the app's classes.
type barStage struct {
	t       *testing.T
	dark    bool
	win     *gtk.Window
	panel   *gtk.Box
	content *gtk.Box
	sw      *gtk.ScrolledWindow
	drive   *swDrive
	tick    float64
}

func newBarStage(t *testing.T, dark bool) *barStage {
	t.Helper()
	s := &barStage{t: t, dark: dark, tick: 1}
	s.content = gtk.NewBox(gtk.OrientationVertical, 0)
	s.content.SetSizeRequest(100, 3000)
	s.sw = gtk.NewScrolledWindow()
	s.sw.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	s.sw.SetChild(s.content)
	s.sw.SetSizeRequest(300, 240)
	s.panel = gtk.NewBox(gtk.OrientationVertical, 0)
	s.panel.AddCSSClass("content-pane") // a background of the app's, for the pictures
	s.panel.SetHAlign(gtk.AlignStart)
	s.panel.SetVAlign(gtk.AlignStart)
	s.panel.Append(s.sw)
	useAppCSS(t, s.panel)
	useScrollProbe(t)
	s.win = gtk.NewWindow()
	s.win.AddCSSClass("main-window")
	if dark {
		s.win.AddCSSClass(darkClass)
	}
	s.win.SetDefaultSize(700, 560)
	s.win.SetChild(s.panel)
	s.win.Present()
	t.Cleanup(s.win.Destroy)
	pumpUntil(t, "window mapped", func() bool { return s.sw.Mapped() && s.sw.Height() > 0 })
	pumpFrames(t, s.win, 3)
	awayFromPointer(t, s.win, s.panel)
	var err error
	if s.drive, err = driveScrolled(s.sw); err != nil {
		t.Fatal(err)
	}
	return s
}

// awayFromPointer moves stage (at the window's top left) out from under
// the real pointer, which GTK would answer by widening the scroll bar and
// lighting the thumb: wherever the machine's pointer rests, the test sees
// the bar as it is with the pointer elsewhere. No room for that fails the
// test.
func awayFromPointer(t *testing.T, win *gtk.Window, stage *gtk.Box) {
	t.Helper()
	px, py, ok := pointerIn(win)
	if !ok {
		return
	}
	const clear = 60 // px between the stage and the pointer: GTK reacts within 10
	w, h := float64(stage.Width()), float64(stage.Height())
	free := func(x, y float64) bool {
		return px < x-clear || px > x+w+clear || py < y-clear || py > y+h+clear
	}
	for _, at := range [][2]float64{{0, 0}, {px + clear + 1, 0}, {0, py + clear + 1}} {
		if !free(at[0], at[1]) || at[0]+w > float64(win.Width()) || at[1]+h > float64(win.Height()) {
			continue
		}
		stage.SetMarginStart(int(at[0]))
		stage.SetMarginTop(int(at[1]))
		pumpFrames(t, win, 3)
		return
	}
	t.Fatalf("the pointer (at %.0f,%.0f of the %dx%d test window) leaves no room for the scroll bar away from it: move the pointer", px, py, win.Width(), win.Height())
}

func (s *barStage) bar() *gtk.Scrollbar { return s.sw.VScrollbar().(*gtk.Scrollbar) }

// slider is bar's thumb.
func (s *barStage) slider(bar *gtk.Scrollbar) *gtk.Widget {
	s.t.Helper()
	slider := sliderOf(bar)
	if slider == nil {
		s.t.Fatal("the scroll bar has no slider")
	}
	return slider
}

// show scrolls one wheel tick, which shows the scroll bar for two seconds,
// and waits until it is fully visible and its transitions are over.
func (s *barStage) show(bar *gtk.Scrollbar) {
	s.t.Helper()
	s.tick = -s.tick
	if o := bar.Orientation(); o == gtk.OrientationHorizontal {
		s.drive.scroll(-s.tick, 0)
	} else {
		s.drive.scroll(0, -s.tick)
	}
	pumpUntil(s.t, "scroll bar shown", func() bool { return bar.Opacity() > 0.999 })
	pumpFor(250 * time.Millisecond)
	pumpFrames(s.t, s.win, 2)
}

// thumbRect is the painted thumb of bar in w's coordinates.
func (s *barStage) thumbRect(bar *gtk.Scrollbar, w gtk.Widgetter) image.Rectangle {
	s.t.Helper()
	r, ok := contentRect(s.slider(bar), w)
	if !ok {
		s.t.Fatal("the slider has no place in the widget")
	}
	return r
}

func near8(a, b uint8, tol int) bool { return int(a)-int(b) <= tol && int(b)-int(a) <= tol }

// checkBar renders the scroll bar alone and checks its thumb: across px
// thick, the palette colour at opacity alpha, round ends, 3 px off the
// scrolled window's edge and off the track's ends, and nothing else
// painted (no trough, nothing of the theme's).
func (s *barStage) checkBar(state string, bar *gtk.Scrollbar, across int, alpha float64) {
	s.t.Helper()
	base, _, _, _ := thumbColors(s.dark)
	img, err := paintedImage(bar, filepath.Join(s.t.TempDir(), "bar.png"))
	if err != nil {
		s.t.Fatalf("%s: %v", state, err)
	}
	thumb, inSW := s.thumbRect(bar, bar), s.thumbRect(bar, s.sw)
	got, edge, start := thumb.Dx(), s.sw.Width()-inSW.Max.X, inSW.Min.Y
	if bar.Orientation() == gtk.OrientationHorizontal {
		got, edge, start = thumb.Dy(), s.sw.Height()-inSW.Max.Y, inSW.Min.X
	}
	if got != across {
		s.t.Errorf("%s: the thumb is %d px across, want %d", state, got, across)
	}
	if edge != thumbBorder || start < thumbBorder {
		s.t.Errorf("%s: the thumb is %d px off the edge and %d px off the track's start, want %d and at least %d", state, edge, start, thumbBorder, thumbBorder)
	}
	outside, probe := 0, 0
	for y := img.Rect.Min.Y; y < img.Rect.Max.Y; y++ {
		for x := img.Rect.Min.X; x < img.Rect.Max.X; x++ {
			c := img.NRGBAAt(x, y)
			if probeColor(c) {
				probe++
			}
			if c.A > 3 && !image.Pt(x, y).In(thumb) { // the round ends bleed 1/255 into the next pixel
				outside++
			}
		}
	}
	if probe > 0 {
		s.t.Errorf("%s: %d px of the theme's scroll bar are painted", state, probe)
	}
	if outside > 0 {
		s.t.Errorf("%s: %d px are painted outside the thumb (a trough?)", state, outside)
	}
	mid := img.NRGBAAt(thumb.Min.X+thumb.Dx()/2, thumb.Min.Y+thumb.Dy()/2)
	want := color.NRGBA{base.R, base.G, base.B, uint8(math.Round(alpha * 255))}
	if !near8(mid.R, want.R, 3) || !near8(mid.G, want.G, 3) || !near8(mid.B, want.B, 3) || !near8(mid.A, want.A, 4) {
		s.t.Errorf("%s: the thumb is %v, want %v", state, mid, want)
	}
	if near8(mid.R, stockActive>>16&0xff, 40) && near8(mid.G, stockActive>>8&0xff, 40) && near8(mid.B, stockActive&0xff, 40) {
		s.t.Errorf("%s: the thumb is the theme's blue %v", state, mid)
	}
	// Round ends: the corners of the thumb's box are mostly clear.
	for _, p := range []image.Point{thumb.Min, {thumb.Max.X - 1, thumb.Min.Y}, {thumb.Min.X, thumb.Max.Y - 1}, {thumb.Max.X - 1, thumb.Max.Y - 1}} {
		if c := img.NRGBAAt(p.X, p.Y); int(c.A) > int(want.A)*9/10 { // a 3 px thumb covers 82% of its corners
			s.t.Errorf("%s: the thumb's corner %v is filled (alpha %d of %d): square ends", state, p, c.A, want.A)
		}
	}
	if dir := os.Getenv("W4L_SHOTS_DIR"); dir != "" {
		theme := "light"
		if s.dark {
			theme = "dark"
		}
		saveWidgetPNG(s.panel, s.panel.Width(), s.panel.Height(), filepath.Join(dir, fmt.Sprintf("scrollbar-%s-%s.png", theme, state)))
	}
}

// checkMinimum: the bar's least length, which is the least height of its
// scrolled window, is GTK's 46 px in every state and at every UI scale.
func (s *barStage) checkMinimum(state string) {
	s.t.Helper()
	if m := minOf(s.bar(), gtk.OrientationVertical, -1); m != barMinimum {
		s.t.Errorf("%s: the scroll bar is at least %d px long, want %d", state, m, barMinimum)
	}
}

// overlayBar is the stage's bar when it lies over the content, at rest
// (the usual way; a machine with overlay scrolling switched off shows bars
// always: TestScrollbarAlwaysShown).
func (s *barStage) overlayBar() *gtk.Scrollbar {
	s.t.Helper()
	bar := s.bar()
	if !bar.HasCSSClass("overlay-indicator") {
		s.t.Skip("overlay scrolling is off on this machine")
	}
	s.show(bar)
	if bar.HasCSSClass("hovering") {
		s.t.Fatal("GTK has the pointer within reach of the test's scroll bar although the stage was put away from it")
	}
	return bar
}

// The scroll bar in its states, both themes: at rest a 4 px round thumb in
// the palette's secondary colour, 3 px off the edge; 6 px within the
// pointer's reach; stronger under the pointer and while pressed (never the
// theme's blue); nothing else painted in any state, and the bar's least
// length the same in all of them.
func TestScrollbarLook(t *testing.T) {
	for _, theme := range []string{"dark", "light"} {
		t.Run(theme, func(t *testing.T) {
			testUI(t)
			s := newBarStage(t, theme == "dark")
			_, rest, hover, pressed := thumbColors(s.dark)
			s.checkMinimum("hidden")
			bar := s.overlayBar()
			slider := s.slider(bar)
			rng := bar.FirstChild().(*gtk.Range)
			s.checkBar("rest", bar, thumbThin, rest)
			s.checkMinimum("rest")

			// GTK marks the bar "hovering" when the pointer comes within 5 px.
			bar.AddCSSClass("hovering")
			pumpUntil(t, "wide thumb", func() bool { return slider.Width() == thumbWide })
			s.show(bar)
			s.checkBar("reach", bar, thumbWide, rest)
			s.checkMinimum("reach")

			slider.SetStateFlags(gtk.StateFlagPrelight, false)
			s.show(bar)
			s.checkBar("hover", bar, thumbWide, hover)

			// A press: GTK sets the thumb active and the range "dragging".
			slider.SetStateFlags(gtk.StateFlagPrelight|gtk.StateFlagActive, false)
			rng.AddCSSClass("dragging")
			s.show(bar)
			s.checkBar("pressed", bar, thumbWide, pressed)
			s.checkMinimum("pressed")

			// Shift while dragging (fine tuning): thin.
			rng.AddCSSClass("fine-tune")
			pumpUntil(t, "thin thumb", func() bool { return slider.Width() == thumbThin })
			s.show(bar)
			s.checkBar("fine-tune", bar, thumbThin, pressed)

			rng.RemoveCSSClass("fine-tune")
			rng.RemoveCSSClass("dragging")
			slider.UnsetStateFlags(gtk.StateFlagPrelight | gtk.StateFlagActive)
			bar.RemoveCSSClass("hovering")
			pumpUntil(t, "thin thumb", func() bool { return slider.Width() == thumbThin })
		})
	}
}

// The thumb's thickness follows the UI scale; the bar's least length and
// its distance from the edge do not (the composer and the window's minimum
// size are built on the first, the pane divider's reach is the toolkit's).
func TestScrollbarUIScale(t *testing.T) {
	testUI(t)
	s := newBarStage(t, true)
	bar := s.overlayBar()
	slider := s.slider(bar)
	_, rest, _, _ := thumbColors(true)
	for percent, across := range map[int]int{80: 3, 150: 6} {
		remove := useScaleLayer(t, s.panel, percent)
		pumpUntil(t, fmt.Sprintf("%d%% thumb", percent), func() bool {
			s.win.QueueDraw()
			return slider.Width() == across
		})
		s.show(bar)
		s.checkBar(fmt.Sprintf("rest-%d", percent), bar, across, rest)
		s.checkMinimum(fmt.Sprintf("%d%%", percent))
		remove()
		pumpUntil(t, "100% thumb", func() bool {
			s.win.QueueDraw()
			return slider.Width() == thumbThin
		})
	}
}

// Where scroll bars are always shown (overlay scrolling off) both bars and
// the corner between them paint nothing but the two thumbs, 6 px across
// whether the pointer is near or not (the bars take room: no resizing).
func TestScrollbarAlwaysShown(t *testing.T) {
	for _, theme := range []string{"dark", "light"} {
		t.Run(theme, func(t *testing.T) {
			testUI(t)
			s := newBarStage(t, theme == "dark")
			_, rest, _, _ := thumbColors(s.dark)
			s.sw.SetOverlayScrolling(false)
			s.sw.SetPolicy(gtk.PolicyAutomatic, gtk.PolicyAutomatic)
			s.content.SetSizeRequest(3000, 3000)
			v, h := s.bar(), s.sw.HScrollbar().(*gtk.Scrollbar)
			pumpUntil(t, "both scroll bars", func() bool {
				return v.Mapped() && h.Mapped() && !v.HasCSSClass("overlay-indicator") && v.Width() > 0 && h.Height() > 0
			})
			pumpFor(250 * time.Millisecond)
			pumpFrames(t, s.win, 2)
			s.checkBar("always-vertical", v, thumbWide, rest)
			s.checkBar("always-horizontal", h, thumbWide, rest)
			// The room a bar takes: the thumb and 3 px on both sides.
			if w, hh := minOf(v, gtk.OrientationHorizontal, -1), minOf(h, gtk.OrientationVertical, -1); w != thumbWide+2*thumbBorder || hh != thumbWide+2*thumbBorder {
				t.Errorf("the scroll bars take %d and %d px, want %d", w, hh, thumbWide+2*thumbBorder)
			}
			if m := minOf(h, gtk.OrientationHorizontal, -1); m != barMinimum {
				t.Errorf("the horizontal scroll bar is at least %d px long, want %d", m, barMinimum)
			}
			// The whole scrolled window (it has no background): the two thumbs
			// and nothing else, no trough and no box in the corner.
			img, err := paintedImage(s.sw, filepath.Join(t.TempDir(), "sw.png"))
			if err != nil {
				t.Fatal(err)
			}
			vt, ht := s.thumbRect(v, s.sw), s.thumbRect(h, s.sw)
			other, where := 0, image.Rectangle{}
			for y := img.Rect.Min.Y; y < img.Rect.Max.Y; y++ {
				for x := img.Rect.Min.X; x < img.Rect.Max.X; x++ {
					if p := image.Pt(x, y); img.NRGBAAt(x, y).A > 3 && !p.In(vt) && !p.In(ht) {
						other++
						where = where.Union(image.Rect(x, y, x+1, y+1))
					}
				}
			}
			if other > 0 {
				t.Errorf("%d px beside the thumbs (%v, %v), within %v, are painted: a trough or a corner box", other, vt, ht, where)
			}
			if dir := os.Getenv("W4L_SHOTS_DIR"); dir != "" {
				saveWidgetPNG(s.panel, s.panel.Width(), s.panel.Height(), filepath.Join(dir, "scrollbar-"+theme+"-always-shown.png"))
			}
		})
	}
}
