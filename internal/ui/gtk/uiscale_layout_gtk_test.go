// GTK display tests that the whole-pixel UI-scale layer lays the app out
// exactly as the half-pixel layer did (see sidebar_gtk_test.go for why
// they skip -race).

//go:build !race

package gtkui

import (
	"fmt"
	"strings"
	"testing"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/graphene"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// halfPixelLayer is the UI-scale layer as it was before box metrics were
// stated in whole pixels: every scaled length rounded to half a pixel.
func halfPixelLayer(t *testing.T, percent int) string {
	t.Helper()
	app, err := embeddedCSS("")
	if err != nil {
		t.Fatal(err)
	}
	return scaleLayerCSS(app, percent, func(prop, value string, percent int) string {
		if prop == "font-size" {
			return scaleDeclValue(prop, value, percent)
		}
		return scalePxList(value, percent, pxHalf)
	})
}

// layoutOf lists every mapped widget under the window's content in tree
// order: its path, where its content starts and how large it is. This is
// what GTK's layout decided; a fraction in a padding moves only what the
// widget paints.
func layoutOf(u *ui) []string {
	var out []string
	var walk func(w *gtk.Widget, path string)
	walk = func(w *gtk.Widget, path string) {
		if !w.Mapped() {
			return
		}
		x, y := float32(-1), float32(-1)
		if p, ok := w.ComputePoint(u.surface, graphene.NewPointAlloc().Init(0, 0)); ok {
			x, y = p.X(), p.Y()
		}
		out = append(out, fmt.Sprintf("%s %g,%g %dx%d", path, x, y, w.Width(), w.Height()))
		i := 0
		for c := w.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			cw := gtk.BaseWidget(c)
			walk(cw, fmt.Sprintf("%s/%d:%s", path, i, widgetName(cw)))
			i++
		}
	}
	walk(gtk.BaseWidget(u.surface), "surface")
	return out
}

// stepLayoutFrames waits until the window painted n more frames, asking for a
// layout in each: a CSS layer is resolved and laid out in the frames after
// it is set, and a layout that comes out the same gives no other sign.
func stepLayoutFrames(n int) uiStep {
	var clock *gdk.FrameClock
	var handler coreglib.SignalHandle
	frames := 0
	return uiStep{fmt.Sprintf("%d frames", n), func(u *ui) bool {
		if clock == nil {
			clock = gdk.BaseFrameClock(u.window.FrameClock())
			handler = clock.ConnectAfterPaint(func() { frames++ })
		}
		if frames >= n {
			clock.HandlerDisconnect(handler)
			return true
		}
		gtk.BaseWidget(u.surface).QueueAllocate()
		clock.RequestPhase(gdk.FrameClockPhaseLayout | gdk.FrameClockPhaseAfterPaint)
		return false
	}}
}

// stepTimelineEnd scrolls the open chat to its newest message. A restyle
// lays the rows out again over a few frames and can leave the timeline some
// pixels above its end: where it is scrolled to is state, not layout, and
// is made the same before layouts are compared.
var stepTimelineEnd = uiStep{"timeline at its end", func(u *ui) bool {
	a := u.chatView.adj
	a.SetValue(a.Upper() - a.PageSize())
	return true
}}

// stepStill waits until the layout is the same over ten polls in a row: a
// timeline that still scrolls to its end after the pane changed width, a
// page that still slides in.
func stepStill() uiStep {
	var last string
	same := 0
	return uiStep{"layout still", func(u *ui) bool {
		now := strings.Join(layoutOf(u), "\n")
		if now != last {
			last, same = now, 0
			return false
		}
		same++
		return same >= 10
	}}
}

// layoutDiff is how many entries of got differ from want and the first few
// of them, each as "widget: want → got" (the widget by the end of its path).
func layoutDiff(want, got []string) (n int, first []string) {
	if len(want) != len(got) {
		return max(len(want), len(got)), []string{fmt.Sprintf("%d widgets → %d widgets", len(want), len(got))}
	}
	split := func(line string) (path, box string) {
		i := strings.LastIndex(line[:strings.LastIndex(line, " ")], " ")
		return line[:i], line[i+1:]
	}
	for i := range want {
		if want[i] == got[i] {
			continue
		}
		if n++; len(first) < 8 {
			path, was := split(want[i])
			_, is := split(got[i])
			if parts := strings.Split(path, "/"); len(parts) > 2 {
				path = "…/" + strings.Join(parts[len(parts)-2:], "/")
			}
			first = append(first, fmt.Sprintf("%s: %s → %s", path, was, is))
		}
	}
	return n, first
}

// TestUIScaleLayerKeepsLayout: at every font size the whole-pixel layer
// puts each widget of an open chat with its info panel, and of the settings
// page, where the half-pixel layer puts it, at the size it gives it: the
// same widgets are laid out under the app's layer, then under the
// half-pixel one, and compared. (With minimum sizes rounded down like
// paddings, chat rows were 38 instead of 39 px high at 80%, the sidebar
// header 57 instead of 58 at 90%, the rail badge 28 instead of 29 px wide
// at 150%.)
func TestUIScaleLayerKeepsLayout(t *testing.T) {
	for _, percent := range model.FontScales {
		sc := chatScene{"m5", fake.M5GroupID, 1800, 900, percent, true}
		t.Run(sc.String(), func(t *testing.T) {
			half := halfPixelLayer(t, percent)
			var problems []string
			compare := func(state string) []uiStep {
				var whole []string
				return []uiStep{
					stepLayoutFrames(4),
					stepTimelineEnd,
					stepStill(),
					{"layout under the app's layer: " + state, func(u *ui) bool { whole = layoutOf(u); return true }},
					{"half-pixel layer: " + state, func(u *ui) bool {
						if percent == 100 {
							return true // no layer at 100%
						}
						if err := u.c.host().SetCSSLayerAt(fontScaleLayer, half, fontScaleRank); err != nil {
							failf("half-pixel layer: %v", err)
						}
						return true
					}},
					stepLayoutFrames(6),
					stepTimelineEnd,
					stepStill(),
					{"compare: " + state, func(u *ui) bool {
						if len(whole) < 200 {
							failf("%s: only %d widgets laid out", state, len(whole))
							return true
						}
						if n, first := layoutDiff(layoutOf(u), whole); n > 0 {
							problems = append(problems, fmt.Sprintf("%s: %d of %d widgets differ (half-pixel layer → app's layer):\n    %s",
								state, n, len(whole), strings.Join(first, "\n    ")))
						}
						// Back to the app's layer for the next state.
						applyFontScale(u.c.host(), percent)
						return true
					}},
				}
			}
			runChatScene(t, sc, steps(
				stepOpenInfo,
				patient(stepInfoLoaded, 3),
				uiStep{"panel open", func(u *ui) bool { return u.panel.revealer.ChildRevealed() }},
				compare("chat + info panel"),
				uiStep{"open settings", func(u *ui) bool { openSettings(u.c.host()); return true }},
				stepSettled(20),
				compare("settings"),
			)...)
			for _, p := range problems {
				t.Error(p)
			}
		})
	}
}
