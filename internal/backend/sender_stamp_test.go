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

// skewed teaches b's server clock that the server is skew ahead of the
// local clock and returns the server estimate.
func skewed(t *testing.T, b *Backend, skew time.Duration) time.Time {
	t.Helper()
	s := b.cur()
	serverClockHook(b, s, &events.OfflineSyncCompleted{})
	serverClockHook(b, s, &events.Message{Info: types.MessageInfo{Timestamp: b.clock().Add(skew)}})
	if got := b.serverNow(); !got.Equal(b.clock().Add(skew)) {
		t.Fatalf("serverNow %v", got)
	}
	return b.clock().Add(skew)
}

// Reactions, pins and their notices carry the estimated server time, like
// sends: other devices order them against their own with the server's
// clock, and a pin notice without a server time lists with the timeline.
func TestSenderStampsUseServerClock(t *testing.T) {
	b, _, _, sends := newActionFake(t)
	ctx := context.Background()
	server := skewed(t, b, 95*time.Second)
	seedRow(t, b, theirRow("t1", "hi"))
	drain(b)

	if err := b.React(ctx, actDM, "t1", "👍"); err != nil {
		t.Fatal(err)
	}
	if ms := sends.last(t).msg.GetReactionMessage().GetSenderTimestampMS(); ms != server.UnixMilli() {
		t.Fatalf("reaction stamped %d, want server %d", ms, server.UnixMilli())
	}
	if evs := ofType(drain(b), model.EventReaction); len(evs) != 1 || !evs[0].At.Equal(server) {
		t.Fatalf("reaction event %+v, want at %v", evs, server)
	}

	g := b.client().(*groupFakeWA)
	g.send = func(_ context.Context, to types.JID, msg *waE2E.Message, extra whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		sends.mu.Lock()
		defer sends.mu.Unlock()
		sends.sent = append(sends.sent, sentMsg{to, msg, extra})
		return whatsmeow.SendResponse{ID: extra.ID}, nil // the server gave no time
	}
	if err := b.PinMessage(ctx, actDM, "t1", true); err != nil {
		t.Fatal(err)
	}
	sent := sends.last(t)
	if ms := sent.msg.GetPinInChatMessage().GetSenderTimestampMS(); ms != server.UnixMilli() {
		t.Fatalf("pin stamped %d, want server %d", ms, server.UnixMilli())
	}
	ns := notices(t, b, actDM)
	if len(ns) != 1 || ns[0].At.Unix() != server.Unix() {
		t.Fatalf("pin notice %+v, want at %v", ns, server)
	}
}

// A poll vote carries the estimated server time as its sender time.
func TestPollVoteSenderStamp(t *testing.T) {
	b, _, _, _ := newActionFake(t)
	server := skewed(t, b, -40*time.Second)
	if got := b.senderStampMS(); got != server.UnixMilli() {
		t.Fatalf("senderStampMS %d, want %d", got, server.UnixMilli())
	}
}
