package backend

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/proto/waSyncAction"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"

	"github.com/lugvitc/whats4linux/internal/model"
)

// markEvt is a "mark chat as read/unread" app-state event; ts 0 = no range.
func markEvt(chat string, read bool, ts int64, full bool) *events.MarkChatAsRead {
	a := &waSyncAction.MarkChatAsReadAction{Read: proto.Bool(read)}
	if ts != 0 {
		a.MessageRange = &waSyncAction.SyncActionMessageRange{LastMessageTimestamp: proto.Int64(ts)}
	}
	return &events.MarkChatAsRead{JID: jid(chat), Action: a, FromFullSync: full}
}

// chatUpdates returns the EventChatUpdate events for chat.
func chatUpdates(evs []model.Event, chat string) []model.Event {
	var out []model.Event
	for _, e := range ofType(evs, model.EventChatUpdate) {
		if e.ChatID == chat {
			out = append(out, e)
		}
	}
	return out
}

// execRaw runs a statement on the data store's database through a second
// connection (to install failure triggers).
func execRaw(t *testing.T, b *Backend, stmt string) {
	t.Helper()
	db, err := sql.Open("sqlite3", b.paths.data)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(stmt); err != nil {
		t.Fatal(err)
	}
}

// seedChat stores one incoming message at `at` in chat and sets its count.
func seedChat(t *testing.T, b *Backend, chat string, at time.Time, unread int) {
	t.Helper()
	b.handleEvent(msgEvent(chat, chat, "m-"+chat, false, at, text("hi")))
	if err := b.st().SetUnread(chat, unread); err != nil {
		t.Fatal(err)
	}
	drain(b)
}

func TestMarkedUnreadSeedAndClear(t *testing.T) {
	b, _ := newTestBackend(t)
	const (
		marked  = "701@s.whatsapp.net" // known, marked on the phone with no count
		counted = "702@s.whatsapp.net" // known, marked with a count
		active  = "703@s.whatsapp.net" // the open chat: stays read
	)
	seedChat(t, b, marked, t0, 0)
	seedChat(t, b, counted, t0, 0)
	b.SetActiveChat(active)
	mc := conversation(marked)
	mc.MarkedAsUnread = proto.Bool(true)
	cc := conversation(counted)
	cc.MarkedAsUnread, cc.UnreadCount = proto.Bool(true), proto.Uint32(4)
	ac := conversation(active)
	ac.MarkedAsUnread = proto.Bool(true)
	b.handleEvent(historySync(mc, cc, ac))
	if c := mustChat(t, b, marked); !c.MarkedUnread || c.Unread != 0 {
		t.Fatalf("marked chat %+v", c)
	}
	if c := mustChat(t, b, counted); !c.MarkedUnread || c.Unread != 4 {
		t.Fatalf("counted chat unread=%d marked=%v", c.Unread, c.MarkedUnread)
	}
	if _, err := b.st().Chat(active); err == nil {
		t.Fatal("the open chat got a marked row")
	}
	if evs := ofType(drain(b), model.EventChatListRefresh); len(evs) != 1 {
		t.Fatalf("refreshes %d", len(evs))
	}
	// A later snapshot chunk never re-marks a chat read meanwhile.
	if err := b.MarkRead(context.Background(), marked, nil); err != nil {
		t.Fatal(err)
	}
	b.handleEvent(historySync(mc))
	if mustChat(t, b, marked).MarkedUnread {
		t.Fatal("a late snapshot re-marked a read chat")
	}
}

func TestSeedMarkStoreFailure(t *testing.T) {
	b, _ := newTestBackend(t)
	const chat = "704@s.whatsapp.net"
	seedChat(t, b, chat, t0, 0)
	_ = b.st().Close()
	c := conversation(chat)
	c.MarkedAsUnread = proto.Bool(true)
	if b.seedUnread(chat, c) {
		t.Fatal("seed on a closed store reported a change")
	}
	if b.setMarked(chat, true) {
		t.Fatal("setMarked on a closed store reported a change")
	}
}

func TestSeedMarkWriteFailure(t *testing.T) {
	b, _ := newTestBackend(t)
	const chat = "705@s.whatsapp.net"
	seedChat(t, b, chat, t0, 0)
	// The mark column write fails, the count write still happens.
	execRaw(t, b, `CREATE TRIGGER no_mark BEFORE UPDATE OF marked_unread ON chats BEGIN SELECT RAISE(ABORT, 'no'); END`)
	c := conversation(chat)
	c.MarkedAsUnread, c.UnreadCount = proto.Bool(true), proto.Uint32(2)
	if !b.seedUnread(chat, c) {
		t.Fatal("count change not reported")
	}
	if got := mustChat(t, b, chat); got.Unread != 2 || got.MarkedUnread {
		t.Fatalf("chat %+v", got)
	}
	if b.setMarked(chat, true) {
		t.Fatal("a failed mark write reported a change")
	}
}

func TestMarkChatAsReadEvents(t *testing.T) {
	b, _ := newTestBackend(t)
	const chat = "710@s.whatsapp.net"
	seedChat(t, b, chat, t0, 3)

	// Marked unread on the phone: the mark, one update.
	b.handleEvent(markEvt(chat, false, 0, false))
	if c := mustChat(t, b, chat); !c.MarkedUnread || c.Unread != 3 {
		t.Fatalf("after mark: %+v", c)
	}
	evs := chatUpdates(drain(b), chat)
	if len(evs) != 1 || evs[0].Chat == nil || !evs[0].Chat.MarkedUnread {
		t.Fatalf("mark updates %+v", evs)
	}
	// The same mark again changes nothing and publishes nothing.
	b.handleEvent(markEvt(chat, false, 0, true))
	if len(chatUpdates(drain(b), chat)) != 0 {
		t.Fatal("no-op mark published")
	}
	// A replayed read older than the newest message: the mark goes, the count stays.
	b.handleEvent(markEvt(chat, true, t0.Add(-time.Minute).Unix(), true))
	if c := mustChat(t, b, chat); c.MarkedUnread || c.Unread != 3 {
		t.Fatalf("old read: %+v", c)
	}
	if len(chatUpdates(drain(b), chat)) != 1 {
		t.Fatal("unmark not published")
	}
	// A full-sync read without a range: nothing to change any more.
	b.handleEvent(markEvt(chat, true, 0, true))
	if c := mustChat(t, b, chat); c.Unread != 3 {
		t.Fatalf("rangeless full-sync read cleared the count: %+v", c)
	}
	if len(chatUpdates(drain(b), chat)) != 0 {
		t.Fatal("no-op read published")
	}
	// A live read covering the newest message clears the count.
	b.handleEvent(markEvt(chat, true, t0.Unix(), false))
	if c := mustChat(t, b, chat); c.Unread != 0 || c.MarkedUnread {
		t.Fatalf("covering read: %+v", c)
	}
	if len(chatUpdates(drain(b), chat)) != 1 {
		t.Fatal("read not published")
	}
	// A live read without a range clears too.
	if err := b.st().SetUnread(chat, 2); err != nil {
		t.Fatal(err)
	}
	b.handleEvent(markEvt(chat, true, 0, false))
	if c := mustChat(t, b, chat); c.Unread != 0 {
		t.Fatalf("rangeless live read: %+v", c)
	}
	// Ignored: unknown chats (no row created), nil actions, empty JIDs.
	b.handleEvent(markEvt("799@s.whatsapp.net", false, 0, false))
	if _, err := b.st().Chat("799@s.whatsapp.net"); err == nil {
		t.Fatal("a mark created a chat row")
	}
	b.handleEvent(&events.MarkChatAsRead{JID: jid(chat)})
	b.handleEvent(&events.MarkChatAsRead{Action: &waSyncAction.MarkChatAsReadAction{Read: proto.Bool(false)}})
	b.applyMarkChatAsRead(nil)
	if mustChat(t, b, chat).MarkedUnread {
		t.Fatal("an invalid event marked the chat")
	}
	// LID chats are canonicalised (LID 111 = PN 999).
	seedChat(t, b, "999@s.whatsapp.net", t0, 0)
	b.handleEvent(markEvt("111@lid", false, 0, false))
	if !mustChat(t, b, "999@s.whatsapp.net").MarkedUnread {
		t.Fatal("LID mark not canonicalised")
	}
}

func TestMarkChatAsReadClearFailure(t *testing.T) {
	b, _ := newTestBackend(t)
	const chat = "711@s.whatsapp.net"
	seedChat(t, b, chat, t0, 3)
	execRaw(t, b, `CREATE TRIGGER no_clear BEFORE UPDATE OF unread_count ON chats BEGIN SELECT RAISE(ABORT, 'no'); END`)
	b.handleEvent(markEvt(chat, true, t0.Unix(), false))
	if c := mustChat(t, b, chat); c.Unread != 3 {
		t.Fatalf("count changed: %+v", c)
	}
	if len(chatUpdates(drain(b), chat)) != 0 {
		t.Fatal("failed clear published")
	}
}

// patchLog records sent app-state patches.
type markPatchLog struct {
	mu      sync.Mutex
	patches []appstate.PatchInfo
}

func (l *markPatchLog) send(_ context.Context, p appstate.PatchInfo) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.patches = append(l.patches, p)
	return nil
}

func (l *markPatchLog) all() []appstate.PatchInfo {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]appstate.PatchInfo(nil), l.patches...)
}

func TestMarkReadClearsMarkAndSyncs(t *testing.T) {
	b, fk := newPairedFake(t)
	pl := &markPatchLog{}
	fk.sendAppState = pl.send
	const chat = "720@s.whatsapp.net"
	seedChat(t, b, chat, t0, 0)
	if err := b.st().SetMarkedUnread(chat, true); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := b.MarkRead(ctx, chat, nil); err != nil {
		t.Fatal(err)
	}
	if mustChat(t, b, chat).MarkedUnread {
		t.Fatal("MarkRead kept the mark")
	}
	evs := chatUpdates(drain(b), chat)
	if len(evs) != 1 || evs[0].Chat.MarkedUnread {
		t.Fatalf("updates %+v", evs)
	}
	ps := pl.all()
	if len(ps) != 1 || len(ps[0].Mutations) != 1 {
		t.Fatalf("patches %+v", ps)
	}
	mu := ps[0].Mutations[0]
	if mu.Index[0] != appstate.IndexMarkChatAsRead || mu.Index[1] != chat ||
		!mu.Value.GetMarkChatAsReadAction().GetRead() ||
		mu.Value.GetMarkChatAsReadAction().GetMessageRange().GetLastMessageTimestamp() != t0.Unix() {
		t.Fatalf("patch %+v", mu)
	}
	// Not marked: no patch.
	if err := b.MarkRead(ctx, chat, nil); err != nil {
		t.Fatal(err)
	}
	if len(pl.all()) != 1 {
		t.Fatal("unmarked chat sent a patch")
	}
	// Offline: cleared locally, the patch waits in the queue.
	if err := b.st().SetMarkedUnread(chat, true); err != nil {
		t.Fatal(err)
	}
	fk.setConnected(false)
	if err := b.MarkRead(ctx, chat, nil); err != nil {
		t.Fatal(err)
	}
	if mustChat(t, b, chat).MarkedUnread || len(pl.all()) != 1 || b.appQ.len() != 1 {
		t.Fatalf("offline: marked=%v patches=%d queued=%d", mustChat(t, b, chat).MarkedUnread, len(pl.all()), b.appQ.len())
	}
	// The queued change re-applies after a full resync.
	if err := b.st().SetMarkedUnread(chat, true); err != nil {
		t.Fatal(err)
	}
	b.reapplyQueued()
	if mustChat(t, b, chat).MarkedUnread {
		t.Fatal("reapply kept the mark")
	}
}

func TestSyncMarkReadEdgeCases(t *testing.T) {
	b, fk := newPairedFake(t)
	pl := &markPatchLog{}
	fk.sendAppState = pl.send
	b.syncMarkRead(context.Background(), "not a jid@@")
	if len(pl.all()) != 0 {
		t.Fatal("invalid JID sent a patch")
	}
	// An unknown chat still syncs (with the current time as the range).
	b.syncMarkRead(context.Background(), "721@s.whatsapp.net")
	if ps := pl.all(); len(ps) != 1 || ps[0].Mutations[0].Value.GetMarkChatAsReadAction().GetMessageRange().GetLastMessageTimestamp() == 0 {
		t.Fatalf("patches %+v", ps)
	}
	// Without a paired account nothing is synced (local state only).
	b2, _ := newTestBackend(t)
	b2.syncMarkRead(context.Background(), "722@s.whatsapp.net")
	if b2.appQ.len() != 0 {
		t.Fatal("unpaired backend queued a patch")
	}
}

func TestReadElsewhereClearsMark(t *testing.T) {
	b, _ := newTestBackend(t)
	const chat = "730@s.whatsapp.net"
	seedChat(t, b, chat, t0, 2)
	if err := b.st().SetMarkedUnread(chat, true); err != nil {
		t.Fatal(err)
	}
	b.handleEvent(&events.Receipt{MessageSource: types.MessageSource{Chat: jid(chat), Sender: jid("777@s.whatsapp.net"), IsFromMe: true},
		MessageIDs: []types.MessageID{"m-" + chat}, Type: types.ReceiptTypeReadSelf, Timestamp: t0})
	if c := mustChat(t, b, chat); c.MarkedUnread || c.Unread != 0 {
		t.Fatalf("after read-self: %+v", c)
	}
	evs := chatUpdates(drain(b), chat)
	if len(evs) != 1 || evs[0].Chat.MarkedUnread {
		t.Fatalf("updates %+v", evs)
	}
}

func TestMarkedUnreadClosedBackend(t *testing.T) {
	b, _ := newTestBackend(t)
	_ = b.Close()
	if err := b.MarkRead(context.Background(), "740@s.whatsapp.net", nil); !errors.Is(err, ErrClosed) {
		t.Fatalf("MarkRead after Close: %v", err)
	}
}

// An app-state decision settles the chat: a later pairing snapshot neither
// resurrects a cleared mark nor undoes a set one (nor reseeds the count).
func TestMarkActionSettlesBeforeSeed(t *testing.T) {
	b, _ := newTestBackend(t)
	const (
		read   = "750@s.whatsapp.net" // read on the phone, snapshot says marked
		marked = "751@s.whatsapp.net" // marked on the phone, snapshot says read
		absent = "752@s.whatsapp.net" // action before the chat exists
	)
	seedChat(t, b, read, t0, 0)
	seedChat(t, b, marked, t0, 0)
	b.handleEvent(markEvt(read, true, t0.Unix(), false))
	b.handleEvent(markEvt(marked, false, 0, false))
	b.handleEvent(markEvt(absent, false, 0, false))
	rc := conversation(read)
	rc.MarkedAsUnread, rc.UnreadCount = proto.Bool(true), proto.Uint32(5)
	mc := conversation(marked)
	mc.UnreadCount = proto.Uint32(0)
	ac := conversation(absent)
	ac.MarkedAsUnread = proto.Bool(true)
	b.handleEvent(historySync(rc, mc, ac))
	if c := mustChat(t, b, read); c.MarkedUnread || c.Unread != 0 {
		t.Fatalf("read chat resurrected: %+v", c)
	}
	if c := mustChat(t, b, marked); !c.MarkedUnread {
		t.Fatalf("marked chat undone: %+v", c)
	}
	// Nothing was decided for the unknown chat: the snapshot seeds it.
	if c := mustChat(t, b, absent); !c.MarkedUnread {
		t.Fatalf("unknown chat not seeded: %+v", c)
	}
}

// Receipts go out before the app-state patch; a queued read is not
// re-applied to a chat deleted meanwhile.
func TestMarkReadOrderAndReapplyDeleted(t *testing.T) {
	b, fk := newPairedFake(t)
	var mu sync.Mutex
	var order []string
	fk.markRead = func(context.Context, []types.MessageID, types.JID, types.JID) error {
		mu.Lock()
		order = append(order, "receipt")
		mu.Unlock()
		return nil
	}
	fk.sendAppState = func(context.Context, appstate.PatchInfo) error {
		mu.Lock()
		order = append(order, "patch")
		mu.Unlock()
		return nil
	}
	const chat = "760@s.whatsapp.net"
	seedChat(t, b, chat, t0, 1)
	if err := b.st().SetMarkedUnread(chat, true); err != nil {
		t.Fatal(err)
	}
	if err := b.MarkRead(context.Background(), chat, []string{"m-" + chat}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	got := append([]string(nil), order...)
	mu.Unlock()
	if len(got) != 2 || got[0] != "receipt" || got[1] != "patch" {
		t.Fatalf("order %v", got)
	}
	// Offline: the read waits in the queue; the chat is then deleted.
	if err := b.st().SetMarkedUnread(chat, true); err != nil {
		t.Fatal(err)
	}
	fk.setConnected(false)
	if err := b.MarkRead(context.Background(), chat, nil); err != nil {
		t.Fatal(err)
	}
	execRaw(t, b, `DELETE FROM chats WHERE jid = '`+chat+`'`)
	b.reapplyQueued()
	if _, err := b.st().Chat(chat); err == nil {
		t.Fatal("reapply recreated a deleted chat")
	}
}
