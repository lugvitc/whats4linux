// GTK display tests of the Go-sized widgets that follow the UI scale (see
// sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// setTestUIScale changes the UI scale the way applyFontScale does for its
// Go-sized widgets (testUI restores the percent after the test).
func setTestUIScale(percent int) {
	uiScalePercent = percent
	rescaleWidgets(percent)
}

// iconSides lists the content sizes of the drawn icons in box, in order.
func iconSides(t *testing.T, box *gtk.Box) []int {
	t.Helper()
	var out []int
	for c := box.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		da, ok := c.(*gtk.DrawingArea)
		if !ok {
			t.Fatalf("child is a %T", c)
		}
		if da.ContentWidth() != da.ContentHeight() {
			t.Fatalf("icon %dx%d is not square", da.ContentWidth(), da.ContentHeight())
		}
		out = append(out, da.ContentWidth())
	}
	return out
}

// TestDrawnIconsFollowUIScale: icons shown in a window follow every scale
// change, also once Go holds none of their wrappers (the usual case: a
// widget tree keeps its icons, the code that built it does not), and get
// their exact size back at 100%.
func TestDrawnIconsFollowUIScale(t *testing.T) {
	testUI(t)
	box := gtk.NewBox(gtk.OrientationHorizontal, 0)
	win := showInWindow(t, box)
	defer win.Destroy()
	bases := []int{14, 16, 18, 20, 24, 26, 120}
	func() {
		for _, size := range bases {
			box.Append(newIcon(iconPin, size, "probe"))
		}
	}()
	if got := iconSides(t, box); !slices.Equal(got, bases) {
		t.Fatalf("icons at 100%%: %v, want %v", got, bases)
	}
	for range 6 { // the wrappers go; the widgets stay in the window
		runtime.GC()
		pumpFor(20 * time.Millisecond)
	}
	for _, step := range []struct {
		percent int
		want    []int
	}{
		{150, []int{21, 24, 27, 30, 36, 39, 180}},
		{80, []int{11, 13, 14, 16, 19, 21, 96}},
		{130, []int{18, 21, 23, 26, 31, 34, 156}},
		{100, bases},
	} {
		setTestUIScale(step.percent)
		if got := iconSides(t, box); !slices.Equal(got, step.want) {
			t.Fatalf("icons at %d%%: %v, want %v", step.percent, got, step.want)
		}
	}
	// An icon made at another scale starts at it and comes back to its
	// base size.
	setTestUIScale(150)
	late := newIcon(iconPin, 24, "")
	if late.ContentWidth() != 36 || late.ContentHeight() != 36 {
		t.Fatalf("icon made at 150%%: %dx%d, want 36x36", late.ContentWidth(), late.ContentHeight())
	}
	setTestUIScale(100)
	if late.ContentWidth() != 24 || late.ContentHeight() != 24 {
		t.Fatalf("that icon back at 100%%: %dx%d, want 24x24", late.ContentWidth(), late.ContentHeight())
	}
}

// TestManyDrawnIconsFollowUIScale: every icon follows the scale however
// many there are. A session makes thousands (a few per chat row and message
// row); a registry that stops taking icons at some count leaves the later
// ones at their old size next to scaled text.
func TestManyDrawnIconsFollowUIScale(t *testing.T) {
	testUI(t)
	const n = 6000
	icons := make([]*gtk.DrawingArea, n)
	for i := range icons {
		icons[i] = newIcon(iconPin, 20, "")
	}
	for _, step := range [][2]int{{150, 30}, {100, 20}} {
		setTestUIScale(step[0])
		for i, ic := range icons {
			if ic.ContentWidth() != step[1] || ic.ContentHeight() != step[1] {
				t.Fatalf("icon %d of %d at %d%%: %dx%d, want %d", i, n, step[0], ic.ContentWidth(), ic.ContentHeight(), step[1])
			}
		}
	}
}

// liveUIScalers counts the registry entries whose scaler still lives.
func liveUIScalers() int {
	n := 0
	for _, wp := range uiScalers {
		if wp.Value() != nil {
			n++
		}
	}
	return n
}

// captureLog collects what the standard logger (gotk4's too) prints until
// the returned func is called, which returns it.
func captureLog(t *testing.T) (stop func() string) {
	t.Helper()
	var buf bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&buf)
	restore := func() { log.SetOutput(prev) }
	t.Cleanup(restore)
	return func() string {
		restore()
		return buf.String()
	}
}

// TestScaledWidgetsReleased: following the UI scale keeps no widget alive.
// Icons and avatars that leave the window for good are finalized (their Go
// side with them) and their registry entries go, without a scale change
// having to come by. Rows are made and dropped by the thousand in a
// session, so anything kept here would grow with it.
func TestScaledWidgetsReleased(t *testing.T) {
	testUI(t)
	c := mediaContext(&stubBackend{})
	c.Ctx = context.Background()
	box := gtk.NewBox(gtk.OrientationVertical, 0)
	win := showInWindow(t, box)
	defer win.Destroy()

	sweepUIScalers()
	before := liveUIScalers()
	const n = 40
	var icons, avatars atomic.Int32
	widgets := 0
	func() {
		var rows []*gtk.Box
		for i := range n {
			row := gtk.NewBox(gtk.OrientationHorizontal, 0)
			icon := newIcon(iconPin, 16, "")
			watchFinalize(icon, &icons)
			row.Append(icon)
			a := NewAvatar(c, "", fmt.Sprint("Name ", i), 40)
			s := newSenderAvatar(c)
			q := newRoundGroupAvatar(c.host(), "", "G", 48)
			for _, w := range []gtk.Widgetter{a.Root, s.root, q.root} {
				widgets += watchTree(w, &avatars)
				row.Append(w)
			}
			box.Append(row)
			rows = append(rows, row)
		}
		iterate(func() bool { return rows[n-1].Mapped() })
		if got := liveUIScalers() - before; got < 4*n {
			t.Fatalf("%d scalers for %d icons and %d avatars", got, n, 3*n)
		}
		for _, row := range rows {
			box.Remove(row)
			releaseGoHandlers(row) // what a list factory's teardown does
		}
	}()
	collectGarbage(func() bool { return icons.Load() == n && int(avatars.Load()) == widgets })
	t.Logf("%d/%d icons and %d/%d avatar widgets finalized", icons.Load(), n, avatars.Load(), widgets)
	if icons.Load() < n-1 {
		t.Errorf("dropped icons leak: %d/%d finalized", icons.Load(), n)
	}
	if got := int(avatars.Load()); got < widgets*95/100 {
		t.Errorf("dropped avatars leak: %d/%d widgets finalized", got, widgets)
	}
	if got := liveUIScalers() - before; got > 4 {
		t.Errorf("%d scalers of dropped widgets still live", got)
	}
}

// TestDroppedIconsReleasedWithoutTeardown: an icon whose tree is dropped
// without releaseGoHandlers (a dialog, a popover's content) is finalized
// too: its scaler captures only the icon itself. Nothing of it is connected
// to the icon, so gotk4 has no handler to look up in vain (and warn about)
// when it finalizes the icon.
func TestDroppedIconsReleasedWithoutTeardown(t *testing.T) {
	testUI(t)
	box := gtk.NewBox(gtk.OrientationVertical, 0)
	win := showInWindow(t, box)
	defer win.Destroy()
	const n = 40
	var finalized atomic.Int32
	logged := captureLog(t)
	func() {
		for i := range n {
			icon := newIcon(iconPin, 16, "")
			watchFinalize(icon, &finalized)
			if i%2 == 0 { // half of them were shown first
				box.Append(icon)
			}
		}
		pumpFor(50 * time.Millisecond)
		for c := box.FirstChild(); c != nil; c = box.FirstChild() {
			box.Remove(c)
		}
	}()
	collectGarbage(func() bool { return finalized.Load() == n })
	if out := logged(); strings.Contains(out, "gotk4: warning") {
		t.Errorf("gotk4 warned while the icons were finalized:\n%s", out)
	}
	if finalized.Load() < n-1 {
		t.Fatalf("dropped icons leak: %d/%d finalized", finalized.Load(), n)
	}
}

// TestUIScalerRegistryStaysBounded: the registry does not grow with the
// number of widgets ever made. Dead entries go as new ones come, not only
// on a scale change (which may never happen in a session).
func TestUIScalerRegistryStaysBounded(t *testing.T) {
	testUI(t)
	c := mediaContext(&stubBackend{})
	c.Ctx = context.Background()
	sweepUIScalers()
	live := liveUIScalers()
	const rounds, perRound = 24, 500
	for range rounds {
		func() {
			for i := range perRound {
				if i%2 == 0 {
					newIcon(iconPin, 16, "")
					continue
				}
				a := NewAvatar(c, "", "A", 40)
				releaseGoHandlers(a.Root) // a row's teardown
			}
		}()
		runtime.GC()
		pumpFor(10 * time.Millisecond)
	}
	// At most twice the live scalers (or the minimum) plus what was made
	// since the last sweep; far below the 12000 made.
	if limit := max(uiScalersMinSweep, 2*(live+perRound)) + 2*perRound; len(uiScalers) > limit {
		t.Fatalf("%d registry entries after %d dropped widgets (limit %d, %d live before)", len(uiScalers), rounds*perRound, limit, live)
	}
	sweepUIScalers()
	if got := liveUIScalers(); len(uiScalers) != got {
		t.Fatalf("a sweep left %d entries for %d live scalers", len(uiScalers), got)
	}
}

// TestRescaleWidgetsDuringPass: a scaler may make widgets that follow the
// scale while a pass runs (and so grow, or sweep, the registry under it).
// Such a widget starts at the new scale and follows the next ones; no
// scaler is lost or run twice.
func TestRescaleWidgetsDuringPass(t *testing.T) {
	testUI(t)
	var got []string
	record := func(name string) func(int) {
		return func(percent int) { got = append(got, fmt.Sprint(name, percent)) }
	}
	first, second := gtk.NewBox(gtk.OrientationVertical, 0), gtk.NewBox(gtk.OrientationVertical, 0)
	var late []*gtk.Box
	followUIScale(first, func(percent int) {
		record("first")(percent)
		if percent == 120 && late == nil {
			// More than a sweep's worth, to sweep the registry mid-pass.
			for i := range 2 * uiScalersMinSweep {
				b := gtk.NewBox(gtk.OrientationVertical, 0)
				late = append(late, b)
				if i == 0 {
					followUIScale(b, record("late"))
				} else {
					followUIScale(b, func(int) {})
				}
			}
		}
	})
	followUIScale(second, record("second"))
	if want := []string{"first100", "second100"}; !slices.Equal(got, want) {
		t.Fatalf("at registration: %v, want %v", got, want)
	}
	got = nil
	setTestUIScale(120)
	if want := []string{"first120", "late120", "second120"}; !slices.Equal(got, want) {
		t.Fatalf("pass at 120%%: %v, want %v", got, want)
	}
	got = nil
	setTestUIScale(140)
	slices.Sort(got)
	if want := []string{"first140", "late140", "second140"}; !slices.Equal(got, want) {
		t.Fatalf("pass at 140%%: %v, want %v", got, want)
	}
	runtime.KeepAlive(first)
	runtime.KeepAlive(second)
	runtime.KeepAlive(late)
}

// TestAvatarsFollowUIScale: the three avatar widgets keep their constructor
// sizes at 100% (the default look), grow and shrink with the UI scale with
// their corner radius and glyph in proportion, and get their exact sizes
// back at 100%.
func TestAvatarsFollowUIScale(t *testing.T) {
	testUI(t)
	c := mediaContext(&stubBackend{})
	c.Ctx = context.Background()
	a := NewAvatar(c, "", "Aarav Mehta", 40)
	s := newSizedSenderAvatar(c, 28)
	q := newShapedAvatar(c.host(), "", "Group", 48, 12, iconPin, 24)
	box := gtk.NewBox(gtk.OrientationHorizontal, 0)
	box.Append(a.Root)
	box.Append(s.root)
	box.Append(q.root)
	win := showInWindow(t, box)
	defer win.Destroy()

	request := func(w gtk.Widgetter) int {
		width, height := gtk.BaseWidget(w).SizeRequest()
		if width != height {
			t.Fatalf("size request %dx%d is not square", width, height)
		}
		return width
	}
	check := func(percent, avatar, sender, square int, radius, glyph float64) {
		t.Helper()
		setTestUIScale(percent)
		if got := request(a.box); got != avatar || a.initials.ContentWidth() != avatar || a.initials.ContentHeight() != avatar || a.size != avatar {
			t.Errorf("%d%%: avatar request %d, initials %dx%d, size %d; want %d", percent, got, a.initials.ContentWidth(), a.initials.ContentHeight(), a.size, avatar)
		}
		if got := request(s.root); got != sender || s.size != sender || s.initials.ContentWidth() != sender || s.initials.ContentHeight() != sender {
			t.Errorf("%d%%: sender avatar request %d, size %d, initials %dx%d; want %d", percent, got, s.size, s.initials.ContentWidth(), s.initials.ContentHeight(), sender)
		}
		if got := request(q.root); got != square || q.bg.ContentWidth() != square || q.bg.ContentHeight() != square || q.size != square {
			t.Errorf("%d%%: square avatar request %d, background %dx%d, size %d; want %d", percent, got, q.bg.ContentWidth(), q.bg.ContentHeight(), q.size, square)
		}
		if q.radius != radius || q.glyphSize != glyph {
			t.Errorf("%d%%: square avatar radius %v, glyph %v; want %v and %v", percent, q.radius, q.glyphSize, radius, glyph)
		}
	}
	check(100, 40, 28, 48, 12, 24)
	check(150, 60, 42, 72, 18, 36)
	check(200, 80, 56, 96, 24, 48)
	check(80, 32, 22, 38, 12*38.0/48, 24*38.0/48)
	check(100, 40, 28, 48, 12, 24)
	iterate(func() bool { return a.box.Width() == 40 && s.root.Width() == 28 && q.root.Width() == 48 })
	if a.box.Width() != 40 || a.box.Height() != 40 || s.root.Width() != 28 || q.root.Width() != 48 {
		t.Fatalf("allocated at 100%%: avatar %dx%d, sender %d, square %d", a.box.Width(), a.box.Height(), s.root.Width(), q.root.Width())
	}
	// Avatars made at another scale start at it.
	setTestUIScale(150)
	if b := NewAvatar(c, "", "B", 40); request(b.box) != 60 || b.base != 40 {
		t.Fatalf("avatar made at 150%%: request %d, base %d", request(b.box), b.base)
	}
}
