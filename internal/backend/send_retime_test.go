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

// Real account (2026-12-13): the computer's clock was ~95 s behind the
// server and no fresh server-clock sample existed (no message received in
// the last 30 min), so a forward to the open chat was stamped with the
// local 16:08 and listed ABOVE the message it forwarded (16:09). The
// acknowledgement moved the stored row to 16:10:43 and the chat preview
// followed, but the timeline never heard of it: only the text composer
// applies a send's result, while forwards, media, polls and contact cards
// rely on events. A send now
//   - is never stamped before the chat's newest stored message,
//   - publishes the acknowledged time as EventMessageUpdate, and
//   - teaches the server clock the acknowledged time.
func TestForwardRetimeReachesTimeline(t *testing.T) {
	b, fk := newPairedFake(t)
	local := time.Date(2026, 12, 13, 16, 9, 8, 0, time.Local)
	const skew = 95 * time.Second
	b.now = func() time.Time { return local }
	orig := ownRow(dm, "orig", local.Add(skew).Add(-70*time.Second), "hello") // 16:09:33 server
	seedRow(t, b, orig)
	ack := local.Add(skew) // 16:10:43
	fk.send = func(_ context.Context, _ types.JID, _ *waE2E.Message, extra whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		return whatsmeow.SendResponse{ID: extra.ID, Timestamp: ack}, nil
	}
	waitTasks(b)
	drain(b)
	out, err := b.ForwardMessage(context.Background(), dm, "orig", []string{dm})
	if err != nil || len(out) != 1 {
		t.Fatalf("forward %+v %v", out, err)
	}
	evs := drain(b)
	news := ofType(evs, model.EventNewMessage)
	if len(news) != 1 || news[0].Message == nil {
		t.Fatalf("pending echo %+v", news)
	}
	if pending := news[0].Message; model.CursorOf(*pending).Before(model.CursorOf(mustMsg(t, b, dm, "orig"))) {
		t.Fatalf("pending echo at %v sorts before the forwarded original at %v", pending.At, orig.At)
	}
	ups := ofType(evs, model.EventMessageUpdate)
	if len(ups) != 1 || ups[0].Message == nil || ups[0].Message.ID != out[0].ID || ups[0].ChatID != dm ||
		!ups[0].Message.At.Equal(ack) || ups[0].Message.Status != model.StatusSent || ups[0].Message.Text != "hello" {
		t.Fatalf("retime update %+v", ups)
	}
	if got := mustMsg(t, b, dm, out[0].ID); got.At.Unix() != ack.Unix() || !out[0].At.Equal(ack) {
		t.Fatalf("stored %v returned %v, want %v", got.At, out[0].At, ack)
	}
	// The acknowledgement was a clock sample: the next send is stamped
	// with the server estimate from the start, and needs no retime.
	if now := b.serverNow(); now.Sub(local.Add(skew)) > time.Second || now.Before(local.Add(skew)) {
		t.Fatalf("serverNow %v after the ack, want %v", now, local.Add(skew))
	}
	local = local.Add(10 * time.Second)
	ack = local.Add(skew)
	m, err := b.SendText(context.Background(), dm, "next")
	if err != nil {
		t.Fatal(err)
	}
	evs = drain(b)
	if news := ofType(evs, model.EventNewMessage); len(news) != 1 || !news[0].Message.At.Equal(ack) {
		t.Fatalf("second pending echo %+v, want %v", news, ack)
	}
	if ups := ofType(evs, model.EventMessageUpdate); len(ups) != 0 || !m.At.Equal(ack) {
		t.Fatalf("an on-time send was retimed: %+v (at %v)", ups, m.At)
	}
}

// The clamp only lifts a stamp to the newest stored message: a chat
// whose newest message is older keeps the server estimate, an empty chat
// too, and a newest message implausibly far ahead (a corrupt row) is
// ignored.
func TestSendStampNotBeforeNewest(t *testing.T) {
	local := time.Date(2026, 12, 13, 16, 9, 8, 0, time.Local)
	for _, tc := range []struct {
		name   string
		newest time.Duration // offset of the newest stored message from local; 0 = none
		want   time.Duration
	}{
		{"empty chat", 0, 0},
		{"older newest", -time.Hour, 0},
		{"newer newest", 70 * time.Second, 70 * time.Second},
		{"same second", time.Second / 2, 0},
		{"implausibly far ahead", maxClockSkew + time.Hour, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, fk := newPairedFake(t)
			b.now = func() time.Time { return local }
			if tc.newest != 0 {
				seedRow(t, b, ownRow(dm, "newest", local.Add(tc.newest), "x"))
			}
			fk.send = func(_ context.Context, _ types.JID, _ *waE2E.Message, extra whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
				return whatsmeow.SendResponse{ID: extra.ID}, nil // no server time
			}
			waitTasks(b)
			drain(b)
			if _, err := b.SendText(context.Background(), dm, "hi"); err != nil {
				t.Fatal(err)
			}
			news := ofType(drain(b), model.EventNewMessage)
			want := local.Add(tc.want).Truncate(time.Second)
			if tc.want == 0 {
				want = local
			}
			if len(news) != 1 || news[0].Message.At.Unix() != want.Unix() {
				t.Fatalf("pending echo %+v, want %v", news, want)
			}
		})
	}
}

// A failed send publishes no retime and learns nothing about the clock.
func TestFailedSendNoRetime(t *testing.T) {
	b, fk := newPairedFake(t)
	local := time.Date(2026, 12, 13, 16, 9, 8, 0, time.Local)
	b.now = func() time.Time { return local }
	fk.send = func(_ context.Context, _ types.JID, _ *waE2E.Message, extra whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		return whatsmeow.SendResponse{ID: extra.ID, Timestamp: local.Add(time.Hour)}, context.DeadlineExceeded
	}
	waitTasks(b)
	drain(b)
	if _, err := b.SendText(context.Background(), dm, "hi"); err == nil {
		t.Fatal("send succeeded")
	}
	if ups := ofType(drain(b), model.EventMessageUpdate); len(ups) != 0 {
		t.Fatalf("failed send retimed: %+v", ups)
	}
	if !b.serverNow().Equal(local) {
		t.Fatalf("serverNow %v learnt from a failed send", b.serverNow())
	}
}

// A send acknowledgement is never offline backlog: it counts while the
// backlog is being delivered, when a message's stamp does not.
func TestAckSampleDuringOfflineSync(t *testing.T) {
	c := newServerClock()
	local := time.Date(2026, 12, 13, 16, 9, 8, 0, time.UTC)
	c.startOfflineSync(local)
	c.observe(local.Add(-time.Hour), local.Add(time.Second)) // backlog: skipped
	if d := c.offset(local.Add(time.Second)); d != 0 {
		t.Fatalf("backlog sample counted: %v", d)
	}
	c.observeAck(local.Add(95*time.Second), local.Add(2*time.Second))
	if d := c.offset(local.Add(2 * time.Second)); d != 93*time.Second {
		t.Fatalf("ack offset %v, want 93s", d)
	}
	c.observeAck(time.Time{}, local) // no server time: nothing
	c.observeAck(local.Add(48*time.Hour), local)
	if d := c.offset(local.Add(2 * time.Second)); d != 93*time.Second {
		t.Fatalf("offset %v after unusable acks", d)
	}
}

// The retime carries the stored message, not the pre-send copy: a field
// changed between the echo and the acknowledgement (starred meanwhile on
// another device) is not reverted in the timeline, which merges only
// status, sequence, sender and aux data from the copy it shows.
func TestRetimeCarriesStoredMessage(t *testing.T) {
	b, fk := newPairedFake(t)
	local := time.Date(2026, 12, 13, 16, 9, 8, 0, time.Local)
	b.now = func() time.Time { return local }
	ack := local.Add(95 * time.Second)
	fk.send = func(_ context.Context, chat types.JID, _ *waE2E.Message, extra whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		if err := b.applyStar(chat.String(), extra.ID, true, local); err != nil {
			t.Error(err)
		}
		return whatsmeow.SendResponse{ID: extra.ID, Timestamp: ack}, nil
	}
	waitTasks(b)
	drain(b)
	m, err := b.SendText(context.Background(), dm, "hi")
	if err != nil {
		t.Fatal(err)
	}
	var retime *model.Message
	for _, u := range ofType(drain(b), model.EventMessageUpdate) {
		if u.Message != nil && u.Message.ID == m.ID && u.Message.At.Equal(ack) {
			retime = u.Message
		}
	}
	if retime == nil || !retime.Starred || retime.Status != model.StatusSent || retime.Text != "hi" || retime.Seq == 0 {
		t.Fatalf("retime %+v", retime)
	}
}
