// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

// withAnimations turns gtk-enable-animations on for the test (a desktop
// may have it off) and restores it afterwards.
func withAnimations(t *testing.T) {
	t.Helper()
	s := gtk.SettingsGetDefault()
	if s == nil {
		t.Skip("no GTK settings")
	}
	prev, _ := s.ObjectProperty("gtk-enable-animations").(bool)
	s.SetObjectProperty("gtk-enable-animations", true)
	t.Cleanup(func() { s.SetObjectProperty("gtk-enable-animations", prev) })
}

// natHeight is w's natural height now. A revealer's follows its slide
// position at once, without waiting for a frame to lay it out.
func natHeight(w gtk.Widgetter) int {
	_, nat, _, _ := gtk.BaseWidget(w).Measure(gtk.OrientationVertical, -1)
	return nat
}

// slideUntil waits until done holds and logs the heights w passed through
// on the way: frames come as the compositor sends them (a busy or hidden
// test window may get none mid-slide), so they are not asserted.
func slideUntil(t *testing.T, w gtk.Widgetter, what string, done func() bool) {
	t.Helper()
	var hs []int
	id := gtk.BaseWidget(w).AddTickCallback(func(gtk.Widgetter, gdk.FrameClocker) bool {
		hs = append(hs, natHeight(w))
		return true
	})
	defer gtk.BaseWidget(w).RemoveTickCallback(id)
	pumpUntil(t, what, done)
	t.Logf("%s: heights per frame %v", what, hs)
}

// newReplyChatView is a settled chat view whose composer has the reply
// bar.
func newReplyChatView(t *testing.T) (*ChatView, *replyBar) {
	t.Helper()
	isolateExtensions(t)
	registerQuoteExtensions()
	v := newPinnedChatView(t)
	withAnimations(t)
	rb := replyBarOf(v.c.host())
	if rb == nil {
		t.Fatal("no reply bar")
	}
	return v, rb
}

func replyTo(v *ChatView, rb *replyBar) {
	rb.set(v.ChatID(), model.Quote{MessageID: aliceLast, Kind: model.KindText, Text: "the quoted message"})
}

// The reply bar slides the composer's height open and, from the close
// button, shut; a send removes it at once.
func TestReplyBarAnimatesHeight(t *testing.T) {
	v, rb := newReplyChatView(t)
	rev := rb.card.rev
	if h := natHeight(rev); h != 0 || rb.root.Visible() {
		t.Fatalf("closed bar takes %dpx", h)
	}

	replyTo(v, rb)
	if !rb.root.Visible() || !rb.card.open() || rev.ChildRevealed() || rev.TransitionDuration() != motionBase {
		t.Fatalf("open: visible %v open %v revealed %v duration %d", rb.root.Visible(), rb.card.open(), rev.ChildRevealed(), rev.TransitionDuration())
	}
	// The slide starts from nothing: no jump to the full height.
	if h := natHeight(rev); h != 0 {
		t.Fatalf("bar jumped to %dpx before sliding", h)
	}
	if !rb.root.HasCSSClass("motion-in") && !rb.root.HasCSSClass("motion-again") {
		t.Fatal("content does not fade in")
	}
	slideUntil(t, rev, "bar revealed", rev.ChildRevealed)
	full := natHeight(rev)
	if full <= 0 {
		t.Fatal("open bar has no height")
	}
	pumpUntil(t, "bar laid out", func() bool { return rev.Height() == full })

	rb.close.Emit("clicked")
	if rb.active() || rb.card.open() || !rb.root.Visible() || !rev.ChildRevealed() || rev.TransitionDuration() != motionExit(motionBase) {
		t.Fatalf("close: active %v open %v visible %v duration %d", rb.active(), rb.card.open(), rb.root.Visible(), rev.TransitionDuration())
	}
	if h := natHeight(rev); h != full {
		t.Fatalf("close button snapped the bar to %dpx instead of sliding from %d", h, full)
	}
	if !v.c.host().SendOptions(v.ChatID()).IsZero() {
		t.Fatal("the reply outlived the close button")
	}
	if !v.input.row.HasCSSClass("replying") {
		t.Fatal("the pill squared its corners off before the bar left")
	}
	slideUntil(t, rev, "bar closed", func() bool { return !rb.root.Visible() })
	if h := natHeight(rev); h != 0 || v.input.row.HasCSSClass("replying") {
		t.Fatalf("closed bar still %dpx (replying %v)", h, v.input.row.HasCSSClass("replying"))
	}

	// A send removes the bar at once: no exit slide.
	replyTo(v, rb)
	pumpUntil(t, "bar revealed again", rev.ChildRevealed)
	v.c.host().MarkSent(v.ChatID())
	if rb.active() || rb.card.open() || rb.root.Visible() || rev.ChildRevealed() || v.input.row.HasCSSClass("replying") {
		t.Fatalf("send: active %v open %v visible %v", rb.active(), rb.card.open(), rb.root.Visible())
	}
	if h := natHeight(rev); h != 0 {
		t.Fatalf("send left the bar %dpx high for an exit slide", h)
	}
	pumpFrames(t, v.window(), 2)
	if h := rev.Height(); h != 0 {
		t.Fatalf("send left the bar %dpx high", h)
	}
}

// A new reply during the close slide reopens the bar and keeps its thumb
// state; a chat switch closes it at once.
func TestReplyBarReopenAndSwitch(t *testing.T) {
	v, rb := newReplyChatView(t)
	rev := rb.card.rev
	replyTo(v, rb)
	pumpUntil(t, "bar revealed", rev.ChildRevealed)
	rb.close.Emit("clicked")
	replyTo(v, rb)
	if !rb.active() || !rb.card.open() || !rb.root.Visible() {
		t.Fatal("reply during the close slide not shown")
	}
	pumpUntil(t, "bar revealed again", rev.ChildRevealed)
	pumpFor(2 * time.Duration(motionBase) * time.Millisecond)
	if !rb.root.Visible() {
		t.Fatal("the cancelled close hid the bar")
	}
	rb.SetChat(model.Chat{ID: "other@s.whatsapp.net"})
	if rb.active() || rb.card.open() || rb.root.Visible() {
		t.Fatal("chat switch kept the bar")
	}
}

func TestReplyBarReducedMotion(t *testing.T) {
	v, rb := newReplyChatView(t)
	withoutAnimations(t)
	replyTo(v, rb)
	if !rb.card.rev.ChildRevealed() {
		t.Fatal("reduced motion: bar not revealed at once")
	}
	rb.close.Emit("clicked")
	if rb.root.Visible() || rb.card.rev.ChildRevealed() {
		t.Fatal("reduced motion: bar not closed at once")
	}
}

// entranceClass is which of the alternating entrance classes w has.
func entranceClass(w *gtk.Widget) string {
	switch {
	case w.HasCSSClass("motion-in"):
		return "motion-in"
	case w.HasCSSClass("motion-again"):
		return "motion-again"
	}
	return ""
}

// The attachment card slides in when shown, not again on a remap, and
// slides away from its remove button.
func TestAttachCardAnimation(t *testing.T) {
	e := newAttachEnv(t, true)
	withAnimations(t)
	e.v.Open(chatA)
	p := e.ctl().preview
	rev := p.card.rev
	if natHeight(rev) != 0 || p.root.Visible() {
		t.Fatal("empty card takes room")
	}
	attachDropFiles(e.h, gfiles(writeFile(t, t.TempDir(), "notes.txt", []byte("hello"))))
	pumpUntil(t, "staged", func() bool { _, ok := e.staged(); return ok })
	if !p.root.Visible() || !p.card.open() || rev.TransitionDuration() != motionBase {
		t.Fatal("card not shown")
	}
	shown := entranceClass(&p.root.Widget)
	if shown == "" {
		t.Fatal("card content does not fade in")
	}
	if h := natHeight(rev); h != 0 || rev.ChildRevealed() {
		t.Fatalf("card jumped to %dpx before sliding", h)
	}
	slideUntil(t, rev, "card revealed", rev.ChildRevealed)
	full := natHeight(rev)
	if full <= 0 {
		t.Fatal("card has no height")
	}

	// Re-renders and remaps do not replay the entrance.
	p.render()
	root := gtk.BaseWidget(e.v.Root)
	root.SetVisible(false)
	pumpUntil(t, "unmapped", func() bool { return !p.root.Mapped() })
	root.SetVisible(true)
	pumpUntil(t, "remapped", p.root.Mapped)
	if got := entranceClass(&p.root.Widget); got != shown {
		t.Fatalf("remap replayed the entrance: %s -> %s", shown, got)
	}

	p.remove.Emit("clicked")
	if _, ok := e.staged(); ok || p.card.open() || !p.root.Visible() || rev.TransitionDuration() != motionExit(motionBase) {
		t.Fatal("remove did not start the slide out")
	}
	if h := natHeight(rev); h != full {
		t.Fatalf("remove snapped the card to %dpx instead of sliding from %d", h, full)
	}
	slideUntil(t, rev, "card closed", func() bool { return !p.root.Visible() })
	if h := natHeight(rev); h != 0 {
		t.Fatalf("removed card still %dpx", h)
	}

	// Shown again: the entrance replays.
	attachDropFiles(e.h, gfiles(writeFile(t, t.TempDir(), "more.txt", []byte("again"))))
	pumpUntil(t, "staged again", func() bool { _, ok := e.staged(); return ok })
	if got := entranceClass(&p.root.Widget); got == shown || got == "" {
		t.Fatalf("second show did not replay the entrance (%q)", got)
	}
	// A chat switch removes it at once.
	e.v.Open(chatB)
	if p.root.Visible() || p.card.open() {
		t.Fatal("chat switch left the card sliding")
	}
}
