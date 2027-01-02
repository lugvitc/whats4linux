package backend

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
	"github.com/lugvitc/whats4linux/shared/socket"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	wasocket "go.mau.fi/whatsmeow/socket"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

// A1: a history batch is applied in two passes, so an edit or revoke listed
// before its target still lands.
func TestHistorySyncOrderIndependent(t *testing.T) {
	b, _ := newTestBackend(t)
	edit := &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(),
		Key: mkey("m1"), EditedMessage: text("*fixed*")}}
	revoke := &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_REVOKE.Enum(), Key: mkey("m2")}}
	b.handleEvent(&events.HistorySync{Data: &waHistorySync.HistorySync{
		SyncType: waHistorySync.HistorySync_RECENT.Enum(),
		Conversations: []*waHistorySync.Conversation{{ID: proto.String(dm), Messages: []*waHistorySync.HistorySyncMsg{
			webMsg("e1", dm, false, t0.Unix()+20, edit), // newest first, as phones send them
			webMsg("d1", dm, false, t0.Unix()+10, revoke),
			webMsg("m2", dm, false, t0.Unix()+5, text("secret")),
			webMsg("m1", dm, false, t0.Unix(), text("typo")),
		}}},
	}})
	if m := mustMsg(t, b, dm, "m1"); m.Text != "fixed" || !m.Edited || len(m.Entities) != 1 {
		t.Fatalf("edit before original lost: %+v", m)
	}
	if m := mustMsg(t, b, dm, "m2"); !m.Deleted || m.Text != "" {
		t.Fatalf("revoke before original lost: %+v", m)
	}
}

// A2: in groups one member's read/played receipt only proves delivery.
func TestGroupReceiptsCapAtDelivered(t *testing.T) {
	b, _ := newTestBackend(t)
	b.handleEvent(msgEvent(group, "777@s.whatsapp.net", "g1", true, t0, text("to group")))
	b.handleEvent(msgEvent(dm, "777@s.whatsapp.net", "d1", true, t0, text("to dm")))
	drain(b)
	rcpt := func(chat, id string, typ types.ReceiptType) *events.Receipt {
		return &events.Receipt{MessageSource: types.MessageSource{Chat: jid(chat), Sender: jid("444@s.whatsapp.net")},
			MessageIDs: []string{id}, Type: typ}
	}
	b.handleEvent(rcpt(group, "g1", types.ReceiptTypeRead))
	b.handleEvent(rcpt(group, "g1", types.ReceiptTypePlayed))
	b.handleEvent(rcpt(dm, "d1", types.ReceiptTypeRead))
	if m := mustMsg(t, b, group, "g1"); m.Status != model.StatusDelivered {
		t.Fatalf("group status %v, want delivered", m.Status)
	}
	if m := mustMsg(t, b, dm, "d1"); m.Status != model.StatusRead {
		t.Fatalf("direct status %v, want read", m.Status)
	}
	evs := dropType(drain(b), model.EventReceipt) // per-recipient receipts are M3's
	if len(evs) != 2 || evs[0].NewStatus != model.StatusDelivered || evs[1].NewStatus != model.StatusRead {
		t.Fatalf("status events %+v (the played receipt changed nothing)", evs)
	}
}

func TestReceiptStatusIn(t *testing.T) {
	for _, k := range []model.ChatKind{model.ChatGroup, model.ChatCommunity, model.ChatBroadcast} {
		for st, want := range map[model.MessageStatus]model.MessageStatus{
			model.StatusRead: model.StatusDelivered, model.StatusPlayed: model.StatusDelivered,
			model.StatusDelivered: model.StatusDelivered, model.StatusFailed: model.StatusFailed,
		} {
			if got := receiptStatusIn(k, st); got != want {
				t.Errorf("kind %v status %v -> %v", k, st, got)
			}
		}
	}
	if receiptStatusIn(model.ChatDirect, model.StatusPlayed) != model.StatusPlayed {
		t.Error("direct chats are not capped")
	}
}

// A5: only a message's own sender may edit or revoke it.
func TestSpoofedEditRevokeIgnored(t *testing.T) {
	b, _ := newTestBackend(t)
	b.handleEvent(msgEvent(group, "444@s.whatsapp.net", "m1", false, t0, text("mine")))
	b.handleEvent(msgEvent(group, "777@s.whatsapp.net", "own", true, t0, text("ours")))
	drain(b)
	edit := func(target, body string) *waE2E.Message {
		return &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(),
			Key: mkey(target), EditedMessage: text(body)}}
	}
	revoke := func(target string) *waE2E.Message {
		return &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_REVOKE.Enum(), Key: mkey(target)}}
	}
	// Another member tries to edit and delete m1; anyone else tries our message.
	b.handleEvent(msgEvent(group, "555@s.whatsapp.net", "x1", false, t0, edit("m1", "hacked")))
	b.handleEvent(msgEvent(group, "555@s.whatsapp.net", "x2", false, t0, revoke("m1")))
	b.handleEvent(msgEvent(group, "444@s.whatsapp.net", "x3", false, t0, edit("own", "hacked")))
	b.handleEvent(msgEvent(group, "444@s.whatsapp.net", "x4", false, t0, revoke("own")))
	if evs := drain(b); len(evs) != 0 {
		t.Fatalf("spoofed ops published %+v", evs)
	}
	if m := mustMsg(t, b, group, "m1"); m.Text != "mine" || m.Deleted {
		t.Fatalf("spoofed op applied: %+v", m)
	}
	if m := mustMsg(t, b, group, "own"); m.Text != "ours" || m.Deleted {
		t.Fatalf("spoofed op on our message applied: %+v", m)
	}
	// The real sender (through its LID) and our own devices may.
	b.lids = newFakeLIDs("444", "444") // irrelevant mapping; sender is PN
	b.handleEvent(msgEvent(group, "444:2@s.whatsapp.net", "y1", false, t0, edit("m1", "edited")))
	b.handleEvent(msgEvent(group, "777:5@s.whatsapp.net", "y2", true, t0, revoke("own")))
	if m := mustMsg(t, b, group, "m1"); m.Text != "edited" {
		t.Fatalf("sender's edit rejected: %+v", m)
	}
	if m := mustMsg(t, b, group, "own"); !m.Deleted {
		t.Fatalf("own revoke rejected: %+v", m)
	}
}

func TestSameAuthor(t *testing.T) {
	msg := func(sender string, fromMe bool) model.Message { return model.Message{SenderID: sender, FromMe: fromMe} }
	cases := []struct {
		orig, by model.Message
		want     bool
	}{
		{msg("1@s.whatsapp.net", false), msg("1@s.whatsapp.net", false), true},
		{msg("111@lid", false), msg("999@s.whatsapp.net", false), true}, // stored LID, now-known PN
		{msg("1@s.whatsapp.net", false), msg("2@s.whatsapp.net", false), false},
		{msg("", false), msg("", false), false},
		{msg("1@s.whatsapp.net", false), msg("", false), false},
		{msg("me@s.whatsapp.net", true), msg("other@s.whatsapp.net", true), true}, // any own device
		{msg("me@s.whatsapp.net", true), msg("me@s.whatsapp.net", false), false},
		{msg("1@s.whatsapp.net", false), msg("1@s.whatsapp.net", true), false},
	}
	for i, c := range cases {
		if got := sameAuthor(c.orig, c.by, testCanon); got != c.want {
			t.Errorf("case %d: sameAuthor = %v", i, got)
		}
	}
}

// A4: a chat list refresh that finds the buffer full is delivered later.
func TestRefreshNeverDropped(t *testing.T) {
	p := newPublisher(1, nil)
	p.retryEvery = time.Millisecond
	p.refreshGap = 0 // the minimum gap has its own test (TestRefreshStormGuard)
	p.publish(ev("fill"))
	if p.publish(model.Event{Type: model.EventChatListRefresh}) || p.publish(model.Event{Type: model.EventChatListRefresh}) {
		t.Fatal("refresh into a full buffer reported delivery")
	}
	<-p.events() // room again: the timer delivers one (coalesced) refresh
	select {
	case got := <-p.events():
		if got.Type != model.EventChatListRefresh {
			t.Fatalf("got %+v", got)
		}
	case <-time.After(time.Second):
		t.Fatal("pending refresh never delivered")
	}
	// Flushed ahead of the next event when that one is published.
	p.retryEvery = time.Hour
	p.publish(ev("fill"))
	p.publish(model.Event{Type: model.EventChatListRefresh})
	<-p.events()
	if !p.publish(ev("next")) {
		// The flushed refresh took the only slot; "next" is dropped.
		if got := <-p.events(); got.Type != model.EventChatListRefresh {
			t.Fatalf("got %+v", got)
		}
	} else {
		t.Fatal("refresh was not flushed first")
	}
	// The retry re-arms while the buffer stays full and stops at close.
	q := newPublisher(1, nil)
	q.retryEvery = time.Millisecond
	q.publish(ev("fill"))
	q.publish(model.Event{Type: model.EventChatListRefresh})
	time.Sleep(10 * time.Millisecond) // several retries find no room
	// A retry briefly clears the flag while it tries to send, so the flag
	// itself is not observed; the refresh must still arrive once there is
	// room again, which only a re-armed retry can deliver.
	<-q.events()
	select {
	case got := <-q.events():
		if got.Type != model.EventChatListRefresh {
			t.Fatalf("got %+v", got)
		}
	case <-time.After(time.Second):
		t.Fatal("pending refresh forgotten while the buffer is full")
	}
	q.close()
	time.Sleep(10 * time.Millisecond)
	if q.retrying.Load() {
		t.Fatal("retry timer still armed after close")
	}
}

// A7: unsupported payloads are stored quietly (and hidden); protocol side
// data is skipped.
func TestUnsupportedIsQuiet(t *testing.T) {
	b, rec := newTestBackend(t)
	b.SetWindowFocused(false)
	b.handleEvent(msgEvent(dm, dm, "u1", false, t0, &waE2E.Message{ProductMessage: &waE2E.ProductMessage{}}))
	for i, m := range []*waE2E.Message{
		{EncReactionMessage: &waE2E.EncReactionMessage{}},
		{EncEventResponseMessage: &waE2E.EncEventResponseMessage{}},
		{EncCommentMessage: &waE2E.EncCommentMessage{}},
		{CallLogMesssage: &waE2E.CallLogMessage{}},
		{PlaceholderMessage: &waE2E.PlaceholderMessage{}},
		{SecretEncryptedMessage: &waE2E.SecretEncryptedMessage{}},
		{MessageHistoryBundle: &waE2E.MessageHistoryBundle{}},
		{StatusNotificationMessage: &waE2E.StatusNotificationMessage{}},
	} {
		if got := convert(info(dm, dm, false), m, nil); got.op != opSkip {
			t.Errorf("noise %d converted to %v", i, got.op)
		}
		b.handleEvent(msgEvent(dm, dm, fmt.Sprint("n", i), false, t0, m))
	}
	waitTasks(b)
	// Hidden (store.Hidden): the chat reads as one without messages.
	if c := mustChat(t, b, dm); c.Unread != 0 || !c.LastAt.IsZero() || c.LastKind == model.KindUnsupported {
		t.Fatalf("chat %+v", c)
	}
	if rec.count() != 0 {
		t.Fatalf("unsupported message notified: %+v", rec.calls)
	}
	if ok, _ := b.st().HasMessage(dm, "n0"); ok {
		t.Fatal("noise stored")
	}
}

// fakeLogin counts QR flows.
type fakeLogin struct {
	waClient  // everything but the login methods
	mu        sync.Mutex
	connected bool
	qrCalls   int
	ch        chan whatsmeow.QRChannelItem
	connErr   error
	qrErr     error
	disc      int
	block     bool          // ConnectContext blocks until its context ends
	dialing   chan struct{} // closed when a blocking ConnectContext starts
}

func (f *fakeLogin) GetQRChannel(context.Context) (<-chan whatsmeow.QRChannelItem, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.qrErr != nil {
		return nil, f.qrErr
	}
	if f.connected {
		return nil, whatsmeow.ErrQRAlreadyConnected
	}
	f.qrCalls++
	f.ch = make(chan whatsmeow.QRChannelItem, 4)
	return f.ch, nil
}
func (f *fakeLogin) ConnectContext(ctx context.Context) error {
	if f.block {
		if f.dialing != nil {
			close(f.dialing)
		}
		<-ctx.Done() // a dial that only ends when cancelled
		return ctx.Err()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.connErr != nil {
		return f.connErr
	}
	f.connected = true
	return nil
}
func (f *fakeLogin) IsConnected() bool { f.mu.Lock(); defer f.mu.Unlock(); return f.connected }
func (f *fakeLogin) Disconnect()       { f.mu.Lock(); defer f.mu.Unlock(); f.connected = false; f.disc++ }

// B1: a second Login while the QR flow runs is a no-op.
func TestLoginSingleQRFlow(t *testing.T) {
	b, _ := newTestBackend(t)
	fl := &fakeLogin{waClient: b.client()}
	setClient(b, fl)
	ctx := context.Background()
	if err := b.Login(ctx); err != nil {
		t.Fatal(err)
	}
	if err := b.Login(ctx); err != nil {
		t.Fatalf("second Login: %v", err)
	}
	if fl.qrCalls != 1 {
		t.Fatalf("QR flows %d", fl.qrCalls)
	}
	fl.ch <- whatsmeow.QRChannelItem{Event: whatsmeow.QRChannelEventCode, Code: "c1"}
	fl.ch <- whatsmeow.QRChannelTimeout
	close(fl.ch)
	waitTasks(b)
	evs := drain(b)
	if len(evs) != 2 || evs[0].QR != "c1" || evs[1].Status != model.LoginTimeout {
		t.Fatalf("login events %+v", evs)
	}
	// The flow ended with the socket still up: a new Login drops it first.
	if err := b.Login(ctx); err != nil {
		t.Fatalf("Login after timeout: %v", err)
	}
	if fl.qrCalls != 2 || fl.disc != 1 {
		t.Fatalf("restart: qr %d disconnects %d", fl.qrCalls, fl.disc)
	}
	b.cancel() // ends the running flow
	waitTasks(b)
	fl.Disconnect()
	fl.qrErr = errors.New("boom")
	if err := b.Login(ctx); err == nil {
		t.Fatal("QR channel error swallowed")
	}
	fl.qrErr, fl.connErr = nil, errors.New("no network")
	if err := b.Login(ctx); err == nil {
		t.Fatal("connect error swallowed")
	}
}

// The window asks before it opens, so the answer needs no Login.
func TestLinked(t *testing.T) {
	b, _ := newTestBackend(t)
	if b.Linked() {
		t.Fatal("linked without a paired device")
	}
	b = newPairedOffline(t)
	if !b.Linked() {
		t.Fatal("a paired device is not linked")
	}
	if evs := drain(b); len(evs) != 0 {
		t.Fatalf("asking sent events: %+v", evs)
	}
	_ = b.Close()
	if b.Linked() {
		t.Fatal("linked after Close")
	}
	if new(Backend).Linked() {
		t.Fatal("linked without a session")
	}
}

func TestLoginPairedUsesConnect(t *testing.T) {
	b := newPairedOffline(t)
	fl := &fakeLogin{waClient: b.client()}
	setClient(b, fl)
	b.sleep = func(context.Context, time.Duration) bool { return true }
	if err := b.Login(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return fl.IsConnected() })
	if fl.qrCalls != 0 {
		t.Fatalf("paired login %+v", fl)
	}
	if evs := drain(b); len(evs) == 0 || evs[0].Status != model.LoginLoggedIn {
		t.Fatalf("events %+v", evs)
	}
	if err := b.Login(context.Background()); err != nil { // supervisor already running
		t.Fatal(err)
	}
	if evs := drain(b); len(evs) != 2 || evs[0].Status != model.LoginLoggedIn || evs[1].Status != model.LoginConnecting {
		t.Fatalf("repeated login events %+v", evs)
	}
}

// B2: failed fetches are retried; the pool runs at most 4 fetches at once.
func TestAvatarRetryAndPool(t *testing.T) {
	b, _ := newTestBackend(t)
	ctx := context.Background()
	var fail atomic.Bool
	fail.Store(true)
	png := testPNG(t, 2, 2)
	b.fetchAvatar = func(_ context.Context, jid string) (string, error) {
		if fail.Load() {
			return "", ErrNotReady
		}
		return b.st().SaveAvatar(jid, png, "image/png")
	}
	if p, _ := b.AvatarPath(ctx, dm); p != "" {
		t.Fatal("not cached yet")
	}
	waitTasks(b)
	b.avatarMu.Lock()
	queuedForRetry := b.avatarRetry[dm]
	b.avatarMu.Unlock()
	if !queuedForRetry {
		t.Fatal("offline failure not remembered for retry")
	}
	fail.Store(false)
	b.handleEvent(&events.Connected{})
	waitTasks(b)
	if p, err := b.AvatarPath(ctx, dm); err != nil || p == "" {
		t.Fatalf("retry after Connected: %q %v", p, err)
	}
	if evs := ofType(drain(b), model.EventPictureUpdate); len(evs) != 1 || evs[0].JID != dm {
		t.Fatalf("picture events %+v", evs)
	}

	// A user without an avatar is asked once per session.
	var calls atomic.Int32
	b.fetchAvatar = func(context.Context, string) (string, error) { calls.Add(1); return "", nil }
	for range 3 {
		_, _ = b.AvatarPath(ctx, "none@s.whatsapp.net")
		waitTasks(b)
	}
	if calls.Load() != 1 {
		t.Fatalf("no-avatar user fetched %d times", calls.Load())
	}
	// A failed fetch is not remembered as in flight: a later call asks again.
	calls.Store(0)
	b.fetchAvatar = func(context.Context, string) (string, error) { calls.Add(1); return "", errors.New("cdn") }
	_, _ = b.AvatarPath(ctx, "x@s.whatsapp.net")
	waitTasks(b)
	_, _ = b.AvatarPath(ctx, "x@s.whatsapp.net")
	waitTasks(b)
	if calls.Load() != 2 {
		t.Fatalf("failed fetch not asked again: %d", calls.Load())
	}

	var cur, peak atomic.Int32
	release := make(chan struct{})
	b.fetchAvatar = func(context.Context, string) (string, error) {
		n := cur.Add(1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		<-release
		cur.Add(-1)
		return "", nil
	}
	for i := range 50 {
		_, _ = b.AvatarPath(ctx, fmt.Sprintf("%d@s.whatsapp.net", 1000+i))
		_, _ = b.AvatarPath(ctx, fmt.Sprintf("%d@s.whatsapp.net", 1000+i)) // duplicate
	}
	time.Sleep(20 * time.Millisecond)
	close(release)
	waitTasks(b)
	if peak.Load() > avatarWorkers || peak.Load() == 0 {
		t.Fatalf("peak concurrent fetches %d", peak.Load())
	}
}

func TestAvatarQueueFullDropsRequest(t *testing.T) {
	b, _ := newTestBackend(t)
	b.avatarQueue = make(chan string) // unbuffered, and no workers started
	b.avatarOnce.Do(func() {})
	b.queueAvatar("a@s.whatsapp.net")
	b.queueAvatar("")
	b.avatarMu.Lock()
	defer b.avatarMu.Unlock()
	if len(b.avatarFetching) != 0 {
		t.Fatal("dropped request still marked in flight")
	}
}

// B3/B4/B-trim: sending stores a pending message first.
func TestSendPendingThenSent(t *testing.T) {
	b, fk := newPairedFake(t)
	var sent *waE2E.Message
	var sentID types.MessageID
	fk.send = func(_ context.Context, _ types.JID, m *waE2E.Message, extra whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		sent, sentID = m, extra.ID
		if got, err := b.st().Message(dm, extra.ID); err != nil || got.Status != model.StatusPending {
			t.Errorf("not stored pending before sending: %+v %v", got, err)
		}
		return whatsmeow.SendResponse{ID: extra.ID, Timestamp: time.Now()}, nil
	}
	m, err := b.SendText(context.Background(), dm, "  hi @15551234 *b*  ")
	if err != nil {
		t.Fatal(err)
	}
	if m.Status != model.StatusSent || m.ID != sentID || !m.FromMe || m.SenderID != "777@s.whatsapp.net" {
		t.Fatalf("returned %+v", m)
	}
	if sent.GetExtendedTextMessage().GetText() != "  hi @15551234 *b*  " {
		t.Fatalf("markup altered: %q", sent.GetExtendedTextMessage().GetText())
	}
	if got := sent.GetExtendedTextMessage().GetContextInfo().GetMentionedJID(); !reflect.DeepEqual(got, []string{"15551234@s.whatsapp.net"}) {
		t.Fatalf("mentions %v", got)
	}
	var mention bool
	for _, e := range m.Entities {
		mention = mention || e.Type == textfmt.Mention && e.Data == "15551234@s.whatsapp.net"
	}
	if !mention {
		t.Fatalf("no mention entity in %+v", m.Entities)
	}
	evs := drain(b)
	if len(evs) != 2 || evs[0].Type != model.EventNewMessage || evs[0].Message.Status != model.StatusPending ||
		evs[1].Type != model.EventMessageStatus || evs[1].NewStatus != model.StatusSent {
		t.Fatalf("events %+v", evs)
	}
	if got := mustMsg(t, b, dm, m.ID); got.Status != model.StatusSent {
		t.Fatalf("stored %v", got.Status)
	}
}

func TestSendDoesNotReachNetworkAfterStoreFailure(t *testing.T) {
	b, fk := newPairedFake(t)
	breakStore(t, b)
	fk.send = func(context.Context, types.JID, *waE2E.Message, whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		t.Fatal("sent message without a local copy")
		return whatsmeow.SendResponse{}, nil
	}
	if _, err := b.sendWithID(context.Background(), fk, jid(dm), text("hello"), "store-failed", sentFile{}); err == nil {
		t.Fatal("store failure was not reported")
	}
}

func TestSendFailureMarksFailed(t *testing.T) {
	b, fk := newPairedFake(t)
	fk.send = func(context.Context, types.JID, *waE2E.Message, whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		return whatsmeow.SendResponse{}, errors.New("socket closed")
	}
	m, err := b.SendText(context.Background(), dm, "x")
	if err == nil || m.Status != model.StatusFailed {
		t.Fatalf("failure: %+v %v", m, err)
	}
	if got := mustMsg(t, b, dm, m.ID); got.Status != model.StatusFailed {
		t.Fatalf("stored %v", got.Status)
	}
	evs := drain(b)
	if len(evs) != 2 || evs[1].NewStatus != model.StatusFailed {
		t.Fatalf("events %+v", evs)
	}
}

func TestInterruptedSendCanBeConfirmedAndRetried(t *testing.T) {
	b, fk := newPairedFake(t)
	fk.send = func(context.Context, types.JID, *waE2E.Message, whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		return whatsmeow.SendResponse{}, wasocket.ErrSocketClosed
	}
	m, err := b.SendText(context.Background(), dm, "x")
	if !errors.Is(err, model.ErrUnconfirmed) || m.Status != model.StatusUnconfirmed {
		t.Fatalf("uncertain send: %+v %v", m, err)
	}
	if got := mustMsg(t, b, dm, m.ID); got.Status != model.StatusUnconfirmed {
		t.Fatalf("stored status %v", got.Status)
	}
	b.handleEvent(&events.Receipt{MessageSource: types.MessageSource{Chat: jid(dm)}, MessageIDs: []string{m.ID}, Type: types.ReceiptTypeDelivered})
	if got := mustMsg(t, b, dm, m.ID); got.Status != model.StatusDelivered {
		t.Fatalf("receipt did not settle send: %v", got.Status)
	}
	if err := b.RetryMessage(context.Background(), dm, m.ID); !errors.Is(err, model.ErrNotAllowed) {
		t.Fatalf("allowed resend after delivery: %v", err)
	}
}

func TestHistoryEchoSettlesInterruptedSend(t *testing.T) {
	b, _ := newPairedFake(t)
	seedRow(t, b, model.Message{ID: "interrupted", ChatID: dm, SenderID: "777@s.whatsapp.net", FromMe: true, At: t0, Kind: model.KindText, Text: "old", Status: model.StatusUnconfirmed})
	b.handleEvent(&events.HistorySync{Data: &waHistorySync.HistorySync{SyncType: waHistorySync.HistorySync_RECENT.Enum(), Conversations: []*waHistorySync.Conversation{{ID: proto.String(dm), Messages: []*waHistorySync.HistorySyncMsg{webMsg("interrupted", dm, true, t0.Unix(), text("old"))}}}}})
	if got := mustMsg(t, b, dm, "interrupted"); got.Status != model.StatusRead {
		t.Fatalf("history did not settle send: %v", got.Status)
	}
}

func TestUnconfirmedReactionReturnsDistinctError(t *testing.T) {
	b, fk := newPairedFake(t)
	b.handleEvent(msgEvent(dm, dm, "target", false, t0, text("x")))
	fk.send = func(context.Context, types.JID, *waE2E.Message, whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		return whatsmeow.SendResponse{}, wasocket.ErrSocketClosed
	}
	if err := b.SendReaction(context.Background(), dm, dm, "target", "👍"); !errors.Is(err, model.ErrUnconfirmed) {
		t.Fatalf("reaction outcome: %v", err)
	}
}

func TestSendEarlyReceiptNotLost(t *testing.T) {
	b, fk := newPairedFake(t)
	fk.send = func(_ context.Context, chat types.JID, _ *waE2E.Message, extra whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		// The delivery receipt overtakes the send acknowledgement.
		b.handleEvent(&events.Receipt{MessageSource: types.MessageSource{Chat: chat}, MessageIDs: []string{extra.ID},
			Type: types.ReceiptTypeDelivered})
		return whatsmeow.SendResponse{ID: extra.ID}, nil
	}
	m, err := b.SendText(context.Background(), dm, "fast")
	if err != nil || m.Status != model.StatusDelivered {
		t.Fatalf("returned %+v %v", m, err)
	}
	evs := dropType(drain(b), model.EventReceipt) // per-recipient receipts are M3's
	if len(evs) != 2 || evs[1].NewStatus != model.StatusDelivered {
		t.Fatalf("events %+v (Sent must not be announced after Delivered)", evs)
	}
	// Reactions, pins and contact cards go through the same sender.
	b.handleEvent(msgEvent(dm, dm, "t1", false, t0, text("x")))
	if err := b.SendReaction(context.Background(), dm, dm, "t1", "👍"); err != nil {
		t.Fatal(err)
	}
	if err := b.PinMessage(context.Background(), dm, "t1", true); err != nil {
		t.Fatal(err)
	}
	if _, err := b.SendContact(context.Background(), dm, "Bob", "1"); err != nil {
		t.Fatal(err)
	}
}

func TestMentionJIDs(t *testing.T) {
	cases := map[string][]string{
		"hi @123 and @456":   {"123@s.whatsapp.net", "456@s.whatsapp.net"},
		"@123 @123":          {"123@s.whatsapp.net"},
		"mail a@123 x":       nil, // glued to a word
		"@123abc":            nil, // runs into a word
		"@ 1 @":              nil,
		"é@99":               nil,
		"(@42)":              {"42@s.whatsapp.net"},
		"":                   nil,
		"@7\n@8":             {"7@s.whatsapp.net", "8@s.whatsapp.net"},
		"cost 5@3 per item ": nil,
	}
	for in, want := range cases {
		if got := mentionJIDs(in); !reflect.DeepEqual(got, want) {
			t.Errorf("mentionJIDs(%q) = %v, want %v", in, got, want)
		}
	}
	if got := mergeMentions([]string{"a", "", "b"}, []string{"b", "c"}); !reflect.DeepEqual(got, []string{"a", "b", "c"}) {
		t.Errorf("mergeMentions = %v", got)
	}
}

// fakeTray is an in-memory tray socket.
type fakeTray struct {
	mu   sync.Mutex
	sent []string
}

func (f *fakeTray) SetCommandHandler(socket.CommandHandler) {}
func (f *fakeTray) Listen() error                           { return nil }
func (f *fakeTray) Serve() error                            { return errors.New("stopped") }
func (f *fakeTray) SendCommand(cmd string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, cmd)
	return nil
}
func (f *fakeTray) Close() error { return nil }

// B-tray: StartTray runs once; Close shuts the tray down.
func TestStartTrayOnce(t *testing.T) {
	b, _ := newTestBackend(t)
	tray := &fakeTray{}
	helpers := 0
	b.newTraySocket = func() (traySocket, error) { return tray, nil }
	b.startSystray = func([]string) error { helpers++; return errors.New("no helper binary") }
	if err := b.StartTray(nil); !errors.Is(err, ErrTrayHelper) {
		t.Fatalf("helper failure: %v", err)
	}
	if err := b.StartTray(nil); !errors.Is(err, ErrTrayStarted) {
		t.Fatalf("second StartTray: %v", err)
	}
	if helpers != 1 {
		t.Fatalf("helper started %d times", helpers)
	}
	withSettings(t)
	if err := b.SetNotificationsEnabled(false); err != nil {
		t.Fatal(err)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	tray.mu.Lock()
	defer tray.mu.Unlock()
	if !reflect.DeepEqual(tray.sent, []string{trayNotifStateOff, "shutdown"}) {
		t.Fatalf("tray commands %v", tray.sent)
	}
	b2, _ := newTestBackend(t)
	b2.newTraySocket = func() (traySocket, error) { return nil, errors.New("in use") }
	if err := b2.StartTray(nil); err == nil {
		t.Fatal("socket error swallowed")
	}
}

// B-canon: pin/archive toggles store under the canonical chat.
func TestTogglesCanonicalise(t *testing.T) {
	b, _ := newTestBackend(t)
	ctx := context.Background()
	if err := b.ToggleChatPin(ctx, "111@lid", true); err != nil {
		t.Fatal(err)
	}
	if err := b.ToggleChatArchive(ctx, "111:4@lid", true); err != nil {
		t.Fatal(err)
	}
	c := mustChat(t, b, "999@s.whatsapp.net")
	if !c.Pinned || !c.Archived {
		t.Fatalf("chat %+v", c)
	}
	if _, err := b.st().Chat("111@lid"); err == nil {
		t.Fatal("LID chat row created")
	}
}

// B-url: download errors never carry the (token-bearing) URL.
func TestFetchURLErrorsHideURL(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()
	for _, u := range []string{srv.URL + "/pic?oh=SECRET", "http://127.0.0.1:1/pic?oh=SECRET", "ftp://x/?oh=SECRET", "http://bad host/?oh=SECRET"} {
		_, _, err := fetchURL(context.Background(), u, 10)
		if err == nil || strings.Contains(err.Error(), "SECRET") {
			t.Errorf("%s: %v", u, err)
		}
	}
}
