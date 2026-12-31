//go:build !race

package gtkui

import (
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestSwipeReplyBar(t *testing.T) {
	isolateExtensions(t)
	registerQuoteExtensions()
	b, all := newQuoteBackend()
	id := all[len(all)-6].ID
	runUISteps(t, b, Options{}, steps(stepLoaded, stepOpen(quoteAlice),
		uiStep{"swipe bubble", func(u *ui) bool {
			w := quoteRow(u, id)
			if w == nil {
				return false
			}
			u.chatView.input.buf.SetText("unsent draft")
			s := w.swipe
			s.begin(-1, -1)
			s.move(36, 3)
			if !s.claimed || !s.arrow.Visible() || s.arrow.HasCSSClass("ready") {
				failf("missing swipe progress")
			}
			s.move(79, 4)
			if !s.arrow.HasCSSClass("ready") || replyBarOf(u.c.Host()).active() {
				failf("reply should wait for release")
			}
			s.finish()
			if s.arrow.Visible() || s.claimed {
				failf("swipe was not cleared")
			}
			return true
		}},
		uiStep{"reply ready", func(u *ui) bool {
			if got := u.c.Host().SendOptions(quoteAlice).QuotedID; got != id {
				failf("reply to %q, want %q", got, id)
			}
			if !u.chatView.input.view.IsFocus() || u.chatView.input.text() != "unsent draft" {
				failf("lost focus or draft")
			}
			return true
		}},
	)...)
}

// Unlike a quick swipe that finishes in one frame, a held drag gives GTK
// time to allocate the arrow. Its minimum includes the icon and CSS padding.
func TestSwipeReplyArrowFollowsZoom(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	registerMessageAction(MessageAction{ID: "reply", Label: "Reply", Activate: func(MessageActionCtx) {}})
	w := newTimelineRow(testRowContext())
	defer w.teardown()
	useAppCSS(t, w.root)
	w.bind(msgRow(model.Message{ID: "1", ChatID: "chat", Kind: model.KindText, Text: "hello"}), false)
	win := showInWindow(t, w.root)
	defer win.Destroy()
	log := captureGLibLog(t)
	for _, scale := range []int{110, 150, 80, 100} {
		setTestUIScale(scale)
		mark := log.mark()
		s := w.swipe
		s.begin(-1, -1)
		if !s.move(48, 0) {
			t.Fatal("swipe did not start")
		}
		pumpFrames(t, win, 2)
		_, want := s.arrow.PreferredSize()
		width, height := s.arrow.AllocatedWidth(), s.arrow.AllocatedHeight()
		if !s.arrow.Mapped() || width != want.Width() || height != want.Height() {
			t.Errorf("at %d%% arrow got %dx%d, want %dx%d", scale, width, height, want.Width(), want.Height())
		}
		if n := log.since(mark, "Trying to measure GtkDrawingArea"); n != 0 {
			t.Errorf("at %d%% got %d drawing area size warnings", scale, n)
		}
		s.finish()
	}
}

func TestSwipeReplyGuards(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	enabled, count := true, 0
	registerMessageAction(MessageAction{ID: "reply", Label: "Reply", Visible: func(MessageActionCtx) bool { return enabled }, Activate: func(MessageActionCtx) { count++ }})
	w := newTimelineRow(testRowContext())
	defer w.teardown()
	m := model.Message{ID: "1", ChatID: "chat", Kind: model.KindText, Text: "hello"}
	w.bind(msgRow(m), false)
	s := w.swipe
	for _, delta := range [][2]float64{{2, 1}, {63, 4}, {90, 84}, {4, 80}} {
		s.begin(-1, -1)
		s.move(delta[0], delta[1])
		s.finish()
	}
	s.begin(-1, -1)
	s.move(-70, 3)
	s.move(-15, 4)
	s.finish()
	s.begin(-1, -1)
	s.move(90, 0)
	enabled = false
	s.finish()
	s.begin(-1, -1)
	enabled = true
	s.move(80, 0)
	s.finish()
	s.begin(-1, -1)
	s.move(80, 0)
	m.ID = "2"
	w.bind(msgRow(m), false)
	s.finish()
	if count != 0 || s.arrow.Visible() {
		t.Fatal("short, vertical, cancelled, disabled or recycled swipe replied")
	}
	s.begin(-1, -1)
	s.move(-80, 2)
	s.finish()
	s.finish()
	if count != 1 {
		t.Fatalf("left swipe activated %d times", count)
	}
}

func TestBubbleReadOnlyCursor(t *testing.T) {
	testUI(t)
	isolateExtensions(t)
	w := newTimelineRow(testRowContext())
	defer w.teardown()
	w.bind(msgRow(model.Message{ID: "1", Kind: model.KindText, Text: "hello go.dev"}), false)
	if c := w.text.Cursor(); c == nil || c.Name() != "text" || !w.text.Selectable() {
		t.Fatal("expected selectable text with an I-beam pointer")
	}
	w.text.SelectRegion(0, 5)
	if a, b, ok := w.text.SelectionBounds(); !ok || a != 0 || b != 5 {
		t.Fatal("selection lost")
	}
	if linkAt(w.spans, 6) != "https://go.dev" || linkAt(w.spans, 1) != "" {
		t.Fatalf("link spans %+v", w.spans)
	}
}
