package backend

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

// Two edits of one message in a batch: the newest text wins whatever the
// order of the batch.
func TestHistoryEditsAppliedOldestFirst(t *testing.T) {
	b, _ := newTestBackend(t)
	edit := func(body string) *waE2E.Message {
		return &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(),
			Key: mkey("m1"), EditedMessage: text(body)}}
	}
	b.handleEvent(&events.HistorySync{Data: &waHistorySync.HistorySync{
		SyncType: waHistorySync.HistorySync_RECENT.Enum(),
		Conversations: []*waHistorySync.Conversation{{ID: proto.String(dm), Messages: []*waHistorySync.HistorySyncMsg{
			webMsg("e2", dm, false, t0.Unix()+20, edit("second")), // newest edit listed first
			webMsg("m1", dm, false, t0.Unix(), text("original")),
			webMsg("e1", dm, false, t0.Unix()+10, edit("first")),
		}}},
	}})
	if m := mustMsg(t, b, dm, "m1"); m.Text != "second" {
		t.Fatalf("text %q, want the newest edit", m.Text)
	}
}

// A fetch that fails while online is not retried for avatarBackoff; an
// offline failure keeps the retry after Connected.
func TestAvatarBackoffAfterOnlineFailure(t *testing.T) {
	b, _ := newTestBackend(t)
	ctx := context.Background()
	now := t0
	b.now = func() time.Time { return now }
	b.connected = func() bool { return true }
	var calls atomic.Int32
	b.fetchAvatar = func(context.Context, string) (string, error) { calls.Add(1); return "", errors.New("cdn 500") }
	for range 3 {
		_, _ = b.AvatarPath(ctx, dm)
		waitTasks(b)
	}
	if calls.Load() != 1 {
		t.Fatalf("fetched %d times within the backoff", calls.Load())
	}
	b.avatarMu.Lock()
	retry := b.avatarRetry[dm]
	b.avatarMu.Unlock()
	if retry {
		t.Fatal("online failure queued for the Connected retry")
	}
	now = now.Add(avatarBackoff + time.Second)
	_, _ = b.AvatarPath(ctx, dm)
	waitTasks(b)
	if calls.Load() != 2 {
		t.Fatalf("not fetched again after the backoff: %d", calls.Load())
	}
	// A picture change clears the backoff at once.
	b.refreshAvatar(dm, false)
	waitTasks(b)
	if calls.Load() != 3 {
		t.Fatalf("picture change did not refetch: %d", calls.Load())
	}
	// Offline failures are not backed off but retried after Connected.
	b.connected = func() bool { return false }
	b.fetchAvatar = func(context.Context, string) (string, error) { calls.Add(1); return "", errors.New("timeout") }
	_, _ = b.AvatarPath(ctx, "off@s.whatsapp.net")
	waitTasks(b)
	b.avatarMu.Lock()
	_, backedOff := b.avatarFailed["off@s.whatsapp.net"]
	retry = b.avatarRetry["off@s.whatsapp.net"]
	b.avatarMu.Unlock()
	if backedOff || !retry {
		t.Fatalf("offline failure: backoff %v retry %v", backedOff, retry)
	}
	b.fetchAvatar = func(_ context.Context, jid string) (string, error) {
		return b.store.SaveAvatar(jid, testPNG(t, 2, 2), "image/png")
	}
	b.handleEvent(&events.Connected{})
	waitTasks(b)
	if p, _ := b.AvatarPath(ctx, "off@s.whatsapp.net"); p == "" {
		t.Fatal("offline failure not retried after Connected")
	}
	if evs := ofType(drain(b), model.EventPictureUpdate); len(evs) != 1 {
		t.Fatalf("picture events %+v", evs)
	}
}
