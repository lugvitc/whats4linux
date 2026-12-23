// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"path/filepath"
	"slices"
	"sort"
	"testing"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// Helpers of the tests that measure the sidebar tabs: what the widgets
// were allocated (tabheaders, tabrows) and what they painted (sbContrast).

// m5WithCalls is the fake m5 scenario plus a call log (the fake backend
// has none), so the Calls tab shows a favourite and recent calls.
type m5WithCalls struct{ *fake.Backend }

func newM5WithCalls(t *testing.T) m5WithCalls { return m5WithCalls{newM5(t)} }

func (b m5WithCalls) CallHistory(string, int) ([]model.CallRecord, error) {
	now := time.Now()
	call := func(id, dir, state, jid string, ago time.Duration) model.CallRecord {
		return model.CallRecord{ID: id, Direction: dir, State: state, ChatJID: jid, StartedAt: now.Add(-ago), EndedAt: now.Add(-ago + time.Minute)}
	}
	return []model.CallRecord{
		call("c1", "incoming", "missed", fake.M5ContactID, time.Minute),
		call("c2", "outgoing", "ended", fake.M5BlockedID, 50*time.Hour),
		call("c3", "incoming", "ended", fake.M5ContactID, 500*time.Hour),
	}, nil
}
func (b m5WithCalls) CallFavorites() ([]string, error)   { return []string{fake.M5ContactID}, nil }
func (b m5WithCalls) SetCallFavorite(string, bool) error { return nil }
func (b m5WithCalls) DeleteCalls([]string, bool) error   { return nil }

// sbRect is a widget's allocation in another widget's coordinates, in
// whole logical pixels.
type sbRect struct{ x, y, w, h int }

func (r sbRect) right() int  { return r.x + r.w }
func (r sbRect) bottom() int { return r.y + r.h }

// sbRectIn is w's bounds in rel's coordinates (ok = both are laid out).
func sbRectIn(w, rel gtk.Widgetter) (sbRect, bool) {
	b, ok := gtk.BaseWidget(w).ComputeBounds(rel)
	if !ok {
		return sbRect{}, false
	}
	r := sbRect{int(math.Round(float64(b.X()))), int(math.Round(float64(b.Y()))), int(math.Round(float64(b.Width()))), int(math.Round(float64(b.Height())))}
	return r, r.w > 0 && r.h > 0
}

func sbShown(w *gtk.Widget) bool { return w != nil && w.Visible() && w.ChildVisible() && w.Mapped() }

// sbWidgets is every widget under root that is on screen and matches,
// depth first (root included).
func sbWidgets(root gtk.Widgetter, match func(w *gtk.Widget) bool) []*gtk.Widget {
	var out []*gtk.Widget
	var walk func(w *gtk.Widget)
	walk = func(w *gtk.Widget) {
		if !sbShown(w) {
			return
		}
		if match(w) {
			out = append(out, w)
		}
		for c := w.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			walk(gtk.BaseWidget(c))
		}
	}
	if root != nil {
		walk(gtk.BaseWidget(root))
	}
	return out
}

func sbTypeName(w *gtk.Widget) string { return coreglib.InternObject(w).TypeFromInstance().Name() }

// sbWithClass matches widgets that have one of classes.
func sbWithClass(classes ...string) func(*gtk.Widget) bool {
	return func(w *gtk.Widget) bool {
		for _, c := range classes {
			if w.HasCSSClass(c) {
				return true
			}
		}
		return false
	}
}

// sbOfType matches widgets whose GType name is one of names.
func sbOfType(names ...string) func(*gtk.Widget) bool {
	return func(w *gtk.Widget) bool {
		n := sbTypeName(w)
		for _, want := range names {
			if n == want {
				return true
			}
		}
		return false
	}
}

func sbFirst(root gtk.Widgetter, match func(*gtk.Widget) bool) *gtk.Widget {
	if ws := sbWidgets(root, match); len(ws) > 0 {
		return ws[0]
	}
	return nil
}

// sbSide is the sidebar column (header, search and tab pages, without
// the rail): the tests measure in its coordinates.
func sbSide(u *ui) *gtk.Widget { return sbFirst(u.sidebar.Root, sbWithClass("sidebar")) }

// sbLabel is the on-screen label under root that reads text.
func sbLabel(root gtk.Widgetter, text string) *gtk.Widget {
	return sbFirst(root, func(w *gtk.Widget) bool {
		l, ok := w.Cast().(*gtk.Label)
		return ok && l.Text() == text
	})
}

// sbFont is the font w resolved from the CSS: weight and size (Pango
// units; absolute reports device units, as CSS px sizes are).
func sbFont(w *gtk.Widget) string {
	d := w.PangoContext().FontDescription()
	return fmt.Sprintf("weight %d size %d abs %v", d.Weight(), d.Size(), d.SizeIsAbsolute())
}

// sbColour is the CSS foreground colour of w.
func sbColour(w *gtk.Widget) color.NRGBA {
	c := w.Color()
	u := func(f float32) uint8 { return uint8(math.Round(float64(f) * 255)) }
	return color.NRGBA{u(c.Red()), u(c.Green()), u(c.Blue()), u(c.Alpha())}
}

func sbHex(c color.NRGBA) string { return fmt.Sprintf("#%02X%02X%02X", c.R, c.G, c.B) }

// sbStepPainted waits until the window painted n more frames: the layout
// and styles of the step before are then what the widgets report.
func sbStepPainted(n int) uiStep {
	frames, hooked := 0, false
	return uiStep{"frames painted", func(u *ui) bool {
		fc := gdk.BaseFrameClock(u.window.FrameClock())
		if !hooked {
			hooked = true
			var sig coreglib.SignalHandle
			sig = fc.ConnectAfterPaint(func() {
				if frames++; frames >= n {
					fc.HandlerDisconnect(sig)
				}
			})
		}
		if frames >= n {
			return true
		}
		u.window.QueueDraw()
		return false
	}}
}

// sbIgnorePointer makes everything under root deaf to the pointer and
// drops the hover state it already has. The compositor's pointer rests
// somewhere over the test window: the widget under it would be painted in
// its hover colours, and GTK picks the widget under a resting pointer
// again whenever the layout changes (a tab switch puts the next tab's
// button under it). The tests read the resting look.
func sbIgnorePointer(root gtk.Widgetter) {
	if root == nil {
		return
	}
	gtk.BaseWidget(root).SetCanTarget(false)
	var walk func(w *gtk.Widget)
	walk = func(w *gtk.Widget) {
		w.UnsetStateFlags(gtk.StateFlagPrelight | gtk.StateFlagActive)
		for c := w.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			walk(gtk.BaseWidget(c))
		}
	}
	walk(gtk.BaseWidget(root))
}

// sbStepNoPointer is sbIgnorePointer for the main window of a UI test:
// the first step after the chats are loaded.
var sbStepNoPointer = uiStep{"ignore the pointer", func(u *ui) bool {
	sbIgnorePointer(u.window.Child())
	return true
}}

// sbTour visits the five tabs and a community's page, runs measure(name)
// on each and ends on Chats.
func sbTour(measure func(name string) []uiStep) []uiStep {
	return steps(
		measure("chats"),
		stepTab(callsTabID),
		uiStep{"calls listed", func(u *ui) bool { c := visibleCalls(u.c.host()); return c != nil && len(c.recent) > 0 }},
		measure("calls"),
		stepTab(statusTabID),
		uiStep{"status listed", func(u *ui) bool { return len(statusTabIn(u).groups) > 0 }},
		measure("status"),
		stepTab(channelsTabID),
		measure("channels"),
		stepTab(communitiesTabID),
		patient(stepCommState(tabStateList), 2),
		uiStep{"community previews", func(u *ui) bool {
			tab := commTab(u)
			return len(tab.order) > 0 && len(tab.order[0].previews) >= 2
		}},
		measure("communities"),
		uiStep{"open the community", func(u *ui) bool {
			tab := commTab(u)
			tab.open(tab.order[0].c)
			return tab.home != nil
		}},
		uiStep{"community groups", func(u *ui) bool { return len(commTab(u).home.groupRows()) >= 3 }},
		measure("community home"),
		stepTab(tabChats),
	)
}

// sbStepScale sets the UI scale (Settings > Font size) with the Chats tab
// shown and waits until the widgets were restyled for it.
func sbStepScale(percent int) []uiStep {
	minHeight := func(u *ui) int {
		m, _, _, _ := u.sidebar.header.Measure(gtk.OrientationVertical, -1)
		return m
	}
	before, same := 0, false
	return []uiStep{
		{fmt.Sprintf("scale %d%%", percent), func(u *ui) bool {
			if same = uiScalePercent == percent; !same {
				before = minHeight(u)
				applyFontScale(u.c.Host(), percent)
			}
			return true
		}},
		{fmt.Sprintf("restyled for %d%%", percent), func(u *ui) bool {
			u.window.QueueDraw()
			return same || minHeight(u) != before
		}},
	}
}

// sbOff reports whether a and b differ by more than tol.
func sbOff(a, b, tol int) bool { return a-b > tol || b-a > tol }

// sbPainted renders w as last painted (its own CSS box and children).
func sbPainted(w gtk.Widgetter, dir, name string) (image.Image, error) {
	bw := gtk.BaseWidget(w)
	path := filepath.Join(dir, name+".png")
	if err := saveWidgetPNG(w, bw.Width(), bw.Height(), path); err != nil {
		return nil, err
	}
	return readPNG(path)
}

func sbPixel(img image.Image, x, y int) color.NRGBA {
	b := img.Bounds()
	return color.NRGBAModel.Convert(img.At(b.Min.X+x, b.Min.Y+y)).(color.NRGBA)
}

// sbNear reports whether a and b differ by at most tol per channel.
func sbNear(a, b color.NRGBA, tol int) bool {
	d := func(x, y uint8) bool { return int(x)-int(y) <= tol && int(y)-int(x) <= tol }
	return d(a.R, b.R) && d(a.G, b.G) && d(a.B, b.B)
}

// sbLuminance is the WCAG 2 relative sbLuminance of an opaque colour.
func sbLuminance(c color.NRGBA) float64 {
	lin := func(v uint8) float64 {
		s := float64(v) / 255
		if s <= 0.03928 {
			return s / 12.92
		}
		return math.Pow((s+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(c.R) + 0.7152*lin(c.G) + 0.0722*lin(c.B)
}

// sbContrast is the WCAG 2 sbContrast ratio of two opaque colours.
func sbContrast(a, b color.NRGBA) float64 {
	la, lb := sbLuminance(a), sbLuminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// sbPaintedContrast measures what a text or icon in area r of img looks
// like: the background is the colour most pixels of the area have, the
// foreground the pixel that contrasts most with it (the core of a glyph
// stroke; anti-aliased edge pixels lie between the two).
func sbPaintedContrast(img image.Image, r sbRect) (fg, bg color.NRGBA, ratio float64) {
	count := map[color.NRGBA]int{}
	b := img.Bounds()
	in := func(x, y int) bool { return x >= 0 && y >= 0 && x < b.Dx() && y < b.Dy() }
	for y := r.y; y < r.bottom(); y++ {
		for x := r.x; x < r.right(); x++ {
			if in(x, y) {
				count[sbPixel(img, x, y)]++
			}
		}
	}
	best := 0
	for c, n := range count {
		if n > best || n == best && sbLuminance(c) > sbLuminance(bg) {
			bg, best = c, n
		}
	}
	fg, ratio = bg, 1
	for c := range count {
		if k := sbContrast(c, bg); k > ratio {
			fg, ratio = c, k
		}
	}
	return fg, bg, ratio
}

// sbCrispText turns font anti-aliasing off for the test: every pixel of a
// glyph is then the text's colour as painted (with its opacity), where an
// anti-aliased thin stroke may have no fully covered pixel at all and
// would read as a lighter colour, depending on the text and on where it
// falls on the pixel grid. Call it after testUI.
func sbCrispText(t *testing.T) {
	t.Helper()
	settings := gtk.SettingsGetDefault()
	rendering, antialias := settings.ObjectProperty("gtk-font-rendering"), settings.ObjectProperty("gtk-xft-antialias")
	settings.SetObjectProperty("gtk-font-rendering", gtk.FontRenderingManual) // "automatic" ignores the next setting
	settings.SetObjectProperty("gtk-xft-antialias", 0)
	t.Cleanup(func() {
		settings.SetObjectProperty("gtk-xft-antialias", antialias)
		settings.SetObjectProperty("gtk-font-rendering", rendering)
	})
}

// sbReading is the contrast one text or icon was painted with.
type sbReading struct {
	what   string
	fg, bg color.NRGBA
	ratio  float64
	want   float64 // WCAG: 4.5 for body-size text, 3 for large text and icons
}

// sbRenderGap is the least time between two renders of a polled step.
// Rendering a window takes longer than the 20 ms poll interval, and a
// poll timer that is always due starves the frame clock: a fade that is
// still running then stops where it is and looks finished. In the gap
// the step returns at once and the frames run.
const sbRenderGap = 120 * time.Millisecond

// sbQuiet reports whether no page of the window is cross-fading (login
// to the main page, one content pane to the next).
func sbQuiet(u *ui) bool { return !u.pages.TransitionRunning() && !u.content.TransitionRunning() }

// sbReadings collects readings from frames of the window. A step takes a
// frame (shoot), reads from it and ends with settled: it is polled until
// two frames in a row, sbRenderGap apart, gave the same readings, so
// nothing is measured in the middle of a fade or a transition.
type sbReadings struct {
	dir   string
	run   string
	frame image.Image
	list  []sbReading
	n     int
	mark  int         // where this frame's readings start in list
	prev  []sbReading // the readings of the frame before
	shot  time.Time   // when the last frame was rendered
}

// shoot renders the window as painted; the readings that follow are taken
// from this frame. It reports false while a page is cross-fading and
// during the gap after the frame before.
func (r *sbReadings) shoot(u *ui) bool {
	r.mark = len(r.list)
	if !sbQuiet(u) || time.Since(r.shot) < sbRenderGap {
		return false
	}
	r.n++
	img, err := sbPainted(u.window, r.dir, fmt.Sprintf("%s-%d", r.run, r.n))
	r.shot = time.Now()
	if err != nil {
		return false
	}
	r.frame = img
	return true
}

// settled keeps this frame's readings if the frame before gave the same,
// and drops them otherwise (the step is polled again).
func (r *sbReadings) settled() bool {
	now := r.list[r.mark:]
	if len(now) > 0 && slices.Equal(now, r.prev) {
		r.prev = nil
		return true
	}
	r.prev = slices.Clone(now)
	r.list = r.list[:r.mark]
	return false
}

// sbInside reports whether w lies wholly inside clip (rows scrolled out
// of a list stay mapped, under whatever is next to the list).
func sbInside(u *ui, w, clip gtk.Widgetter) bool {
	if w == nil || clip == nil {
		return false
	}
	a, ok1 := sbRectIn(w, u.window)
	b, ok2 := sbRectIn(clip, u.window)
	return ok1 && ok2 && a.x >= b.x && a.y >= b.y && a.right() <= b.right() && a.bottom() <= b.bottom()
}

// read measures w in the last frame. core samples only the middle of w
// (a digit in a round badge: the corners belong to what is behind it);
// width > 0 samples only the first width pixels (the plain-text start of
// a preview that may end in an emoji).
func (r *sbReadings) read(u *ui, what string, w gtk.Widgetter, want float64, core bool, width int) {
	if w == nil || r.frame == nil {
		failf("%s: %s is not on screen", r.run, what)
		return
	}
	box, ok := sbRectIn(w, u.window)
	if !ok {
		failf("%s: %s is not laid out", r.run, what)
		return
	}
	if core {
		box = sbRect{box.x + box.w/4, box.y + box.h/5, box.w - 2*(box.w/4), box.h - 2*(box.h/5)}
	}
	if width > 0 && box.w > width {
		box.w = width
	}
	fg, bg, ratio := sbPaintedContrast(r.frame, box)
	r.list = append(r.list, sbReading{what, fg, bg, ratio, want})
}

// report logs every reading and fails the ones below their minimum.
func (r *sbReadings) report(t *testing.T) {
	t.Helper()
	sort.SliceStable(r.list, func(i, j int) bool { return r.list[i].what < r.list[j].what })
	for _, m := range r.list {
		t.Logf("%s: %s: %s on %s = %.2f:1 (minimum %.1f:1)", r.run, m.what, sbHex(m.fg), sbHex(m.bg), m.ratio, m.want)
		if m.ratio < m.want {
			t.Errorf("%s: %s is %s on %s = %.2f:1, want at least %.1f:1", r.run, m.what, sbHex(m.fg), sbHex(m.bg), m.ratio, m.want)
		}
	}
}
