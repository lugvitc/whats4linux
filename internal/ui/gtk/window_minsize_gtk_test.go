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
// leaf: the widgets that force w's minimum, one line each.
func minChain(w gtk.Widgetter, o gtk.Orientation) []string {
	var out []string
	cur := gtk.BaseWidget(w)
	for cur != nil {
		out = append(out, fmt.Sprintf("%s %d", widgetName(cur), minOf(cur, o, -1)))
		var best *gtk.Widget
		bestMin := -1
		for c := cur.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			cw := gtk.BaseWidget(c)
			if m := minOf(cw, o, -1); m > bestMin {
				best, bestMin = cw, m
			}
		}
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
		return true
	}}
}

// TestWindowFitsSmallSizes: in every main-window state (and on the login
// screen) the window's minimum height is at most smallWindowMaxMinHeight and its minimum width
// at most smallWindowMaxMinWidth; long content scrolls instead.
func TestWindowFitsSmallSizes(t *testing.T) {
	var got []minReport
	fb := newM5(t)
	runUISteps(t, fb, Options{Width: 975, Height: 700}, steps(
		patient(stepLoaded, 3),
		// The login screen on its own (the window shows it before login).
		uiStep{"measure login", func(u *ui) bool { measureMins("login screen", u.login.Root, &got); return true }},
		stepMeasure("welcome", &got),
		stepOpenSlow(fake.M5GroupID),
		stepMeasure("chat", &got),
		uiStep{"open info", func(u *ui) bool {
			chat, _ := u.c.Host().OpenChat()
			toggleChatInfo(u.c.Host(), chat)
			return true
		}},
		patient(stepInfoLoaded, 3),
		stepMeasure("chat + info panel", &got),
		uiStep{"open search", func(u *ui) bool {
			u.c.Host().CloseSidePanel("")
			if !messageSearchShortcut(u.c.Host()) {
				failf("search did not open")
			}
			return true
		}},
		stepMeasure("chat + search panel", &got),
		uiStep{"close search", func(u *ui) bool { u.c.Host().CloseSidePanel(""); return true }},
		stepTab(communitiesTabID),
		patient(stepCommState(tabStateList), 3),
		stepMeasure("communities", &got),
		stepTab(channelsTabID),
		patient(stepChanState(tabStateList), 3),
		stepMeasure("channels", &got),
		stepTab(statusTabID),
		stepMeasure("status", &got),
		uiStep{"open settings", func(u *ui) bool {
			openSettings(u.c.host())
			return true
		}},
		stepMeasure("settings", &got),
		uiStep{"settings general", func(u *ui) bool { return setTestPage(u).Select("general") }},
		stepMeasure("settings general", &got),
	)...)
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
