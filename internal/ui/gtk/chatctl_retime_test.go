package gtkui

import (
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// lastMessageID is the ID of the last message row of rows.
func lastMessageID(rows []view.Row) string {
	for i := len(rows) - 1; i >= 0; i-- {
		if rows[i].Kind == view.RowMessage {
			return rows[i].Msg.ID
		}
	}
	return ""
}

// Real account (2026-12-13): a forward's pending echo carried the local
// clock (16:08, 95 s behind) and listed above the message it forwarded
// (16:09). The acknowledgement's server time arrives as EventMessageUpdate:
// the row takes the new time and moves to its place (the bottom), and the
// view follows it when at the bottom (updNew).
func TestControllerRetimeMovesOwnMessage(t *testing.T) {
	end := time.Date(2026, 12, 13, 16, 9, 33, 0, time.UTC)
	all := mkMsgs(chatA.ID, 4, end, "a")
	h, _ := newLiveHarness(t, &stubBackend{fetch: pagedFetch(all)})
	h.openLoaded(chatA)

	fwd := model.Message{ID: "fwd", ChatID: chatA.ID, FromMe: true, SenderID: "me@s.whatsapp.net",
		At: end.Add(-85 * time.Second), Kind: model.KindText, Text: "m3", Status: model.StatusPending, Seq: 9}
	h.k.apply(model.Event{Type: model.EventNewMessage, ChatID: chatA.ID, Message: &fwd})
	if got := lastMessageID(h.s.last(t).rows); got == "fwd" {
		t.Fatal("setup: the stale echo should list above the newest message")
	}

	moved := fwd
	moved.At, moved.Status, moved.Seq = end.Add(70*time.Second), model.StatusSent, 0
	h.k.apply(model.Event{Type: model.EventMessageUpdate, ChatID: chatA.ID, MessageIDs: []string{"fwd"}, Message: &moved})
	got := h.s.last(t)
	if got.upd != updNew {
		t.Fatalf("upd %v, want updNew (follow at the bottom)", got.upd)
	}
	if id := lastMessageID(got.rows); id != "fwd" {
		t.Fatalf("last row %s, want the retimed forward", id)
	}
	if m := rowByID(t, got.rows, "fwd"); !m.At.Equal(moved.At) || m.Status != model.StatusSent || m.Seq != 9 {
		t.Fatalf("retimed row %+v", m)
	}

	// An update with the same time (an edit, a star) stays in place, and
	// one without a time is never moved to the top.
	same := moved
	same.Text = "edited"
	h.k.apply(model.Event{Type: model.EventMessageUpdate, ChatID: chatA.ID, Message: &same})
	if got := h.s.last(t); got.upd != updInPlace || lastMessageID(got.rows) != "fwd" {
		t.Fatalf("same-time update: upd %v last %s", got.upd, lastMessageID(got.rows))
	}
	noTime := moved
	noTime.At = time.Time{}
	h.k.apply(model.Event{Type: model.EventMessageUpdate, ChatID: chatA.ID, Message: &noTime})
	if got := h.s.last(t); got.upd != updInPlace || lastMessageID(got.rows) != "fwd" ||
		!rowByID(t, got.rows, "fwd").At.Equal(moved.At) {
		t.Fatalf("zero-time update: upd %v last %s", got.upd, lastMessageID(got.rows))
	}
}

// The store keeps whole seconds: an update whose time differs from the
// row's only below the second (the stored copy of a row shown with a
// sub-second stamp) is no retime: it applies in place and does not jump
// the view to the bottom.
func TestControllerSubSecondUpdateIsNoRetime(t *testing.T) {
	end := time.Date(2026, 12, 13, 16, 9, 8, 0, time.UTC)
	all := mkMsgs(chatA.ID, 4, end, "a")
	h, _ := newLiveHarness(t, &stubBackend{fetch: pagedFetch(all)})
	h.openLoaded(chatA)

	own := model.Message{ID: "own", ChatID: chatA.ID, FromMe: true, SenderID: "me@s.whatsapp.net",
		At: end.Add(10*time.Second + 734*time.Millisecond), Kind: model.KindText, Text: "x", Status: model.StatusSent, Seq: 9}
	h.k.apply(model.Event{Type: model.EventNewMessage, ChatID: chatA.ID, Message: &own})
	stored := own
	stored.At, stored.Starred = own.At.Truncate(time.Second), true
	h.k.apply(model.Event{Type: model.EventMessageUpdate, ChatID: chatA.ID, Message: &stored})
	got := h.s.last(t)
	if got.upd != updInPlace {
		t.Fatalf("upd %v, want updInPlace", got.upd)
	}
	if m := rowByID(t, got.rows, "own"); !m.Starred || !m.At.Equal(own.At) {
		t.Fatalf("row %+v", m)
	}
}
