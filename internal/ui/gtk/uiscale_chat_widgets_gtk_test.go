// GTK display tests of the Go-sized widgets of the chat area and the
// sidebar at a UI scale (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"math"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// TestStatusTicksFollowUIScale: the delivery ticks are 16×15 at 100% and
// scale with the time beside them at every font size, also when made at
// another scale, and get their exact size back at 100%.
func TestStatusTicksFollowUIScale(t *testing.T) {
	testUI(t)
	status := model.StatusRead
	ticks := newStatusTicks(&status)
	win := showInWindow(t, ticks)
	defer win.Destroy()
	for _, p := range append(append([]int(nil), model.FontScales...), 100) {
		setTestUIScale(p)
		w, h := scaleSize(statusTicksW, p), scaleSize(statusTicksH, p)
		if ticks.ContentWidth() != w || ticks.ContentHeight() != h {
			t.Errorf("%d%%: ticks %dx%d, want %dx%d", p, ticks.ContentWidth(), ticks.ContentHeight(), w, h)
		}
		if p == 100 && (w != 16 || h != 15) {
			t.Errorf("100%%: ticks %dx%d", w, h)
		}
	}
	setTestUIScale(150)
	if late := newStatusTicks(&status); late.ContentWidth() != 24 || late.ContentHeight() != 23 {
		t.Errorf("made at 150%%: ticks %dx%d, want 24x23", late.ContentWidth(), late.ContentHeight())
	}
}

// scaledWidgets is what TestChatWidgetsFollowUIScale reads off a chat with
// documents and the chat list beside it.
type scaledWidgets struct {
	docs      [][2]int        // width and minimum height request of each document card
	docCut    map[string]bool // file name → shown cut with an ellipsis
	ticks     [][2]int        // allocated size of each bubble's and chat row's ticks
	archived  float64         // x of the "Archived" title
	names     []float64
	community []float64 // x of the first label of each community row
}

func scaledWidgetsOf(u *ui) scaledWidgets {
	s := scaledWidgets{docCut: map[string]bool{}}
	x := func(w *gtk.Widget) float64 {
		b, _ := w.ComputeBounds(u.surface)
		return float64(b.X())
	}
	var walk func(w *gtk.Widget, inRow *gtk.Widget)
	walk = func(w *gtk.Widget, inRow *gtk.Widget) {
		if !w.Mapped() {
			return
		}
		switch {
		case w.HasCSSClass("doc-details"):
			// The details set the minimum height. The card also contains
			// an optional preview and controls the width of both.
			_, h := w.SizeRequest()
			b, _ := gtk.BaseWidget(w.Parent()).ComputeBounds(u.surface)
			s.docs = append(s.docs, [2]int{int(b.Width()), h})
		case w.HasCSSClass("doc-name"):
			if l, ok := w.Cast().(*gtk.Label); ok {
				s.docCut[l.Text()] = l.Layout().IsEllipsized()
			}
		case w.HasCSSClass("msg-ticks"):
			s.ticks = append(s.ticks, [2]int{w.Width(), w.Height()})
		case w.HasCSSClass("archived-title"):
			s.archived = x(w)
		case w.HasCSSClass("chat-row"):
			inRow = w
		case w.HasCSSClass("chat-row-text") && inRow != nil:
			// The text column starts where the row's names start.
			if inRow.HasCSSClass("linked-chat") {
				s.community = append(s.community, x(w))
			} else {
				s.names = append(s.names, x(w))
			}
		}
		for c := w.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			walk(gtk.BaseWidget(c), inRow)
		}
	}
	walk(gtk.BaseWidget(u.surface), nil)
	return s
}

// TestChatWidgetsFollowUIScale: at every font size the document card is
// the scaled 330 px wide and cuts no file name that fits at 100% (at 150%
// the card stayed 330 px and showed "Quarte…026.pdf"), the delivery ticks
// have the
// scaled 16×15, and the "Archived" title and the community rows of the
// chat list start where the chat names start (their fixed 48 px avatar
// column put them 24 px left of the names at 150% and 10 px right at 80%).
func TestChatWidgetsFollowUIScale(t *testing.T) {
	var cutAt100 map[string]bool // file name → cut at 100%
	for _, percent := range append([]int{100}, model.FontScales...) {
		sc := chatScene{"m5", fake.M5GroupID, 1280, 1060, percent, true}
		t.Run(sc.String(), func(t *testing.T) {
			var got scaledWidgets
			// The chat list binds its rows (ticks among them) and the chat its
			// first page over some frames: wait for one of each kind.
			complete := func() bool {
				return len(got.docs) > 0 && len(got.ticks) > 0 && len(got.names) >= 3 && len(got.community) > 0 && got.archived != 0
			}
			waited := time.Time{}
			runChatScene(t, sc, steps(
				stepSettled(10),
				uiStep{"one of each kind on screen", func(u *ui) bool {
					if waited.IsZero() {
						waited = time.Now()
					}
					got = scaledWidgetsOf(u)
					return complete() || time.Since(waited) > 8*time.Second
				}},
			)...)
			docW, docH := scaleSize(330, percent), scaleSize(66, percent)
			if !complete() {
				t.Fatalf("on screen: %d document cards, %d ticks, %d chat rows, %d community rows, Archived at %v",
					len(got.docs), len(got.ticks), len(got.names), len(got.community), got.archived)
			}
			for _, d := range got.docs {
				if d[0] != docW || d[1] != docH {
					t.Errorf("document card %d px wide with a %d px minimum height, want %d and %d", d[0], d[1], docW, docH)
				}
			}
			if cutAt100 == nil {
				cutAt100 = got.docCut
			}
			if len(got.docCut) == 0 {
				t.Error("no document name on screen")
			}
			for name, cut := range got.docCut {
				if was, ok := cutAt100[name]; ok && cut && !was {
					t.Errorf("%q is cut with an ellipsis and is not at 100%%", name)
				}
			}
			for _, tk := range got.ticks {
				if tk[0] != scaleSize(16, percent) || tk[1] != scaleSize(15, percent) {
					t.Errorf("ticks %dx%d, want %dx%d", tk[0], tk[1], scaleSize(16, percent), scaleSize(15, percent))
				}
			}
			names := got.names[0]
			for _, n := range append(got.names, got.community...) {
				if math.Abs(n-names) > 0.5 {
					t.Errorf("a row's text starts at x=%v, the first chat's at %v (chats %v, community rows %v)", n, names, got.names, got.community)
					break
				}
			}
			if math.Abs(got.archived-names) > 0.5 {
				t.Errorf("Archived starts at x=%v, chat names at %v", got.archived, names)
			}
		})
	}
}
