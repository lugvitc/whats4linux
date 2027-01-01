package backend

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
	"google.golang.org/protobuf/proto"
)

// recLog records log lines by level (a waLog.Logger for assertions).
type recLog struct {
	mu    sync.Mutex
	lines []string
}

func (l *recLog) add(level, msg string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, level+" "+fmt.Sprintf(msg, args...))
}

func (l *recLog) Warnf(msg string, args ...any)  { l.add("WARN", msg, args...) }
func (l *recLog) Errorf(msg string, args ...any) { l.add("ERROR", msg, args...) }
func (l *recLog) Infof(msg string, args ...any)  { l.add("INFO", msg, args...) }
func (l *recLog) Debugf(msg string, args ...any) { l.add("DEBUG", msg, args...) }
func (l *recLog) Sub(string) waLog.Logger        { return l }

// has reports whether a line of level contains substr.
func (l *recLog) has(level, substr string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, s := range l.lines {
		if strings.HasPrefix(s, level+" ") && strings.Contains(s, substr) {
			return true
		}
	}
	return false
}

// Step 1: a sent message takes the server's timestamp from the send
// acknowledgement, in the store, the chat preview and the returned copy.
func TestSendUsesServerTimestamp(t *testing.T) {
	b, fk := newPairedFake(t)
	server := time.Now().Add(-90 * time.Second).Truncate(time.Second)
	fk.send = func(_ context.Context, _ types.JID, _ *waE2E.Message, extra whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		return whatsmeow.SendResponse{ID: extra.ID, Timestamp: server}, nil
	}
	m, err := b.SendText(context.Background(), dm, "hi")
	if err != nil {
		t.Fatal(err)
	}
	if !m.At.Equal(server) {
		t.Fatalf("returned at %v, want server %v", m.At, server)
	}
	if got := mustMsg(t, b, dm, m.ID); got.At.Unix() != server.Unix() || got.Status != model.StatusSent {
		t.Fatalf("stored %+v", got)
	}
	if c := mustChat(t, b, dm); c.LastAt.Unix() != server.Unix() || c.LastMessage != "hi" {
		t.Fatalf("chat preview %+v", c)
	}
	// Paging order follows the server time: a message received "between"
	// the local and server clocks sorts after ours.
	b.handleEvent(msgEvent(dm, dm, "in1", false, server.Add(30*time.Second), text("later")))
	page, err := b.FetchMessages(context.Background(), dm, 10, nil)
	if err != nil || len(page) != 2 || page[0].ID != m.ID || page[1].ID != "in1" {
		t.Fatalf("page %+v %v", page, err)
	}
}

// An acknowledgement without a timestamp keeps the local time; a failed
// send keeps it too.
func TestSendWithoutServerTimestampKeepsLocal(t *testing.T) {
	b, fk := newPairedFake(t)
	fk.send = func(_ context.Context, _ types.JID, _ *waE2E.Message, extra whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		return whatsmeow.SendResponse{ID: extra.ID}, nil
	}
	before := time.Now().Add(-time.Second)
	m, err := b.SendText(context.Background(), dm, "x")
	if err != nil || m.At.Before(before) {
		t.Fatalf("returned %+v %v", m, err)
	}
	// Same second as the local clock: returned as the server's, no rewrite.
	same := m.At.Truncate(time.Second).Add(time.Second)
	fk.send = func(_ context.Context, _ types.JID, _ *waE2E.Message, extra whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		return whatsmeow.SendResponse{ID: extra.ID, Timestamp: time.Unix(time.Now().Unix(), 0)}, nil
	}
	m2, err := b.SendText(context.Background(), dm, "y")
	if err != nil || m2.At.Nanosecond() != 0 || m2.At.After(same.Add(5*time.Second)) {
		t.Fatalf("same-second ack: %+v %v", m2, err)
	}
}

// A store failure while applying the server time is logged and the local
// time is kept.
func TestSendServerTimestampStoreFailure(t *testing.T) {
	b, fk := newPairedFake(t)
	rl := &recLog{}
	b.log = rl
	fk.send = func(_ context.Context, _ types.JID, _ *waE2E.Message, extra whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		_ = b.st().Close()
		return whatsmeow.SendResponse{ID: extra.ID, Timestamp: time.Now().Add(-time.Hour)}, nil
	}
	m, err := b.SendText(context.Background(), dm, "x")
	if err != nil {
		t.Fatal(err)
	}
	if time.Since(m.At) > time.Minute {
		t.Fatalf("server time kept despite the failed update: %v", m.At)
	}
	if !rl.has("WARN", "server time of") {
		t.Fatalf("no warning logged: %v", rl.lines)
	}
}

// Step 3: in a direct chat, an edit from the peer that arrives as an
// unmapped LID is accepted when the stored sender is the chat's PN.
func TestSameAuthorDirectPeerLID(t *testing.T) {
	m := func(chat, sender string) model.Message { return model.Message{ChatID: chat, SenderID: sender} }
	const pn = "555@s.whatsapp.net"
	cases := []struct {
		name     string
		orig, by model.Message
		want     bool
	}{
		{"peer via unmapped LID", m(pn, pn), m(pn, "424242@lid"), true},
		{"peer device via unmapped LID", m(pn, "555:3@s.whatsapp.net"), m(pn, "424242:7@lid"), true},
		{"LID mapped to another number", m(pn, pn), m(pn, "111@lid"), false}, // 111 -> 999
		{"different chat", m(pn, pn), m("666@s.whatsapp.net", "424242@lid"), false},
		{"group chat", m(group, pn), m(group, "424242@lid"), false},
		{"stored sender is not the peer", m(pn, "666@s.whatsapp.net"), m(pn, "424242@lid"), false},
		{"stored sender is a LID", m(pn, "424242@lid"), m(pn, "434343@lid"), false},
		{"editor is a PN", m(pn, pn), m(pn, "666@s.whatsapp.net"), false},
		{"no chat", m("", pn), m("", "424242@lid"), false},
		{"bad chat", m("@@", pn), m("@@", "424242@lid"), false},
		{"bad stored sender", m(pn, "x@@"), m(pn, "424242@lid"), false},
		{"bad editor", m(pn, pn), m(pn, "x@@"), false},
		{"LID chat", m("424242@lid", "424242@lid"), m("424242@lid", "434343@lid"), false},
	}
	for _, c := range cases {
		if got := sameAuthor(c.orig, c.by, testCanon); got != c.want {
			t.Errorf("%s: sameAuthor = %v, want %v", c.name, got, c.want)
		}
	}
}

// The live path: the peer's edit through an unmapped LID applies; a
// stranger's LID in a group does not.
func TestPeerLIDEditApplied(t *testing.T) {
	b, _ := newTestBackend(t)
	b.handleEvent(msgEvent(dm, dm, "m1", false, t0, text("orig")))
	drain(b)
	edit := &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(),
		Key: mkey("m1"), EditedMessage: text("edited")}}
	ev := msgEvent(dm, "424242@lid", "e1", false, t0.Add(time.Minute), edit)
	b.handleEvent(ev)
	if got := mustMsg(t, b, dm, "m1"); got.Text != "edited" || !got.Edited {
		t.Fatalf("peer edit through an unmapped LID rejected: %+v", got)
	}
	b.handleEvent(msgEvent(group, "444@s.whatsapp.net", "g1", false, t0, text("group orig")))
	b.handleEvent(msgEvent(group, "424242@lid", "e2", false, t0.Add(time.Minute), &waE2E.Message{
		ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(),
			Key: mkey("g1"), EditedMessage: text("hacked")}}))
	if got := mustMsg(t, b, group, "g1"); got.Text != "group orig" {
		t.Fatalf("group edit from an unmapped LID applied: %+v", got)
	}
}

// Step 3: an orphan history edit (its target is older than our history)
// is stored but does not take over the preview or move the chat when the
// chat already has activity; a chat with nothing else gets it as preview.
func TestOrphanHistoryEditDoesNotBumpChat(t *testing.T) {
	b, _ := newTestBackend(t)
	edit := func(target, body string) *waE2E.Message {
		return &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(),
			Key: mkey(target), EditedMessage: text(body)}}
	}
	const other = "666@s.whatsapp.net"
	b.handleEvent(historySync(
		conversation(dm,
			webMsg("e1", dm, false, t0.Unix()+20, edit("gone", "edited old")),
			webMsg("n1", dm, false, t0.Unix()+10, text("newest real")),
			webMsg("n0", dm, false, t0.Unix()+5, text("older real"))),
		conversation(other,
			webMsg("e2", other, false, t0.Unix()+30, edit("gone2", "only orphan")))))
	if m := mustMsg(t, b, dm, "gone"); m.Text != "edited old" || !m.Edited {
		t.Fatalf("orphan not stored: %+v", m)
	}
	if c := mustChat(t, b, dm); c.LastMessage != "newest real" || c.LastAt.Unix() != t0.Unix()+10 {
		t.Fatalf("orphan edit bumped the chat: %+v", c)
	}
	if c := mustChat(t, b, other); c.LastMessage != "only orphan" || c.LastAt.Unix() != t0.Unix()+30 {
		t.Fatalf("chat with only an orphan has no preview: %+v", c)
	}
	// The chat order follows the real activity: other (t0+30) above dm.
	chats, err := b.ListChats(context.Background())
	if err != nil || len(chats) < 2 || chats[0].ID != other {
		t.Fatalf("order %+v %v", chats, err)
	}
}

// historySync wraps conversations in a RECENT history sync event.
func historySync(convs ...*waHistorySync.Conversation) *events.HistorySync {
	return &events.HistorySync{Data: &waHistorySync.HistorySync{
		SyncType: waHistorySync.HistorySync_RECENT.Enum(), Conversations: convs}}
}

func conversation(id string, msgs ...*waHistorySync.HistorySyncMsg) *waHistorySync.Conversation {
	return &waHistorySync.Conversation{ID: proto.String(id), Messages: msgs}
}

// Step 3b: history sync seeds the phone's unread counts.
func TestHistorySeedsUnread(t *testing.T) {
	b, _ := newTestBackend(t)
	const (
		archived = "601@s.whatsapp.net"
		marked   = "602@s.whatsapp.net"
		open     = "603@s.whatsapp.net"
		empty    = "604@s.whatsapp.net"
		huge     = "605@s.whatsapp.net"
		readNow  = "606@s.whatsapp.net"
	)
	if err := b.st().UpsertChat(store.ChatPatch{JID: archived, Archived: ptrTo(true)}); err != nil {
		t.Fatal(err)
	}
	if err := b.st().UpsertChat(store.ChatPatch{JID: group, MutedUntil: ptrTo(store.MuteForever)}); err != nil {
		t.Fatal(err)
	}
	if err := b.st().SetUnread(readNow, 4); err != nil {
		t.Fatal(err)
	}
	b.SetActiveChat(open)
	drain(b)
	unread := func(c *waHistorySync.Conversation, n uint32) *waHistorySync.Conversation {
		c.UnreadCount = proto.Uint32(n)
		return c
	}
	markedConv := conversation(marked)
	markedConv.MarkedAsUnread = proto.Bool(true)
	b.handleEvent(historySync(
		unread(conversation(dm, webMsg("h1", dm, false, t0.Unix(), text("hi"))), 3),
		unread(conversation(archived), 2),
		unread(conversation(group), 5),
		markedConv,
		unread(conversation(open, webMsg("o1", open, false, t0.Unix(), text("seen"))), 9),
		unread(conversation(empty), 0),
		unread(conversation(huge), 1<<30),
		unread(conversation(readNow), 0),
		conversation("607@s.whatsapp.net"), // no count: untouched, no row
	))
	// A chat marked unread keeps its count (0) and gets the mark (a dot).
	want := map[string]int{dm: 3, archived: 2, group: 5, marked: 0, open: 0, huge: maxSeededUnread, readNow: 0}
	for id, n := range want {
		c := mustChat(t, b, id)
		if c.Unread != n {
			t.Errorf("%s unread %d, want %d", id, c.Unread, n)
		}
		if c.MarkedUnread != (id == marked) {
			t.Errorf("%s marked %v", id, c.MarkedUnread)
		}
	}
	if c := mustChat(t, b, archived); !c.Archived {
		t.Error("archived chat lost its archive flag")
	}
	if c := mustChat(t, b, group); c.Kind != model.ChatGroup || !c.Muted {
		t.Errorf("group row %+v", c)
	}
	for _, id := range []string{empty, "607@s.whatsapp.net"} {
		if _, err := b.st().Chat(id); err == nil {
			t.Errorf("%s: a zero/absent count created a chat row", id)
		}
	}
	if evs := ofType(drain(b), model.EventChatListRefresh); len(evs) != 1 {
		t.Fatalf("refreshes %d, want 1", len(evs))
	}
	// A batch that only seeds counts still refreshes the list.
	const late = "608@s.whatsapp.net"
	b.handleEvent(historySync(unread(conversation(late), 1)))
	if evs := ofType(drain(b), model.EventChatListRefresh); len(evs) != 1 {
		t.Fatalf("seed-only batch: %d refreshes", len(evs))
	}
	// A chat is seeded once per session: a later chunk changes nothing.
	b.handleEvent(historySync(unread(conversation(archived), 7)))
	if c := mustChat(t, b, archived); c.Unread != 2 {
		t.Fatalf("second seed changed unread to %d", c.Unread)
	}
	if evs := ofType(drain(b), model.EventChatListRefresh); len(evs) != 0 {
		t.Fatalf("no-op seed refreshed %d times", len(evs))
	}
	// On-demand pages never touch the count.
	b.handleEvent(&events.HistorySync{Data: &waHistorySync.HistorySync{
		SyncType:      waHistorySync.HistorySync_ON_DEMAND.Enum(),
		Conversations: []*waHistorySync.Conversation{unread(conversation(dm), 40)}}})
	if c := mustChat(t, b, dm); c.Unread != 3 {
		t.Fatalf("on-demand page changed unread to %d", c.Unread)
	}
	// A store failure is logged and changes nothing.
	rl := &recLog{}
	b.log = rl
	_ = b.st().Close()
	b.handleEvent(historySync(unread(conversation("609@s.whatsapp.net"), 8)))
	if !rl.has("WARN", "history: unread") {
		t.Fatalf("no warning: %v", rl.lines)
	}
}

func ptrTo[T any](v T) *T { return &v }

// Step 3: under sustained overload, drop-induced refreshes are coalesced
// and at most one is delivered per minimum gap; the last one still
// arrives once the load stops. On a fake clock: on a busy computer the
// reader is late for one refresh and the next one looked too early.
func TestRefreshStormGuard(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const gap = 40 * time.Millisecond
		p := newPublisher(1, nil)
		p.retryEvery = time.Millisecond
		p.refreshGap = gap
		var refreshes []time.Time
		for stop := time.Now().Add(250 * time.Millisecond); time.Now().Before(stop); time.Sleep(time.Millisecond) {
			// Two published per one consumed: the buffer stays full.
			p.publish(model.Event{Type: model.EventMessageStatus})
			p.publish(model.Event{Type: model.EventMessageStatus})
			select {
			case got := <-p.events():
				if got.Type == model.EventChatListRefresh {
					refreshes = append(refreshes, time.Now())
				}
			default:
			}
			synctest.Wait()
		}
		if n := len(refreshes); n < 2 || n > int(250*time.Millisecond/gap)+1 {
			t.Fatalf("%d refreshes in 250 ms with a gap of %v", n, gap)
		}
		for i := 1; i < len(refreshes); i++ {
			// The reader looks once a millisecond.
			if d := refreshes[i].Sub(refreshes[i-1]); d < gap-time.Millisecond {
				t.Fatalf("refreshes %v apart", d)
			}
		}
		// Load stops: the pending refresh is delivered after the gap.
		deadline := time.After(2 * time.Second)
		for {
			select {
			case got := <-p.events():
				if got.Type == model.EventChatListRefresh && !p.refreshPending.Load() {
					return
				}
			case <-deadline:
				t.Fatal("pending refresh never delivered after the load stopped")
			}
		}
	})
}

// An explicit refresh takes a pending one with it, and the gap also holds
// when there is room.
func TestExplicitRefresh(t *testing.T) {
	// An explicit refresh is delivered at once and covers a pending one.
	q := newPublisher(1, nil)
	q.retryEvery = time.Hour
	q.publish(ev("fill"))
	q.publish(ev("dropped")) // pending
	<-q.events()             // room; the gap is not running yet
	if !q.publish(model.Event{Type: model.EventChatListRefresh}) {
		// The pending one went first and took the slot; drain and retry.
		<-q.events()
		if !q.publish(model.Event{Type: model.EventChatListRefresh}) {
			t.Fatal("explicit refresh not delivered")
		}
	}
	<-q.events()
	if q.refreshPending.Load() {
		t.Fatal("a delivered refresh left one pending")
	}
	// A drop right after a refresh waits for the gap instead of flushing
	// ahead of the next event.
	q.refreshGap = time.Hour
	q.publish(ev("fill"))
	q.publish(ev("dropped"))
	<-q.events()
	if !q.publish(ev("next")) {
		t.Fatal("pending refresh flushed inside the gap")
	}
	if got := <-q.events(); got.Type == model.EventChatListRefresh {
		t.Fatalf("got %+v", got)
	}
	q.close()
}

// Controller addition: a timed mute is stored with its end, sent as an
// absolute app-state end, and announced with the chat carrying MutedUntil.
func TestMuteChatFor(t *testing.T) {
	b, fk := newPairedFake(t)
	ctx := context.Background()
	var patches []appstate.PatchInfo
	fk.sendAppState = func(_ context.Context, p appstate.PatchInfo) error {
		patches = append(patches, p)
		return nil
	}
	until := time.Now().Add(8 * time.Hour).Truncate(time.Second)
	if err := b.MuteChatFor(ctx, "111@lid", until); err != nil {
		t.Fatal(err)
	}
	const canon = "999@s.whatsapp.net"
	c := mustChat(t, b, canon)
	if !c.Muted || !c.MutedUntil.Equal(until) {
		t.Fatalf("stored %+v", c)
	}
	if len(patches) != 1 {
		t.Fatalf("patches %d", len(patches))
	}
	act := patches[0].Mutations[0].Value.GetMuteAction()
	if !act.GetMuted() || act.GetMuteEndTimestamp() != until.UnixMilli() || patches[0].Mutations[0].Index[1] != canon {
		t.Fatalf("patch %+v %v", act, patches[0].Mutations[0].Index)
	}
	evs := ofType(drain(b), model.EventChatMuted)
	if len(evs) != 1 || !evs[0].Muted || evs[0].ChatID != canon || evs[0].Chat == nil ||
		!evs[0].Chat.MutedUntil.Equal(until) || evs[0].Chat.ID != canon {
		t.Fatalf("event %+v", evs)
	}
	// Zero = forever, like ToggleChatMute(true).
	if err := b.MuteChatFor(ctx, dm, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if c := mustChat(t, b, dm); !c.Muted || !c.MutedUntil.IsZero() {
		t.Fatalf("forever %+v", c)
	}
	if act := patches[1].Mutations[0].Value.GetMuteAction(); act.GetMuteEndTimestamp() != -1 {
		t.Fatalf("forever patch end %d", act.GetMuteEndTimestamp())
	}
	evs = ofType(drain(b), model.EventChatMuted)
	if len(evs) != 1 || !evs[0].Muted || evs[0].Chat == nil || !evs[0].Chat.Muted || !evs[0].Chat.MutedUntil.IsZero() {
		t.Fatalf("forever event %+v", evs)
	}
	// Refused: a past end, a bad chat.
	if err := b.MuteChatFor(ctx, dm, time.Now().Add(-time.Minute)); err == nil {
		t.Fatal("past end accepted")
	}
	if err := b.MuteChatFor(ctx, "@@", until); err == nil {
		t.Fatal("bad chat accepted")
	}
	if len(patches) != 2 {
		t.Fatalf("refused mutes sent patches: %d", len(patches))
	}
	// A mute that cannot be stored is not announced.
	breakStore(t, b)
	b.applyMute(dm, true, until.UnixMilli())
	if evs := ofType(drain(b), model.EventChatMuted); len(evs) != 0 {
		t.Fatalf("unstored mute announced: %+v", evs)
	}
}
