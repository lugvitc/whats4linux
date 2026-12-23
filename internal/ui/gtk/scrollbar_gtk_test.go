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

	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/graphene"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// The scroll bar of css/base-scroll.css.
const (
	thumbThin   = 4  // px across, over the content at rest
	thumbWide   = 6  // px across, within the pointer's reach and where bars are always shown
	thumbBorder = 3  // px of clear border around the thumb: off the edge, off the track's ends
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
// background of the app's.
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
	s.win.SetDefaultSize(400, 400)
	s.win.SetChild(s.panel)
	s.win.Present()
	t.Cleanup(s.win.Destroy)
	pumpUntil(t, "window mapped", func() bool { return s.sw.Mapped() && s.sw.Height() > 0 })
	pumpFrames(t, s.win, 3)
	var err error
	if s.drive, err = driveScrolled(s.sw); err != nil {
		t.Fatal(err)
	}
	return s
}

func (s *barStage) bar() *gtk.Scrollbar { return s.sw.VScrollbar().(*gtk.Scrollbar) }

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

// thumbRect is the painted thumb of bar in w's coordinates: its slider
// without the clear border (a widget's own size and origin are its
// content's).
func (s *barStage) thumbRect(bar *gtk.Scrollbar, w gtk.Widgetter) image.Rectangle {
	s.t.Helper()
	slider := sliderOf(bar)
	if slider == nil {
		s.t.Fatal("the scroll bar has no slider")
	}
	p, ok := slider.ComputePoint(w, graphene.NewPointAlloc().Init(0, 0))
	if !ok {
		s.t.Fatal("the slider has no place in the widget")
	}
	x, y := int(math.Round(float64(p.X()))), int(math.Round(float64(p.Y())))
	return image.Rect(x, y, x+slider.Width(), y+slider.Height())
}

func near8(a, b uint8, tol int) bool { return int(a)-int(b) <= tol && int(b)-int(a) <= tol }

// checkBar renders the scroll bar alone and checks its thumb: across px
// thick, the palette colour at opacity alpha, round ends, and nothing
// else painted (no trough, nothing of the theme's).
func (s *barStage) checkBar(state string, bar *gtk.Scrollbar, across int, alpha float64) {
	s.t.Helper()
	base, _, _, _ := thumbColors(s.dark)
	img, err := paintedImage(bar, filepath.Join(s.t.TempDir(), "bar.png"))
	if err != nil {
		s.t.Fatalf("%s: %v", state, err)
	}
	thumb := s.thumbRect(bar, bar)
	got := thumb.Dx()
	if bar.Orientation() == gtk.OrientationHorizontal {
		got = thumb.Dy()
	}
	if got != across {
		s.t.Errorf("%s: the thumb is %d px across, want %d", state, got, across)
	}
	// Off the edge and off the ends of the track.
	edge, start := bar.Width()-thumb.Max.X, thumb.Min.Y
	if bar.Orientation() == gtk.OrientationHorizontal {
		edge, start = bar.Height()-thumb.Max.Y, thumb.Min.X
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
			bar := s.bar()
			slider := sliderOf(bar)
			if slider == nil {
				t.Fatal("the scroll bar has no slider")
			}
			rng := bar.FirstChild().(*gtk.Range)
			if !bar.HasCSSClass("overlay-indicator") {
				t.Skip("overlay scrolling is off on this machine")
			}
			s.checkMinimum("hidden")

			s.show(bar)
			if bar.HasCSSClass("hovering") {
				t.Skip("the pointer rests on the test's scroll bar")
			}
			s.checkBar("rest", bar, thumbThin, rest)
			s.checkMinimum("rest")
			// What the pointer can grab: GTK widens the bar within 5 px of it.
			if w := bar.Width(); w != thumbThin+2*thumbBorder {
				t.Errorf("the scroll bar is %d px wide at rest, want %d", w, thumbThin+2*thumbBorder)
			}

			// GTK marks the bar "hovering" when the pointer comes within 5 px.
			bar.AddCSSClass("hovering")
			pumpUntil(t, "wide thumb", func() bool { return slider.Width() == thumbWide })
			s.show(bar)
			s.checkBar("reach", bar, thumbWide, rest)
			s.checkMinimum("reach")
			if w := bar.Width(); w != thumbWide+2*thumbBorder {
				t.Errorf("the scroll bar is %d px wide within reach, want %d", w, thumbWide+2*thumbBorder)
			}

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

// The thumb's thickness follows the UI scale; the bar's least length does
// not (the composer and the window's minimum size are built on it).
func TestScrollbarUIScale(t *testing.T) {
	testUI(t)
	s := newBarStage(t, true)
	bar := s.bar()
	slider := sliderOf(bar)
	_, rest, _, _ := thumbColors(true)
	for percent, across := range map[int]int{80: 3, 150: 6} {
		remove := useScaleLayer(t, s.panel, percent)
		pumpUntil(t, fmt.Sprintf("%d%% thumb", percent), func() bool {
			s.win.QueueDraw()
			return slider.Width() == across
		})
		if !bar.HasCSSClass("overlay-indicator") {
			t.Skip("overlay scrolling is off on this machine")
		}
		s.show(bar)
		if bar.HasCSSClass("hovering") {
			t.Skip("the pointer rests on the test's scroll bar")
		}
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
			if w, hh := v.Width(), h.Height(); w != thumbWide+2*thumbBorder || hh != thumbWide+2*thumbBorder {
				t.Errorf("the scroll bars are %d and %d px wide, want %d", w, hh, thumbWide+2*thumbBorder)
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

// The contact list of the New chat popover has the scroll bar of every
// other list (its thumb was 0 px wide: invisible), while a popover that is
// only as tall as its content (a one-item menu, a short list) is still not
// held open at the scroll bar's least length.
func TestPopoverListScrollbar(t *testing.T) {
	t.Setenv("W4L_TEST_WINDOW", "1000x640")
	testUI(t)
	useScrollProbe(t)
	tmp := t.TempDir()
	var (
		list           *gtk.ScrolledWindow
		drive          *swDrive
		f1, f2, f3     frameWait
		menu           *gtk.PopoverMenu
		short          *gtk.Popover
		shortLabel     *gtk.Label
		_, rest, _, _  = thumbColors(true)
		thumb, _, _, _ = thumbColors(true)
	)
	chatList := func(u *ui) *gtk.ScrolledWindow {
		return findScrolled(u.sidebar.Root, func(sw *gtk.ScrolledWindow) bool { return sw.HasCSSClass("chat-list-scroll") })
	}
	runUISteps(t, newM5(t), Options{Theme: "dark"}, steps(
		stepLoaded,
		uiStep{"open new chat", func(u *ui) bool {
			u.sidebar.newChat.Popover().SetAutohide(false) // no input serial for a grab
			u.sidebar.newChat.Popup()
			return true
		}},
		uiStep{"contacts listed", func(u *ui) bool {
			list = findScrolled(u.sidebar.newChat.Popover(), func(sw *gtk.ScrolledWindow) bool {
				return sw.VAdjustment().Upper() > sw.VAdjustment().PageSize()
			})
			if list == nil {
				return false
			}
			var err error
			if drive, err = driveScrolled(list); err != nil {
				failf("%v", err)
			}
			return true
		}},
		uiStep{"frames", f1.done},
		uiStep{"scroll", func(u *ui) bool { drive.scroll(0, 1); return true }},
		uiStep{"scroll bar shown", func(u *ui) bool {
			u.window.QueueDraw()
			return list.VScrollbar().(*gtk.Scrollbar).Opacity() > 0.999
		}},
		uiStep{"frames", f2.done},
		uiStep{"the thumb is there", func(u *ui) bool {
			bar := list.VScrollbar().(*gtk.Scrollbar)
			slider := sliderOf(bar)
			if slider == nil {
				failf("the popover list's scroll bar has no slider")
				return true
			}
			if bar.HasCSSClass("hovering") {
				return true // the pointer rests on it: wider, checked in TestScrollbarLook
			}
			if w := slider.Width(); w != thumbThin {
				failf("the popover list's thumb is %d px wide, want %d", w, thumbThin)
			}
			// The same bar as the chat list's.
			other := chatList(u).VScrollbar()
			for _, o := range []gtk.Orientation{gtk.OrientationHorizontal, gtk.OrientationVertical} {
				if a, b := minOf(bar, o, -1), minOf(other, o, -1); a != b {
					failf("the popover list's scroll bar is at least %d px (orientation %v), the chat list's %d", a, o, b)
				}
			}
			img, err := paintedImage(bar, filepath.Join(tmp, "bar.png"))
			if err != nil {
				failf("%v", err)
				return true
			}
			b, _ := slider.ComputeBounds(bar)
			mid := img.NRGBAAt(int(b.X()+b.Width()/2), int(b.Y()+b.Height()/2))
			want := color.NRGBA{thumb.R, thumb.G, thumb.B, uint8(math.Round(rest * 255))}
			if !near8(mid.R, want.R, 3) || !near8(mid.G, want.G, 3) || !near8(mid.B, want.B, 3) || !near8(mid.A, want.A, 4) {
				failf("the popover list's thumb is %v, want %v", mid, want)
			}
			return true
		}},
		uiStep{"a one-item menu and a short list", func(u *ui) bool {
			u.sidebar.newChat.Popdown()
			m := gio.NewMenu()
			m.Append("One item", "app.none")
			menu = gtk.NewPopoverMenuFromModel(m)
			menu.AddCSSClass("chat-menu")
			menu.SetAutohide(false)
			menu.SetParent(u.sidebar.headerMenu)
			menu.Popup()
			// As the list of a status's viewers (status_owner.go).
			short = gtk.NewPopover()
			short.AddCSSClass("chat-menu")
			short.SetAutohide(false)
			sw := gtk.NewScrolledWindow()
			sw.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
			sw.SetPropagateNaturalHeight(true)
			sw.SetMaxContentHeight(320)
			shortLabel = gtk.NewLabel("No views yet")
			sw.SetChild(shortLabel)
			short.SetChild(sw)
			short.SetParent(u.sidebar.newChat)
			short.Popup()
			return true
		}},
		uiStep{"popovers shown", func(u *ui) bool { return menu.Mapped() && short.Mapped() }},
		uiStep{"frames", f3.done},
		uiStep{"as tall as their content", func(u *ui) bool {
			msw := findScrolled(menu, func(*gtk.ScrolledWindow) bool { return true })
			if msw == nil {
				failf("the menu has no scrolled window")
			} else if _, nat, _, _ := gtk.BaseWidget(msw.Child()).Measure(gtk.OrientationVertical, -1); msw.Height() != nat || nat >= barMinimum {
				failf("the one-item menu is %d px tall for an item of %d px (under %d: the scroll bar's minimum would show)", msw.Height(), nat, barMinimum)
			}
			ssw := gtk.BaseWidget(short.Child())
			if _, nat, _, _ := shortLabel.Measure(gtk.OrientationVertical, -1); ssw.Height() != nat || nat >= barMinimum {
				failf("the short list is %d px tall for a line of %d px", ssw.Height(), nat)
			}
			menu.Popdown()
			short.Popdown()
			menu.Unparent()
			short.Unparent()
			return true
		}},
	)...)
}
