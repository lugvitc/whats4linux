// GTK display tests of the window's minimum size (see sidebar_gtk_test.go
// for why they skip -race).

//go:build !race

package gtkui

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
)

// Small tiled windows the UI must fit without clipping (real account:
// Hyprland tiled the window at 975×498 while its minimum height was 552,
// so the composer was cut off).
const (
	smallWindowMaxMinHeight = 360
	smallWindowMaxMinWidth  = 720 // sidebar + content minimums side by side
)

// widgetName is w's GType, CSS classes and visibility, for reports.
func widgetName(w *gtk.Widget) string {
	s := w.Type().Name()
	if cls := slices.Sorted(slices.Values(w.CSSClasses())); len(cls) > 0 {
		s += " ." + strings.Join(cls, ".")
	}
	if !w.Visible() {
		s += " [hidden]"
	}
	return s
}

// minOf is w's minimum size in orientation o for the other size forSize
// (-1 = unconstrained).
func minOf(w gtk.Widgetter, o gtk.Orientation, forSize int) int {
	m, _, _, _ := gtk.BaseWidget(w).Measure(o, forSize)
	return m
}

// minChain follows the largest minimum (orientation o) from w down to a
// leaf through shown children: the widgets that force w's minimum, one
// line each.
func minChain(w gtk.Widgetter, o gtk.Orientation) []string {
	var out []string
	cur := gtk.BaseWidget(w)
	for cur != nil {
		var best *gtk.Widget
		bestMin := -1
		var kids []string
		for c := cur.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			cw := gtk.BaseWidget(c)
			if !cw.Visible() || !cw.ChildVisible() {
				continue
			}
			m := minOf(cw, o, -1)
			kids = append(kids, fmt.Sprintf("%s %d", widgetName(cw), m))
			if m > bestMin {
				best, bestMin = cw, m
			}
		}
		line := fmt.Sprintf("%s %d", widgetName(cur), minOf(cur, o, -1))
		if len(kids) > 1 {
			line += " = {" + strings.Join(kids, ", ") + "}"
		}
		out = append(out, line)
		cur = best
	}
	return out
}

// minReport is one state's window minimum and the widgets forcing it.
type minReport struct {
	state  string
	w, h   int
	hChain []string
	wChain []string
}

// measureMins records target's minimum size (its minimum width and its
// minimum height at that width) in state.
func measureMins(state string, target gtk.Widgetter, out *[]minReport) {
	w := minOf(target, gtk.OrientationHorizontal, -1)
	*out = append(*out, minReport{state: state, w: w, h: minOf(target, gtk.OrientationVertical, w),
		hChain: minChain(target, gtk.OrientationVertical),
		wChain: minChain(target, gtk.OrientationHorizontal)})
}

// stepMeasure records the window's minimum size in state.
func stepMeasure(state string, out *[]minReport) uiStep {
	return uiStep{"measure " + state, func(u *ui) bool {
		measureMins(state, u.window, out)
		// Full pages are overlays: they never raise the window's minimum,
		// so one larger than the window is clipped.
		if u.fullPages.layer.Visible() {
			measureMins(state+" (full page)", u.fullPages.layer, out)
		}
		if m := minOf(u.sidebar.Root, gtk.OrientationHorizontal, -1); m != sidebarMinWidth {
			failf("%s: sidebar minimum width %d, want %d:\n  %s", state, m, sidebarMinWidth,
				strings.Join(minChain(u.sidebar.Root, gtk.OrientationHorizontal), "\n  "))
		}
		return true
	}}
}

// sizeStates drives the UI through the main-window states and runs at(state)
// in each: the chats list, an open chat with the info and search panels,
// the other sidebar tabs, a community home and the settings page.
func sizeStates(at func(state string) []uiStep) []uiStep {
	return steps(
		patient(stepLoaded, 3),
		at("welcome"),
		stepOpenSlow(fake.M5GroupID),
		at("chat"),
		uiStep{"open info", func(u *ui) bool {
			chat, _ := u.c.Host().OpenChat()
			toggleChatInfo(u.c.Host(), chat)
			return true
		}},
		patient(stepInfoLoaded, 3),
		at("chat + info panel"),
		uiStep{"open search", func(u *ui) bool {
			u.c.Host().CloseSidePanel("")
			if !messageSearchShortcut(u.c.Host()) {
				failf("search did not open")
			}
			return true
		}},
		at("chat + search panel"),
		uiStep{"close search", func(u *ui) bool { u.c.Host().CloseSidePanel(""); return true }},
		stepTab(communitiesTabID),
		patient(stepCommState(tabStateList), 3),
		at("communities"),
		uiStep{"open community", func(u *ui) bool {
			tab := commTab(u)
			if len(tab.all) == 0 {
				failf("no communities")
				return true
			}
			tab.open(tab.all[0])
			return tab.home != nil
		}},
		at("community home"),
		stepTab(channelsTabID),
		patient(stepChanState(tabStateList), 3),
		at("channels"),
		stepTab(statusTabID),
		at("status"),
		uiStep{"open settings", func(u *ui) bool {
			openSettings(u.c.host())
			return true
		}},
		at("settings"),
		uiStep{"settings general", func(u *ui) bool { return setTestPage(u).Select("general") }},
		at("settings general"),
	)
}

// TestWindowFitsSmallSizes: in every main-window state (and on the login
// screen) the window's minimum height is at most smallWindowMaxMinHeight
// and its minimum width at most smallWindowMaxMinWidth; fixed blocks
// scroll instead.
func TestWindowFitsSmallSizes(t *testing.T) {
	var got []minReport
	login := uiStep{"measure login", func(u *ui) bool {
		measureMins("login screen", u.login.Root, &got)
		// Its natural size fits a normal window: the card does not scroll.
		_, w, _, _ := gtk.BaseWidget(u.login.Root).Measure(gtk.OrientationHorizontal, -1)
		_, h, _, _ := gtk.BaseWidget(u.login.Root).Measure(gtk.OrientationVertical, w)
		if w > normalWindowW || h > normalWindowH {
			failf("login natural size %dx%d", w, h)
		}
		return true
	}}
	runUISteps(t, newM5(t), Options{Width: 975, Height: 700}, steps(login,
		sizeStates(func(state string) []uiStep { return []uiStep{stepMeasure(state, &got)} }))...)
	for _, r := range got {
		t.Logf("%s: window minimum %dx%d", r.state, r.w, r.h)
		if r.h > smallWindowMaxMinHeight {
			t.Errorf("%s: minimum height %d > %d, forced by:\n  %s", r.state, r.h, smallWindowMaxMinHeight,
				strings.Join(r.hChain, "\n  "))
		}
		if r.w > smallWindowMaxMinWidth {
			t.Errorf("%s: minimum width %d > %d, forced by:\n  %s", r.state, r.w, smallWindowMaxMinWidth,
				strings.Join(r.wChain, "\n  "))
		}
	}
}

// A normal window size: the look there is unchanged by the scrolling
// wrappers (they show everything, nothing scrolls).
const normalWindowW, normalWindowH = 1100, 750

// normalSizeProblem is what differs at the normal size ("" = nothing):
// the sidebar is narrower than sidebarWidth or a shrinkable wrapper (the
// pill strip among them) scrolls.
func normalSizeProblem(u *ui) string {
	if got := gtk.BaseWidget(u.sidebar.Root).Width(); got < sidebarWidth {
		return fmt.Sprintf("sidebar %d px wide", got)
	}
	var problem string
	var walk func(w *gtk.Widget)
	walk = func(w *gtk.Widget) {
		if !w.Mapped() || problem != "" {
			return
		}
		if sw, ok := w.Cast().(*gtk.ScrolledWindow); ok && w.HasCSSClass("shrinkable") {
			for _, a := range []*gtk.Adjustment{sw.HAdjustment(), sw.VAdjustment()} {
				if a.Upper()-a.PageSize() > 0.5 {
					problem = fmt.Sprintf("%s scrolls (%.0f in %.0f)", widgetName(w), a.Upper(), a.PageSize())
				}
			}
		}
		for c := w.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			walk(gtk.BaseWidget(c))
		}
	}
	walk(gtk.BaseWidget(u.surface))
	return problem
}

// TestWindowNormalSizeLook: at a normal window size the wrappers that let
// fixed blocks scroll in small windows show everything (nothing scrolls)
// and the sidebar is wide enough for the whole pill strip, as before.
func TestWindowNormalSizeLook(t *testing.T) {
	t.Setenv("W4L_TEST_WINDOW", fmt.Sprintf("%dx%d", normalWindowW, normalWindowH))
	var last string
	t.Cleanup(func() {
		if t.Failed() {
			t.Log("last problem: " + last)
		}
	})
	runUISteps(t, newM5(t), Options{}, sizeStates(func(state string) []uiStep {
		return []uiStep{{"normal look " + state, func(u *ui) bool {
			// Allocation follows on the next frames: wait for it.
			last = state + ": " + normalSizeProblem(u)
			return u.window.Width() == normalWindowW && normalSizeProblem(u) == ""
		}}}
	})...)
}

// A fixed container lets the test vary the allocation independently of a
// tiling window manager or a fixed-size screenshot harness.
func TestChatListResizes(t *testing.T) {
	testUI(t)
	paned := gtk.NewPaned(gtk.OrientationHorizontal)
	left, right := gtk.NewBox(gtk.OrientationVertical, 0), gtk.NewBox(gtk.OrientationVertical, 0)
	left.SetSizeRequest(sidebarMinWidth, -1)
	right.SetSizeRequest(contentMinWidth, -1)
	paned.SetStartChild(left)
	paned.SetResizeStartChild(false)
	paned.SetShrinkStartChild(false)
	paned.SetEndChild(right)
	paned.SetShrinkEndChild(false)
	sizeChatList(paned, 1280, nil)
	box := gtk.NewFixed()
	box.Put(paned, 0, 0)
	paned.SetSizeRequest(900, 120)
	showInWindow(t, box)
	check := func(width, want int) {
		t.Helper()
		paned.SetSizeRequest(width, 120)
		pumpUntil(t, fmt.Sprintf("chat list at %d", width), func() bool {
			return paned.Width() == width && left.Width() == want
		})
	}
	check(900, sidebarWidth)
	check(1896, 632)
	check(1350, 450)
	paned.SetPosition(506)
	check(1350, 506)
	check(1600, 506)
}
