package backend

import (
	"context"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// Real account (2026-12-12): a poll card first read 23:08, then 23:10.
// Votes never touch a message's time (none were stored for it); the
// computer's clock was 1 min 47 s behind (timedatectl: not synchronised),
// so the pending echo carried the local 23:08 and the send acknowledgement
// moved it to the server's 23:10:35. A sent message is now stamped with
// the estimated server time (serverNow) from the start.
func TestSendStampsEstimatedServerTime(t *testing.T) {
	b, fk := newPairedFake(t)
	local := time.Date(2026, 12, 12, 23, 8, 48, 0, time.Local)
	const skew = 107 * time.Second // the computer is behind the server
	b.now = func() time.Time { return local }
	s := b.cur()
	serverClockHook(b, s, &events.OfflineSyncCompleted{})
	serverClockHook(b, s, &events.Message{Info: types.MessageInfo{Timestamp: local.Add(skew)}})
	server := local.Add(skew).Add(time.Second) // acknowledged a second later
	fk.send = func(_ context.Context, _ types.JID, _ *waE2E.Message, extra whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		return whatsmeow.SendResponse{ID: extra.ID, Timestamp: server}, nil
	}
	waitTasks(b)
	drain(b)
	m, err := b.SendPoll(context.Background(), group, model.NewPoll{Question: "t", Options: []string{"a", "b"}, SelectableCount: 1})
	if err != nil {
		t.Fatal(err)
	}
	evs := ofType(drain(b), model.EventNewMessage)
	if len(evs) != 1 || evs[0].Message == nil {
		t.Fatalf("pending echo %+v", evs)
	}
	if pending := evs[0].Message.At; !pending.Equal(local.Add(skew)) {
		t.Fatalf("pending echo at %v, want the server estimate %v (local %v)", pending, local.Add(skew), local)
	}
	if pending, got := local.Add(skew), m.At; pending.Format("15:04") != got.Format("15:04") {
		t.Fatalf("shown time moved %s -> %s", pending.Format("15:04"), got.Format("15:04"))
	}
	if !m.At.Equal(server) || mustMsg(t, b, group, m.ID).At.Unix() != server.Unix() {
		t.Fatalf("acknowledged at %v, stored %v", m.At, mustMsg(t, b, group, m.ID).At)
	}
}
