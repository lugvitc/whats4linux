package gtkui

import (
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

// M4 Task 8 integration fixes of the attachment controller.

func TestCanStageRefusesChannels(t *testing.T) {
	const channel = "123@newsletter"
	a := newAttachHarness(t, true)
	a.ctl.SetChat(channel)
	if a.ctl.CanStage(channel) {
		t.Fatal("a channel accepts attachments")
	}
	if a.ctl.Stage(channel, imageItem("/o/paste-ch.png", true)) {
		t.Fatal("staged into a channel")
	}
	if !slices.Equal(a.removed, []string{"/o/paste-ch.png"}) {
		t.Fatalf("refused temp not deleted: %v", a.removed)
	}
	if a.ctl.PendingSend(channel) || attachPendingAny(channel) {
		t.Fatal("a channel enables Send")
	}
	// StagePaths into a channel neither runs a worker nor toasts.
	a.ctl.StagePaths(channel, []string{"/x"}, false)
	if len(a.q) != 0 || len(a.toasts) != 0 {
		t.Fatalf("worker or toast for a channel: %d %v", len(a.q), a.toasts)
	}
	// Groups and direct chats still accept.
	a.ctl.SetChat(chatY)
	if !a.ctl.CanStage(chatY) {
		t.Fatal("a group refuses attachments")
	}
}

func TestInterceptSendCaptionTooLong(t *testing.T) {
	a := newAttachHarness(t, true)
	a.ctl.SetChat(chatX)
	a.ctl.Stage(chatX, imageItem("/o/paste-long.png", true))
	long := strings.Repeat("a", maxCaptionBytes+1)
	var d doneRec
	if !a.ctl.InterceptSend(chatX, long, model.SendOptions{}, d.done) {
		t.Fatal("a too long caption was not handled")
	}
	if got := d.got(); !slices.Equal(got, []bool{false}) {
		t.Fatalf("done %v", got)
	}
	if len(a.svc.all()) != 0 {
		t.Fatal("sent with a too long caption")
	}
	if !slices.Equal(a.toasts, []string{"The caption is too long"}) {
		t.Fatalf("toasts %v", a.toasts)
	}
	if _, sending, _, ok := a.ctl.Staged(chatX); !ok || sending {
		t.Fatal("the attachment is no longer staged")
	}
	if len(a.removed) != 0 {
		t.Fatalf("temp removed: %v", a.removed)
	}
	// Exactly the limit is sent; surrounding blanks do not count.
	var d2 doneRec
	ok := a.ctl.InterceptSend(chatX, strings.Repeat("a", maxCaptionBytes), model.SendOptions{}, d2.done)
	if !ok {
		t.Fatal("the limit was refused")
	}
	a.runOne(t)
	if got := d2.got(); !slices.Equal(got, []bool{true}) {
		t.Fatalf("done at the limit %v", got)
	}
	// A caption-less kind takes the text as its own message: not checked
	// here (the text send path has its own limit).
	a.ctl.Stage(chatX, stagedItem{Att: model.Attachment{Kind: model.KindSticker, Path: "/o/s.webp", Mime: "image/webp"}})
	var d3 doneRec
	if !a.ctl.InterceptSend(chatX, long, model.SendOptions{}, d3.done) {
		t.Fatal("sticker not handled")
	}
	a.runOne(t)
	if len(a.texts) != 1 {
		t.Fatalf("follow-up texts %d", len(a.texts))
	}
}

func TestCaptionTooLongHelper(t *testing.T) {
	for _, tc := range []struct {
		kind model.MessageKind
		text string
		want bool
	}{
		{model.KindImage, strings.Repeat("x", maxCaptionBytes), false},
		{model.KindImage, strings.Repeat("x", maxCaptionBytes+1), true},
		{model.KindVideo, strings.Repeat("é", maxCaptionBytes/2+1), true},
		{model.KindDocument, strings.Repeat("x", maxCaptionBytes+1), true},
		{model.KindAudio, strings.Repeat("x", maxCaptionBytes+1), false},
		{model.KindSticker, strings.Repeat("x", maxCaptionBytes+1), false},
		{model.KindImage, "   " + strings.Repeat(" ", maxCaptionBytes) + "  ", false}, // blank: no caption
	} {
		if got := captionTooLong(tc.kind, tc.text); got != tc.want {
			t.Errorf("captionTooLong(%v, %d bytes) = %v", tc.kind, len(tc.text), got)
		}
	}
}

func TestAttachStageResolvedRunsOffThread(t *testing.T) {
	a := newAttachHarness(t, true)
	dir := t.TempDir()
	img := writeFile(t, dir, "photo.png", pngBytes(t, 2, 2))
	var calls atomic.Int32
	resolve := func() []string { calls.Add(1); return []string{"", img} }
	// Not open: the resolver never runs.
	a.ctl.StageResolved(chatX, resolve, false)
	if calls.Load() != 0 || len(a.q) != 0 {
		t.Fatal("resolver ran for a closed chat")
	}
	a.ctl.SetChat(chatX)
	var ran atomic.Bool
	a.ctl.deps.run = func(f func()) { ran.Store(true); go f() }
	a.ctl.StageResolved(chatX, resolve, false)
	if calls.Load() != 0 && !ran.Load() {
		t.Fatal("resolver ran on the calling thread")
	}
	a.runOne(t)
	if calls.Load() != 1 || !ran.Load() {
		t.Fatalf("resolver calls %d worker %v", calls.Load(), ran.Load())
	}
	it, _, _, ok := a.ctl.Staged(chatX)
	if !ok || it.Att.Path != img {
		t.Fatalf("staged %+v", it)
	}
	// Keep the valid item and explain why the non-local item was skipped.
	if !slices.Equal(a.toasts, []string{"Only local files can be attached"}) {
		t.Fatalf("toasts %v", a.toasts)
	}
	// Nothing resolved: the empty callback decides (paste falls back to text).
	var empty bool
	a.ctl.stageResolvedOr(chatX, func() []string { return []string{"", ""} }, false, func() { empty = true })
	a.runOne(t)
	if !empty {
		t.Fatal("no fallback for non-local files")
	}
	// A nil resolver is a no-op.
	a.ctl.StageResolved(chatX, nil, false)
	if len(a.q) != 0 {
		t.Fatal("nil resolver queued work")
	}
}
