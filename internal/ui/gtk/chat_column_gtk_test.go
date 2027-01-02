// GTK display tests of the message column's width (see sidebar_gtk_test.go
// for why they skip -race).

//go:build !race

package gtkui

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
)

// columnBubble is one bubble on screen: its left and right edge in the
// message column and what kind it is.
type columnBubble struct {
	w           *gtk.Widget
	left, right float64
	top, bottom float64
	out         bool
	fit         bool // drawn scaled down to fit the column
}

// columnState is what the open chat's message column shows.
type columnState struct {
	pane    int // width the chat view gives the timeline
	scroll  int // width of the timeline's scrolled window
	list    int // width of the list in it
	bubbles []columnBubble
	tails   [][2]float64 // left and right edge of each bubble tail
	sides   int          // hover side slots (quick react) that take room
	tailGap bool         // a tail does not overlap its bubble
}

// columnOf reads the message column of the open chat. Edges are relative
// to the timeline's scrolled window.
func columnOf(u *ui) columnState {
	v := u.chatView
	st := columnState{pane: gtk.BaseWidget(v.area).Width(), scroll: v.scroll.Width(), list: v.list.Width()}
	var walk func(w *gtk.Widget)
	walk = func(w *gtk.Widget) {
		if !w.Mapped() {
			return
		}
		b, ok := w.ComputeBounds(v.scroll)
		switch {
		case !ok:
		case w.HasCSSClass("bubble"):
			// A bubble laid out wider than it is drawn is scaled to fit.
			st.bubbles = append(st.bubbles, columnBubble{
				w:    w,
				left: float64(b.X()), right: float64(b.X() + b.Width()),
				top: float64(b.Y()), bottom: float64(b.Y() + b.Height()),
				out: w.HasCSSClass("out"),
				fit: float64(b.Width()) < float64(w.Width())-0.5,
			})
		case w.HasCSSClass("bubble-tail"):
			// The tail and body snap independently at fractional scales.
			body, ok := gtk.BaseWidget(gtk.BaseWidget(w.Parent()).FirstChild()).ComputeBounds(v.scroll)
			if !ok || min(body.X()+body.Width(), b.X()+b.Width())-max(body.X(), b.X()) < 0.5 {
				st.tailGap = true
			}
			st.tails = append(st.tails, [2]float64{float64(b.X()), float64(b.X() + b.Width())})
		case w.HasCSSClass("bubble-slot-side"):
			st.sides++
		}
		for c := w.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			walk(gtk.BaseWidget(c))
		}
	}
	walk(gtk.BaseWidget(v.list))
	return st
}

// problem is what of the column does not fit its pane ("" = nothing): the
// list is as wide as the pane, every bubble and tail lies inside it, and a
// sent bubble that is not scaled keeps bubbleMargin to the right edge.
func (st columnState) problem() string {
	if st.scroll != st.pane || st.list != st.pane {
		return fmt.Sprintf("timeline %d px and list %d px wide in a %d px pane", st.scroll, st.list, st.pane)
	}
	if len(st.bubbles) == 0 {
		return "no bubble on screen"
	}
	width := float64(st.pane)
	for _, b := range st.bubbles {
		if b.left < -0.5 || b.right > width+0.5 {
			return fmt.Sprintf("bubble %.1f..%.1f outside the %d px pane", b.left, b.right, st.pane)
		}
		if gap := width - b.right; b.out && !b.fit && math.Abs(gap-bubbleMargin) > 0.5 {
			return fmt.Sprintf("sent bubble ends %.1f px before the edge, want %d", gap, bubbleMargin)
		}
	}
	if st.tailGap {
		return "bubble tail does not overlap the body"
	}
	for _, t := range st.tails {
		if t[0] < -0.5 || t[1] > width+0.5 {
			return fmt.Sprintf("tail %.1f..%.1f outside the %d px pane", t[0], t[1], st.pane)
		}
	}
	return ""
}

// pickProblem is the first bubble drawn scaled down whose middle (when it
// is on screen) does not pick the bubble or something in it ("" = none):
// pointer input follows the scaled drawing.
func pickProblem(u *ui, st columnState) string {
	v := u.chatView
	for _, b := range st.bubbles {
		x, y := (b.left+b.right)/2, (b.top+b.bottom)/2
		if !b.fit || y < 0 || y >= float64(v.scroll.Height()) {
			continue
		}
		got := v.scroll.Pick(x, y, gtk.PickDefault)
		if got == nil || !(sameObject(got, b.w) || gtk.BaseWidget(got).IsAncestor(b.w)) {
			return fmt.Sprintf("a click at %.0f,%.0f in a scaled bubble picks %v", x, y, got)
		}
	}
	return ""
}

// stepColumnFits waits for the column to fit (layout follows a resize or a
// restyle over the next frames) and fails with what does not. check, if
// any, adds to columnState.problem.
func stepColumnFits(name string, check func(st columnState) string) []uiStep {
	last := ""
	ok := func(u *ui) bool {
		st := columnOf(u)
		last = st.problem()
		if last == "" {
			last = pickProblem(u, st)
		}
		if last == "" && check != nil {
			last = check(st)
		}
		return last == ""
	}
	return []uiStep{
		stepSettled(5),
		{name, func(u *ui) bool {
			if !ok(u) {
				failf("%s: %s", name, last)
			}
			return true
		}},
	}
}

// columnWidths are window widths from the minimum up; columnScales the
// smallest, the default and the largest UI scale.
var (
	columnWidths = []int{701, 720, 800, 1280}
	columnScales = []int{80, 100, 150}
)

// TestMessageColumnFitsPane: at every window width from the minimum up and
// at 80%, 100% and 150% UI scale the message list is exactly as wide as
// its pane, no bubble or tail is cut, and sent bubbles keep their margin
// to the right edge with their tail in it. The m3 direct chat has link
// preview cards as wide as a photo, sent and received: with the hover side
// slot beside them they need 420 px of the 400 px the pane has in windows
// up to 801 px.
func TestMessageColumnFitsPane(t *testing.T) {
	for _, w := range columnWidths {
		for _, p := range columnScales {
			sc := chatScene{"m3", fake.M3DirectID, w, 600, p, true}
			t.Run(sc.String(), func(t *testing.T) {
				runChatScene(t, sc, stepColumnFits("column", func(st columnState) string {
					sent, tails := 0, 0
					for _, b := range st.bubbles {
						if b.fit {
							return "a bubble of the direct chat is scaled down"
						}
						if b.out {
							sent++
						}
					}
					for _, tail := range st.tails {
						// A sent bubble's tail fills the first 8 px of the margin.
						if math.Abs(float64(st.pane)-tail[1]-(bubbleMargin-8)) <= 0.5 {
							tails++
						}
					}
					if sent == 0 || tails == 0 {
						return fmt.Sprintf("%d sent bubbles and %d of their tails on screen", sent, tails)
					}
					return ""
				})...)
			})
		}
	}
}

// TestMessageColumnFitsWideContent: rows whose content is wider, as made,
// than the pane fit it without being cut and without being drawn scaled
// down: received documents in a group (card, avatar column and margins
// need 416 px of 400) and, at 150%, the audio players and document cards
// of a direct chat (546 px of 496). Their parts get narrower instead
// (TestNoRowScaledInNarrowChats walks whole chats).
func TestMessageColumnFitsWideContent(t *testing.T) {
	for _, sc := range []chatScene{
		{"m5", fake.M5GroupID, 701, 700, 100, true},
		{"m4", fake.M4ChatID, 701, 900, 100, false},
		{"m4", fake.M4ChatID, 701, 900, 150, true},
		{"m4", fake.M4GroupID, 701, 900, 150, false},
	} {
		t.Run(sc.String()+"-"+strings.SplitN(sc.chat, "@", 2)[0], func(t *testing.T) {
			runChatScene(t, sc, stepColumnFits("column", func(st columnState) string {
				for _, b := range st.bubbles {
					if b.fit {
						return fmt.Sprintf("a bubble %s is drawn scaled down", widgetName(b.w))
					}
				}
				return ""
			})...)
		})
	}
}

// TestMessageColumnBesideInfoPanel: with the info panel open beside the
// chat the column still fits what is left of the pane (462 px of rows in
// 440 px at 100% in a 1280 px window). At 150% the panel covers the chat
// in a window under about 1700 px.
func TestMessageColumnBesideInfoPanel(t *testing.T) {
	for _, tc := range []struct{ w, percent int }{{1280, 80}, {1280, 100}, {1800, 150}} {
		sc := chatScene{"m5", fake.M5GroupID, tc.w, 700, tc.percent, true}
		t.Run(sc.String(), func(t *testing.T) {
			var before int
			runChatScene(t, sc, steps(
				uiStep{"pane", func(u *ui) bool { before = gtk.BaseWidget(u.chatView.area).Width(); return before > 0 }},
				stepOpenInfo,
				patient(stepInfoLoaded, 3),
				uiStep{"panel beside the chat", func(u *ui) bool {
					w := gtk.BaseWidget(u.chatView.area)
					return w.Mapped() && w.Width() < before
				}},
				stepColumnFits("column beside the panel", nil),
			)...)
		})
	}
}

// TestSideSlotGivesWay: the hover side slot (quick react) takes its room
// beside a photo-wide bubble while both fit and is left out in a pane too
// narrow for both, without the bubble changing size.
func TestSideSlotGivesWay(t *testing.T) {
	widest := func(st columnState) float64 {
		w := 0.0
		for _, b := range st.bubbles {
			w = max(w, b.right-b.left)
		}
		return w
	}
	var narrow, wide float64
	for _, tc := range []struct {
		w     int
		sides bool
		got   *float64
	}{{701, false, &narrow}, {1280, true, &wide}} {
		sc := chatScene{"m3", fake.M3DirectID, tc.w, 600, 100, false}
		t.Run(sc.String(), func(t *testing.T) {
			runChatScene(t, sc, stepColumnFits("column", func(st columnState) string {
				*tc.got = widest(st)
				// At 1280 px every row has its slot; at 701 px only the rows
				// narrower than a link preview card keep theirs.
				if tc.sides && st.sides != len(st.bubbles) {
					return fmt.Sprintf("%d side slots for %d bubbles", st.sides, len(st.bubbles))
				}
				if !tc.sides && (st.sides == 0 || st.sides >= len(st.bubbles)) {
					return fmt.Sprintf("%d side slots for %d bubbles", st.sides, len(st.bubbles))
				}
				return ""
			})...)
		})
	}
	if narrow == 0 && wide == 0 {
		t.Skip("no display: nothing was measured")
	}
	if narrow == 0 || narrow != wide {
		t.Fatalf("link preview bubble %.1f px wide at 701 px, %.1f at 1280 px", narrow, wide)
	}
}
