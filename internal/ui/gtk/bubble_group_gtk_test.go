// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Check run boundaries and tail placement as one row is reused in both directions.
func TestBubbleLastInGroupClass(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	registerMessageAction(MessageAction{ID: "reply", Label: "Reply", Activate: func(MessageActionCtx) {}})
	w := newTimelineRow(testRowContext())
	row := func(m model.Message, first, last bool) view.Row {
		r := msgRow(m)
		r.FirstInGroup, r.LastInGroup = first, last
		return r
	}
	in := model.Message{ID: "1", Kind: model.KindText, Text: "hi", SenderID: "a"}
	out := model.Message{ID: "2", Kind: model.KindText, Text: "yo", FromMe: true}
	cases := []struct {
		name        string
		r           view.Row
		first, last bool
	}{
		{"middle", row(in, false, false), false, false},
		{"last in", row(in, false, true), false, true},
		{"single", row(in, true, true), true, true},
		{"first only", row(out, true, false), true, false},
		{"last out", row(out, false, true), false, true},
	}
	for _, c := range cases {
		w.bind(c.r, true)
		if tailed := w.tail != nil && w.tail.Visible(); tailed != c.first || w.bubble.HasCSSClass("tailed") != c.first {
			t.Fatalf("%s: unexpected tail visibility %v", c.name, tailed)
		}
		if c.first && (w.tail.CanTarget() || (w.tail.HAlign() == gtk.AlignEnd) != c.r.Msg.FromMe) {
			t.Fatalf("%s: tail faces the wrong side or intercepts clicks", c.name)
		}
		if got := w.bubble.HasCSSClass("first"); got != c.first {
			t.Errorf("%s: first=%v", c.name, got)
		}
		if got := w.bubble.HasCSSClass("last"); got != c.last {
			t.Errorf("%s: last=%v", c.name, got)
		}
		if got := w.row.HasCSSClass("last-in-group"); got != c.last {
			t.Errorf("%s: row last-in-group=%v", c.name, got)
		}
	}
	// A separator hides the bubble; the next message sets its own state.
	w.bind(row(in, false, true), false)
	w.bind(view.Row{Kind: view.RowSeparator, Key: "d", Label: "Today"}, false)
	w.bind(row(in, false, false), false)
	if w.bubble.HasCSSClass("last") {
		t.Fatal("recycled row kept last")
	}
}
