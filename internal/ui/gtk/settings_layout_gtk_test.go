// GTK display tests of the Settings page's layout at window sizes from
// the minimum up (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// settingsLayoutMin is the W4L_TEST_WINDOW value for "as small as the
// window gets": a fixed-size window is never smaller than its minimum.
const settingsLayoutMin = "1x1"

// settingsLayoutState is one screen of the Settings page to look at.
type settingsLayoutState struct {
	name string
	show func(u *ui, p *settingsPage)
}

// settingsLayoutStates are the empty pane, every registered screen, the
// nested Security screen and the colour editor with each component.
func settingsLayoutStates() []settingsLayoutState {
	out := []settingsLayoutState{{"no screen", func(*ui, *settingsPage) {}}}
	for _, s := range settingsScreens.specs {
		out = append(out, settingsLayoutState{s.ID, func(_ *ui, p *settingsPage) { p.Select(s.ID) }})
	}
	out = append(out, settingsLayoutState{"account > security", func(_ *ui, p *settingsPage) {
		p.Select("account")
		p.push(settingsSecurityTitle(), newSettingsSecurity(p.ctx()))
	}})
	for _, g := range themeSelGroups() {
		out = append(out, settingsLayoutState{"advanced, colours of " + g, func(u *ui, p *settingsPage) {
			p.Select(advancedScreenID)
			if s := openThemeSelector(u.c.host()); s == nil || !s.Select(g) {
				failf("the colour editor did not take %q", g)
			}
		}})
	}
	return out
}

// settingsLayoutRun opens Settings in a window of size at the UI scale
// and runs check in every state once it is laid out.
func settingsLayoutRun(t *testing.T, size string, scale int, check func(u *ui, p *settingsPage, state string)) {
	t.Setenv("W4L_TEST_WINDOW", size)
	advTestIsolate(t, "")
	b := newAdvTestBackend("")
	b.cur.FontScale = scale
	all := steps(
		stepLoaded,
		uiStep{"scale applied", func(u *ui) bool { return uiScalePercent == scale }},
		uiStep{"open settings", func(u *ui) bool { openSettings(u.c.host()); return true }},
		uiStep{"page slid in", func(u *ui) bool { return !u.fullPages.layer.TransitionRunning() }},
	)
	for _, st := range settingsLayoutStates() {
		all = append(all,
			uiStep{"show " + st.name, func(u *ui) bool { st.show(u, setTestPage(u)); return true }},
			stepFrames(3),
			uiStep{"settled " + st.name, func(u *ui) bool {
				p := setTestPage(u)
				return !p.content.TransitionRunning() && !u.fullPages.layer.TransitionRunning()
			}},
			stepFrames(2),
			uiStep{"check " + st.name, func(u *ui) bool { check(u, setTestPage(u), st.name); return true }},
		)
	}
	runUISteps(t, b, Options{}, all...)
}

// TestSettingsFitWindow: from the window's minimum size up, at 100 % and
// at 150 %, every Settings screen is inside the window or can be scrolled
// to, and no screen needs a sideways scroll: narrow screens reflow.
func TestSettingsFitWindow(t *testing.T) {
	for _, scale := range []int{100, 150} {
		for _, size := range []string{settingsLayoutMin, "800x600", "1280x800", "1920x1080"} {
			if scale == 150 && size == "800x600" {
				continue // narrower than the window gets at 150 % (857 px)
			}
			t.Run(fmt.Sprintf("%s at %d%%", size, scale), func(t *testing.T) {
				var problems []string
				win := ""
				settingsLayoutRun(t, size, scale, func(u *ui, p *settingsPage, state string) {
					win = fmt.Sprintf("%dx%d", u.window.Width(), u.window.Height())
					if size != settingsLayoutMin && win != size {
						problems = append(problems, fmt.Sprintf("%s: window is %s", state, win))
					}
					for _, w := range unreachable(u, p.page) {
						problems = append(problems, state+": cut off: "+w)
					}
					if a := p.page.HAdjustment(); scrollsSideways(p.page) {
						problems = append(problems, fmt.Sprintf("%s: scrolls sideways: needs %.0f px, has %.0f:\n    %s",
							state, a.Upper(), a.PageSize(), strings.Join(minChain(p.root, gtk.OrientationHorizontal), "\n    ")))
					}
					if state == "no screen" {
						return
					}
					// Every screen takes the room it gets, up to the same limit.
					screen := p.body.Parent()
					want := min(p.scroll.Width(), scaleSize(settingsContentMax, scale))
					if b, ok := boxIn(screen, p.scroll); !ok || int(b.w) != want || b.x != 0 {
						problems = append(problems, fmt.Sprintf("%s: the screen is at x %.0f, %.0f px wide in a %d px pane, want %d px from the start",
							state, b.x, b.w, p.scroll.Width(), want))
					}
				})
				t.Logf("window %s", win)
				for _, p := range problems {
					t.Error(p)
				}
			})
		}
	}
}

// TestSettingsContentMaxWidth: a Settings screen is as wide as in the
// default 1280 px window and no wider, so the rows of a maximized window
// are not stretched across it; the limit follows the UI scale.
func TestSettingsContentMaxWidth(t *testing.T) {
	for _, c := range []struct {
		size        string
		scale       int
		cardX, card int
	}{
		// The default window: unchanged, the card fills the pane (24 px around).
		{"1280x800", 100, settingsColumnWidth + 1 + 24, 1280 - settingsColumnWidth - 1 - 48},
		{"1920x1080", 100, settingsColumnWidth + 1 + 24, settingsContentMax - 48},
		{"1920x1080", 150, settingsColumnWidth + 1 + 36, settingsContentMax*3/2 - 72},
	} {
		t.Run(fmt.Sprintf("%s at %d%%", c.size, c.scale), func(t *testing.T) {
			var problems []string
			settingsLayoutRun(t, c.size, c.scale, func(u *ui, p *settingsPage, state string) {
				if state == "no screen" {
					return
				}
				b, ok := boxIn(p.body, u.window)
				if state == "privacy" {
					sb, visible := boxIn(p.scroll, u.window)
					if !p.drawer.active || !ok || !visible || int(sb.x) != 0 || int(sb.w) != settingsColumnWidth || b.right() > sb.right() {
						problems = append(problems, fmt.Sprintf("privacy should occupy the left column, got %+v", sb))
					}
					return
				}
				if !ok || int(b.x) != c.cardX || int(b.w) != c.card {
					problems = append(problems, fmt.Sprintf("%s: card at x %.0f, %.0f px wide, want x %d, %d px", state, b.x, b.w, c.cardX, c.card))
				}
				// The scrollbar stays at the window's edge.
				if sb, ok := boxIn(p.scroll, u.window); !ok || int(sb.right()) != u.window.Width() {
					problems = append(problems, fmt.Sprintf("%s: the pane ends at x %.0f in a %d px window", state, sb.right(), u.window.Width()))
				}
			})
			for _, p := range problems {
				t.Error(p)
			}
		})
	}
}

// layoutAt allocates w (shown in a window) width×height px and returns
// the boxes of kids inside it.
func layoutAt(t *testing.T, w gtk.Widgetter, width, height int, kids ...gtk.Widgetter) []box {
	t.Helper()
	r := gdk.NewRectangle(0, 0, width, height)
	gtk.BaseWidget(w).SizeAllocate(&r, -1)
	out := make([]box, len(kids))
	for i, k := range kids {
		b, ok := boxIn(k, w)
		if !ok && gtk.BaseWidget(k).ChildVisible() {
			t.Fatalf("child %d has no place", i)
		}
		out[i] = b
	}
	return out
}

// TestWidthClamp: the clamp's child fills the room up to the limit and
// stays at the start edge (the end edge in a right-to-left layout); the
// limit follows the UI scale and never cuts the child's minimum.
func TestWidthClamp(t *testing.T) {
	testUI(t)
	child := gtk.NewBox(gtk.OrientationVertical, 0)
	child.SetSizeRequest(40, 30)
	clamp := newWidthClamp(child, 300)
	showInWindow(t, clamp)
	place := func(width int) box { return layoutAt(t, clamp, width, 30, child)[0] }
	for _, c := range []struct {
		name         string
		width        int
		wantX, wantW float64
	}{
		{"narrower than the limit", 200, 0, 200},
		{"at the limit", 300, 0, 300},
		{"wider than the limit", 900, 0, 300},
	} {
		if b := place(c.width); b.x != c.wantX || b.w != c.wantW {
			t.Errorf("%s: child at x %.0f, %.0f px wide in %d px, want x %.0f, %.0f px", c.name, b.x, b.w, c.width, c.wantX, c.wantW)
		}
	}
	if _, nat, _, _ := clamp.Measure(gtk.OrientationHorizontal, -1); nat > 300 {
		t.Errorf("natural width %d is over the limit", nat)
	}
	clamp.SetDirection(gtk.TextDirRTL)
	if b := place(900); b.x != 600 || b.w != 300 {
		t.Errorf("right to left: child at x %.0f, %.0f px wide, want the end edge", b.x, b.w)
	}
	clamp.SetDirection(gtk.TextDirLTR)
	setTestUIScale(150)
	if b := place(900); b.x != 0 || b.w != 450 {
		t.Errorf("at 150%%: child %.0f px wide, want 450", b.w)
	}
	setTestUIScale(100)
	child.SetSizeRequest(350, 30)
	if b := place(900); b.w != 350 {
		t.Errorf("a child that needs 350 px got %.0f", b.w)
	}
	if m, _, _, _ := clamp.Measure(gtk.OrientationHorizontal, -1); m != 350 {
		t.Errorf("minimum width %d, want the child's 350", m)
	}
}

// TestReflowColumns: columns sit side by side in equal shares while each
// has room for the widest minimum, with a 1 px divider between two and
// the gap on both sides of it; one px less and they are stacked, the
// dividers lying between them. A hidden column takes its divider along.
func TestReflowColumns(t *testing.T) {
	testUI(t)
	var cols []gtk.Widgetter
	for range 3 {
		c := gtk.NewBox(gtk.OrientationVertical, 0)
		c.SetSizeRequest(100, 20)
		cols = append(cols, c)
	}
	row := newReflowColumns(12, cols...)
	showInWindow(t, row)
	var kids []gtk.Widgetter // column, divider, column, divider, column
	for c := row.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		kids = append(kids, c)
	}
	if len(kids) != 5 || !gtk.BaseWidget(kids[1]).HasCSSClass(reflowDividerClass) || !gtk.BaseWidget(kids[3]).HasCSSClass(reflowDividerClass) {
		t.Fatalf("%d children, want three columns with a divider between each two", len(kids))
	}
	check := func(name string, width, height int, want []box) {
		t.Helper()
		for i, b := range layoutAt(t, row, width, height, kids...) {
			if b != want[i] {
				t.Errorf("%s: child %d at %+v, want %+v", name, i, b, want[i])
			}
		}
	}
	measure := func(o gtk.Orientation, forSize int) (int, int) {
		m, n, _, _ := row.Measure(o, forSize)
		return m, n
	}
	const need = 3 * (100 + 2*12 + 1)
	if m, n := measure(gtk.OrientationHorizontal, -1); m != 100 || n != need {
		t.Errorf("width: minimum %d natural %d, want 100 (stacked) and %d (side by side)", m, n, need)
	}
	if m, _ := measure(gtk.OrientationVertical, need); m != 20 {
		t.Errorf("height side by side %d, want one column's 20", m)
	}
	if m, _ := measure(gtk.OrientationVertical, need-1); m != 3*20+2*25 {
		t.Errorf("height stacked %d, want three columns and two dividers with their gaps", m)
	}
	check("side by side", need, 40, []box{
		{0, 0, 113, 40}, {125, 0, 1, 40}, {138, 0, 100, 40}, {250, 0, 1, 40}, {263, 0, 112, 40},
	})
	check("stacked", need-1, 110, []box{
		{0, 0, 374, 20}, {0, 32, 374, 1}, {0, 45, 374, 20}, {0, 77, 374, 1}, {0, 90, 374, 20},
	})
	// More height than the stack needs goes to the last column.
	check("stacked, taller", need-1, 150, []box{
		{0, 0, 374, 20}, {0, 32, 374, 1}, {0, 45, 374, 20}, {0, 77, 374, 1}, {0, 90, 374, 60},
	})
	row.SetDirection(gtk.TextDirRTL)
	check("right to left", need, 40, []box{
		{262, 0, 113, 40}, {249, 0, 1, 40}, {137, 0, 100, 40}, {124, 0, 1, 40}, {0, 0, 112, 40},
	})
	row.SetDirection(gtk.TextDirLTR)

	gtk.BaseWidget(cols[1]).SetVisible(false)
	if _, n := measure(gtk.OrientationHorizontal, -1); n != 250 {
		t.Errorf("two columns: natural width %d, want 250", n)
	}
	got := layoutAt(t, row, 250, 40, kids[0], kids[1], kids[4])
	if want := []box{{0, 0, 113, 40}, {125, 0, 1, 40}, {138, 0, 112, 40}}; got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Errorf("two columns: %+v, want %+v", got, want)
	}
	if gtk.BaseWidget(kids[3]).ChildVisible() {
		t.Error("the divider of the hidden column still shows")
	}
	gtk.BaseWidget(cols[1]).SetVisible(true)
	check("three again", need, 40, []box{
		{0, 0, 113, 40}, {125, 0, 1, 40}, {138, 0, 100, 40}, {250, 0, 1, 40}, {263, 0, 112, 40},
	})
	if !gtk.BaseWidget(kids[3]).ChildVisible() {
		t.Error("the divider did not come back with its column")
	}

	setTestUIScale(150) // the gap follows the scale: 18 px
	if _, n := measure(gtk.OrientationHorizontal, -1); n != 3*(100+2*18+1) {
		t.Errorf("at 150%%: natural width %d, want %d", n, 3*(100+2*18+1))
	}
}

// TestColourEditorStacksInNarrowScreens: the colour editor's columns sit
// side by side where they fit and one under the other where they do not,
// in reading order: the component and its buttons, the colours, the
// preview.
func TestColourEditorStacksInNarrowScreens(t *testing.T) {
	advTestIsolate(t, "")
	var parts []gtk.Widgetter
	runUISteps(t, newAdvTestBackend(""), Options{}, steps(advTestOpen,
		uiStep{"pick a component", func(u *ui) bool {
			s := openThemeSelector(u.c.host())
			if s == nil || !s.Select("Chat Bubble") {
				failf("no colour editor")
				return true
			}
			parts = []gtk.Widgetter{s.groupDD.Parent(), s.editor.Parent(), s.preview}
			return true
		}},
		stepFrames(3),
		uiStep{"both layouts", func(u *ui) bool {
			s := openThemeSelector(u.c.host())
			min, nat, _, _ := s.root.Measure(gtk.OrientationHorizontal, -1)
			if nat <= min {
				failf("the editor's natural width %d is not above its minimum %d", nat, min)
				return true
			}
			_, h, _, _ := s.root.Measure(gtk.OrientationVertical, nat)
			wide := layoutAt(t, s.root, nat, h, parts...)
			if wide[0].y != wide[1].y || wide[1].y != wide[2].y || !(wide[0].x < wide[1].x && wide[1].x < wide[2].x) {
				failf("%d px wide: columns at %+v, want side by side", nat, wide)
			}
			_, h, _, _ = s.root.Measure(gtk.OrientationVertical, min)
			narrow := layoutAt(t, s.root, min, h, parts...)
			if narrow[0].x != narrow[1].x || narrow[1].x != narrow[2].x ||
				!(narrow[0].bottom() < narrow[1].y && narrow[1].bottom() < narrow[2].y) {
				failf("%d px wide: columns at %+v, want one under the other", min, narrow)
			}
			s.root.QueueResize() // hand the editor back to the window
			return true
		}},
	)...)
}
