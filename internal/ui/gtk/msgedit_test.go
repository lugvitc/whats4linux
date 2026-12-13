package gtkui

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// editClockBackend is a message-actions backend with a server clock and
// an editor.
type editClockBackend struct {
	menuActionsBackend
	server time.Time
}

func (b editClockBackend) ServerNow() time.Time { return b.server }
func (editClockBackend) EditMessage(context.Context, string, string, string) (model.Message, error) {
	return model.Message{}, nil
}

func TestServerNowOf(t *testing.T) {
	now := menuT0
	h, _ := menuHost(msgMenuBackend{}, &now)
	if !serverNowOf(h).Equal(menuT0) {
		t.Fatal("no server clock: UI clock expected")
	}
	srv := menuT0.Add(20 * time.Minute)
	h2, _ := menuHost(editClockBackend{server: srv}, &now)
	if !serverNowOf(h2).Equal(srv) {
		t.Fatal("server clock not used")
	}
	if serverNowOf(nil).IsZero() {
		t.Fatal("nil host")
	}
}

func TestEditVisible(t *testing.T) {
	now := menuT0
	own := model.Message{ID: "1", ChatID: "c", FromMe: true, Kind: model.KindText, Text: "hi", Status: model.StatusSent, At: menuT0.Add(-10 * time.Minute)}
	dir := model.Chat{ID: "c", Kind: model.ChatDirect}
	// Without an editor: hidden.
	h, _ := menuHost(menuActionsBackend{}, &now)
	if editVisible(MessageActionCtx{Host: h, Chat: dir, Msg: own}) || editorOf(nil) != nil {
		t.Fatal("edit without an editor")
	}
	// The server clock decides: 10 minutes old locally, 16 by the server.
	h2, _ := menuHost(editClockBackend{server: menuT0.Add(6 * time.Minute)}, &now)
	if editVisible(MessageActionCtx{Host: h2, Chat: dir, Msg: own}) {
		t.Fatal("edit offered past the server window")
	}
	h3, _ := menuHost(editClockBackend{server: menuT0}, &now)
	if !editVisible(MessageActionCtx{Host: h3, Chat: dir, Msg: own}) {
		t.Fatal("edit hidden inside the window")
	}
}

func TestEditErrorText(t *testing.T) {
	cases := map[error]string{
		fmt.Errorf("x: %w", model.ErrExpired):                           "This message can no longer be edited",
		fmt.Errorf("x: %w: %w", model.ErrUnconfirmed, model.ErrOffline): "Your edit may not have reached everyone",
		fmt.Errorf("x: %w", model.ErrOffline):                           "Couldn't edit the message. Check your connection.",
		errors.New("boom"):                                              "Couldn't edit the message",
	}
	for err, want := range cases {
		if got := editErrorText(err); got != want {
			t.Errorf("%v: %q", err, got)
		}
	}
}

func TestEditInterceptWithoutBar(t *testing.T) {
	now := menuT0
	h, _ := menuHost(editClockBackend{}, &now)
	if editIntercept(h, SendRequest{ChatID: "c", Text: "x"}, func(bool) { t.Fatal("done called") }) {
		t.Fatal("intercepted without an edit bar")
	}
	if editBarOf(nil) != nil || cancelEdit(nil) || escapeEdit(nil) || escapeReply(nil) {
		t.Fatal("nil host")
	}
	if (*Host)(nil).chatCovered() || h.chatCovered() || escapeEdit(h) || escapeReply(h) {
		t.Fatal("a host without a window covers its chat")
	}
	dropEditedMessage(nil, model.Event{})
}

// deadlineEditor records the context EditMessage got and, when block is
// set, waits for it to end.
type deadlineEditor struct {
	block    bool
	deadline time.Time
	ok       bool
}

func (e *deadlineEditor) EditMessage(ctx context.Context, _, _, _ string) (model.Message, error) {
	e.deadline, e.ok = ctx.Deadline()
	if e.block {
		<-ctx.Done()
		return model.Message{}, fmt.Errorf("edit: %w: %w", model.ErrUnconfirmed, ctx.Err())
	}
	return model.Message{}, nil
}

// An edit save has a generous deadline of its own: whatsmeow can block a
// send for minutes while the composer is held.
func TestSaveEditDeadline(t *testing.T) {
	if editSaveTimeout != 3*time.Minute {
		t.Fatalf("editSaveTimeout %v", editSaveTimeout)
	}
	ed := &deadlineEditor{}
	start := time.Now()
	if err := saveEdit(context.Background(), ed, "c", "m", "x"); err != nil {
		t.Fatal(err)
	}
	if !ed.ok || ed.deadline.Before(start.Add(editSaveTimeout)) || ed.deadline.After(time.Now().Add(editSaveTimeout)) {
		t.Fatalf("deadline %v ok %v", ed.deadline, ed.ok)
	}
	// A save that outlives it returns (an unknown outcome from the backend).
	old := editSaveTimeout
	editSaveTimeout = 20 * time.Millisecond
	t.Cleanup(func() { editSaveTimeout = old })
	ed = &deadlineEditor{block: true}
	err := saveEdit(context.Background(), ed, "c", "m", "x")
	if !errors.Is(err, model.ErrUnconfirmed) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err %v", err)
	}
}
