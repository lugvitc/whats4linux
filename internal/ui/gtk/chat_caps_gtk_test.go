// GTK display tests of the bubble width cap at a UI scale (see
// sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
)

// footerOf reports how the bubble whose text starts with prefix is laid
// out in the open chat: whether its time sits on the last text line (the
// body is then no higher than the taller of text and footer), the bubble's
// width and the width of the message column.
func footerOf(u *ui, prefix string) (floats bool, bubble, column int, found bool) {
	v := u.chatView
	column = v.list.Width()
	var walk func(w *gtk.Widget)
	walk = func(w *gtk.Widget) {
		if found || !w.Mapped() {
			return
		}
		if l, ok := w.Cast().(*gtk.Label); ok && w.HasCSSClass("bubble-text") && strings.HasPrefix(l.Text(), prefix) {
			body := gtk.BaseWidget(w.Parent())
			footer := gtk.BaseWidget(w.NextSibling())
			floats = body.Height() <= max(w.Height(), footer.Height())
			for p := body; p != nil; p = gtk.BaseWidget(p.Parent()) {
				if p.HasCSSClass("bubble") {
					b, _ := p.ComputeBounds(v.scroll)
					bubble = int(b.Width())
					break
				}
			}
			found = true
			return
		}
		for c := w.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			walk(gtk.BaseWidget(c))
		}
	}
	walk(gtk.BaseWidget(v.list))
	return floats, bubble, column, found
}

// TestBubbleCapFollowsUIScale: a 1280 px window at 150% shows what an
// 853 px window shows at 100%, so it caps bubbles at the same 85% of the
// column: the 31-character "Running 5 minutes late, sorry!" keeps its time
// on its line at both. The cap used to compare the unscaled 1024 px
// breakpoint with the window width, took the 1280 px window for a wide one
// and capped at 65% less the side slot (375 px of a 680 px column), which
// sent the time to a second line.
func TestBubbleCapFollowsUIScale(t *testing.T) {
	const text = "Running 5 minutes late"
	for _, sc := range []chatScene{
		{"m3", fake.M3DirectID, 853, 600, 100, true},
		{"m3", fake.M3DirectID, 1280, 600, 150, true},
		{"m3", fake.M3DirectID, 1280, 600, 100, false},
		{"m3", fake.M3DirectID, 1280, 600, 80, false},
	} {
		t.Run(sc.String(), func(t *testing.T) {
			var last string
			runChatScene(t, sc, steps(
				stepSettled(5),
				uiStep{"time on the text line", func(u *ui) bool {
					floats, bubble, column, found := footerOf(u, text)
					last = fmt.Sprintf("found %v, time on the text line %v, bubble %d px in a %d px column", found, floats, bubble, column)
					if !found || !floats {
						failf("%q: %s", text, last)
					}
					return true
				}},
			)...)
			t.Log(last)
		})
	}
}
