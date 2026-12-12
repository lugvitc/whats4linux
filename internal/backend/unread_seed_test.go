package backend

import (
	"context"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

// withUnread sets a conversation's unread count.
func withUnread(c *waHistorySync.Conversation, n uint32) *waHistorySync.Conversation {
	c.UnreadCount = proto.Uint32(n)
	return c
}

// syncOf wraps conversations in a history sync of type st.
func syncOf(st waHistorySync.HistorySync_HistorySyncType, convs ...*waHistorySync.Conversation) *events.HistorySync {
	return &events.HistorySync{Data: &waHistorySync.HistorySync{SyncType: st.Enum(), Conversations: convs}}
}

func wantUnread(t *testing.T, b *Backend, chat string, n int) {
	t.Helper()
	if c := mustChat(t, b, chat); c.Unread != n {
		t.Fatalf("%s unread %d, want %d", chat, c.Unread, n)
	}
}

// Fix 2: a live message after the seed raised the count; a later chunk
// with zero cannot lower it.
func TestSeedLiveAfterSeedKeepsCount(t *testing.T) {
	b, _ := newTestBackend(t)
	const a = "701@s.whatsapp.net"
	b.handleEvent(historySync(withUnread(conversation(a, webMsg("h1", a, false, t0.Unix(), text("old"))), 2)))
	wantUnread(t, b, a, 2)
	b.handleEvent(msgEvent(a, a, "l1", false, t0.Add(time.Hour), text("live")))
	wantUnread(t, b, a, 3)
	b.handleEvent(historySync(withUnread(conversation(a), 0)))
	wantUnread(t, b, a, 3)

	// The coordinator's case: nothing seeded (zero for an unknown chat
	// creates no row), a live message counts 1, a later zero keeps it.
	const z = "702@s.whatsapp.net"
	b.handleEvent(historySync(withUnread(conversation(z), 0)))
	if _, err := b.st().Chat(z); err == nil {
		t.Fatal("zero seed created a row")
	}
	b.handleEvent(msgEvent(z, z, "l2", false, t0.Add(time.Hour), text("live")))
	wantUnread(t, b, z, 1)
	b.handleEvent(historySync(withUnread(conversation(z), 0)))
	wantUnread(t, b, z, 1)
}

// Fix 2: a live message before the first seed: the seed may raise the
// count (the phone counted older unread messages) but never lower it.
func TestSeedNeverLowersLiveCount(t *testing.T) {
	b, _ := newTestBackend(t)
	const up, down = "703@s.whatsapp.net", "704@s.whatsapp.net"
	for _, c := range []string{up, down} {
		b.handleEvent(msgEvent(c, c, "l-"+c, false, t0, text("live")))
		b.handleEvent(msgEvent(c, c, "m-"+c, false, t0.Add(time.Second), text("live")))
		wantUnread(t, b, c, 2)
	}
	drain(b)
	b.handleEvent(historySync(withUnread(conversation(up), 6), withUnread(conversation(down), 1)))
	wantUnread(t, b, up, 6)
	wantUnread(t, b, down, 2)
	if evs := ofType(drain(b), model.EventChatListRefresh); len(evs) != 1 {
		t.Fatalf("refreshes %d, want 1 (only up changed)", len(evs))
	}
	// Seeded once: later chunks change neither.
	b.handleEvent(historySync(withUnread(conversation(up), 0), withUnread(conversation(down), 9)))
	wantUnread(t, b, up, 6)
	wantUnread(t, b, down, 2)
}

// Fix 2: a chat read here (MarkRead) or on another device (read-self
// receipt) stays read whatever a later chunk says, seeded before or not.
func TestSeedNeverUndoesRead(t *testing.T) {
	b, _ := newTestBackend(t)
	const seeded, unseeded, elsewhere = "705@s.whatsapp.net", "706@s.whatsapp.net", "707@s.whatsapp.net"
	b.handleEvent(historySync(withUnread(conversation(seeded), 4)))
	wantUnread(t, b, seeded, 4)
	if err := b.MarkRead(context.Background(), seeded, nil); err != nil {
		t.Fatal(err)
	}
	b.handleEvent(historySync(withUnread(conversation(seeded), 4)))
	wantUnread(t, b, seeded, 0)

	b.handleEvent(msgEvent(unseeded, unseeded, "u1", false, t0, text("hi")))
	if err := b.MarkRead(context.Background(), unseeded, nil); err != nil {
		t.Fatal(err)
	}
	b.handleEvent(historySync(withUnread(conversation(unseeded), 5)))
	wantUnread(t, b, unseeded, 0)

	b.handleEvent(msgEvent(elsewhere, elsewhere, "e1", false, t0, text("hi")))
	b.handleEvent(&events.Receipt{MessageSource: types.MessageSource{Chat: jid(elsewhere)},
		Type: types.ReceiptTypeReadSelf, MessageIDs: []string{"e1"}})
	b.handleEvent(historySync(withUnread(conversation(elsewhere), 3)))
	wantUnread(t, b, elsewhere, 0)
}

// Fix 2: only the pairing snapshot (INITIAL_BOOTSTRAP, RECENT) seeds.
func TestSeedOnlyFromPairingSnapshot(t *testing.T) {
	b, _ := newTestBackend(t)
	const boot = "708@s.whatsapp.net"
	b.handleEvent(syncOf(waHistorySync.HistorySync_INITIAL_BOOTSTRAP, withUnread(conversation(boot), 2)))
	wantUnread(t, b, boot, 2)
	for i, st := range []waHistorySync.HistorySync_HistorySyncType{
		waHistorySync.HistorySync_FULL, waHistorySync.HistorySync_PUSH_NAME,
		waHistorySync.HistorySync_INITIAL_STATUS_V3, waHistorySync.HistorySync_NON_BLOCKING_DATA,
		waHistorySync.HistorySync_ON_DEMAND,
	} {
		other := "71" + string(rune('0'+i)) + "@s.whatsapp.net"
		b.handleEvent(syncOf(st, withUnread(conversation(other), 5)))
		if c, err := b.st().Chat(other); err == nil && c.Unread != 0 {
			t.Fatalf("%v seeded %d", st, c.Unread)
		}
	}
}

// Fix 2: the marks belong to the session: Logout forgets them, and the
// active chat counts as read for the seed.
func TestUnreadMarksPerSession(t *testing.T) {
	b, _ := newTestBackend(t)
	const open = "720@s.whatsapp.net"
	b.SetActiveChat(open)
	b.handleEvent(historySync(withUnread(conversation(open), 4)))
	b.SetActiveChat("")
	b.handleEvent(historySync(withUnread(conversation(open), 4)))
	if _, err := b.st().Chat(open); err == nil {
		t.Fatal("seed applied to the chat that was open")
	}
	b.unreadMu.Lock()
	n := len(b.unreadMarks)
	b.unreadMu.Unlock()
	if n == 0 {
		t.Fatal("no marks recorded")
	}
	b.sessGate.Lock()
	b.forgetSession()
	b.sessGate.Unlock()
	if len(b.unreadMarks) != 0 {
		t.Fatalf("marks survive the session: %v", b.unreadMarks)
	}
	// A bare Backend (tests, nil map) records marks without panicking.
	bare := &Backend{}
	bare.markUnread("x", unreadSettled)
	if bare.unreadMarks["x"] != unreadSettled {
		t.Fatal("mark not recorded on a bare backend")
	}
}

// Fix 2: a store failure in the live path is reported and marks nothing.
func TestTouchChatStoreFailure(t *testing.T) {
	b, _ := newTestBackend(t)
	_ = b.st().Close()
	m := model.Message{ID: "x", ChatID: "730@s.whatsapp.net", At: t0}
	if err := b.touchChat(m, true); err == nil {
		t.Fatal("touch on a closed store succeeded")
	}
	if err := b.clearUnread(m.ChatID); err == nil {
		t.Fatal("clear on a closed store succeeded")
	}
	if len(b.unreadMarks) != 0 {
		t.Fatalf("failed writes left marks %v", b.unreadMarks)
	}
}

// Fix 3: a drop that races a refresh's send (after the refresh is queued,
// before publish returns) leaves a pending refresh behind.
func TestRefreshPendingSurvivesRacingDrop(t *testing.T) {
	p := newPublisher(1, nil)
	p.retryEvery = time.Hour // no retry timer interferes
	raced := false
	p.sent = func(ev model.Event) {
		if ev.Type == model.EventChatListRefresh && !raced {
			raced = true
			// The buffer (size 1) holds the refresh: this one drops.
			if p.publish(model.Event{Type: model.EventMessageStatus}) {
				t.Error("event fit a full buffer")
			}
		}
	}
	if !p.publish(model.Event{Type: model.EventChatListRefresh}) {
		t.Fatal("refresh not queued")
	}
	if !raced {
		t.Fatal("hook did not run")
	}
	if !p.refreshPending.Load() {
		t.Fatal("the racing drop's refresh was forgotten")
	}
	p.close()
}

// Fix 3: a refresh published into a full buffer stays pending.
func TestRefreshIntoFullBufferStaysPending(t *testing.T) {
	p := newPublisher(1, nil)
	p.retryEvery = time.Hour
	p.publish(model.Event{Type: model.EventMessageStatus})
	if p.publish(model.Event{Type: model.EventChatListRefresh}) {
		t.Fatal("refresh fit a full buffer")
	}
	if !p.refreshPending.Load() {
		t.Fatal("dropped refresh not pending")
	}
	p.close()
}

// Fix 4: once the server time moves a sent message, its chat is published
// with the server's time, so the sidebar's time and order follow.
func TestServerTimePublishesChatUpdate(t *testing.T) {
	b, fk := newPairedFake(t)
	server := time.Now().Add(-2 * time.Hour).Truncate(time.Second)
	fk.send = func(_ context.Context, _ types.JID, _ *waE2E.Message, extra whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		return whatsmeow.SendResponse{ID: extra.ID, Timestamp: server}, nil
	}
	drain(b)
	if _, err := b.SendText(context.Background(), dm, "hi"); err != nil {
		t.Fatal(err)
	}
	var got *model.Chat
	for _, ev := range ofType(drain(b), model.EventChatUpdate) {
		if ev.ChatID == dm {
			got = ev.Chat
		}
	}
	if got == nil || got.LastAt.Unix() != server.Unix() || got.LastMessage != "hi" {
		t.Fatalf("chat update %+v", got)
	}
}
