package backend

import (
	"context"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
)

// The store keeps whole seconds and orders a second's messages by arrival
// (Seq). A send stamped 16:09:08.734 listed in the open timeline after a
// message received in the same second (stored 16:09:08, later Seq) and
// before it after a reopen, and the acknowledgement in the same second
// published no retime, so forwards, media, polls and contact cards kept
// the sub-second stamp in the view. A send is stamped in whole seconds.
func TestSendStampWholeSeconds(t *testing.T) {
	local := time.Date(2026, 12, 13, 16, 9, 8, 734_000_000, time.Local)
	for _, tc := range []struct {
		name string
		ack  time.Time
	}{
		{"no server time", time.Time{}},
		{"ack in the same second", local.Truncate(time.Second)},
		{"sub-second ack in a later second", local.Add(2*time.Second + 100*time.Millisecond)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, fk := newPairedFake(t)
			b.now = func() time.Time { return local }
			fk.send = func(_ context.Context, _ types.JID, _ *waE2E.Message, extra whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
				return whatsmeow.SendResponse{ID: extra.ID, Timestamp: tc.ack}, nil
			}
			waitTasks(b)
			drain(b)
			m, err := b.SendText(context.Background(), dm, "hi")
			if err != nil {
				t.Fatal(err)
			}
			evs := drain(b)
			news := ofType(evs, model.EventNewMessage)
			if len(news) != 1 || news[0].Message == nil || news[0].Message.At.Nanosecond() != 0 {
				t.Fatalf("pending echo %+v, want a whole-second stamp", news)
			}
			for _, u := range ofType(evs, model.EventMessageUpdate) {
				if u.Message != nil && u.Message.At.Nanosecond() != 0 {
					t.Fatalf("retime %v not in whole seconds", u.Message.At)
				}
			}
			if m.At.Nanosecond() != 0 || !m.At.Equal(mustMsg(t, b, dm, m.ID).At) {
				t.Fatalf("returned %v, stored %v", m.At, mustMsg(t, b, dm, m.ID).At)
			}
			// A message received in the same second lists after ours, live
			// and after a reopen alike.
			in := model.Message{ID: "in", ChatID: dm, SenderID: "peer@s.whatsapp.net", At: m.At, Kind: model.KindText, Text: "x"}
			seedRow(t, b, in)
			got := mustMsg(t, b, dm, "in")
			if !model.CursorOf(m).Before(model.CursorOf(got)) {
				t.Fatalf("own %v/%d lists after the later arrival %v/%d", m.At, m.Seq, got.At, got.Seq)
			}
		})
	}
}

// A pin notice dated by the clock (no server time) is whole seconds too:
// it is listed live with the stamp it is stored with.
func TestPinNoticeStampWholeSeconds(t *testing.T) {
	b, g, clk, _ := newActionFake(t)
	clk.mu.Lock()
	clk.t = time.Date(2026, 12, 13, 16, 9, 8, 734_000_000, time.UTC)
	clk.mu.Unlock()
	seed(t, b, actDM, actDM, "m1", clk.now().Add(-time.Hour), "pin me")
	g.send = func(_ context.Context, _ types.JID, _ *waE2E.Message, ex whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		return whatsmeow.SendResponse{ID: ex.ID}, nil // no server time
	}
	if err := b.PinMessage(context.Background(), actDM, "m1", true); err != nil {
		t.Fatal(err)
	}
	news := ofType(drain(b), model.EventNewMessage)
	if len(news) != 1 || news[0].Message == nil || news[0].Message.Kind != model.KindPinNotice || news[0].Message.At.Nanosecond() != 0 {
		t.Fatalf("pin notice %+v, want a whole-second stamp", news)
	}
}
