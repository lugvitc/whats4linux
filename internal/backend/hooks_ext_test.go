package backend

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
	"google.golang.org/protobuf/proto"
)

// withExtHooks snapshots the typed hook registries and restores them after
// the test.
func withExtHooks(t *testing.T) {
	t.Helper()
	hookMu.Lock()
	sh, sth, rh, hh, oh, sm := saveHooks, storedHooks, receiptHooks, historyHooks, opHooks, sendMutators
	hookMu.Unlock()
	t.Cleanup(func() {
		hookMu.Lock()
		defer hookMu.Unlock()
		saveHooks, storedHooks, receiptHooks, historyHooks, opHooks, sendMutators = sh, sth, rh, hh, oh, sm
	})
}

func logged(lg *recordLog) string {
	lg.mu.Lock()
	defer lg.mu.Unlock()
	return strings.Join(lg.lines, "\n")
}

// replyTo is a text reply to quotedID whose ContextInfo quotes body.
func replyTo(body, quotedID, quotedBody string) *waE2E.Message {
	return &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String(body),
		ContextInfo: &waE2E.ContextInfo{StanzaID: proto.String(quotedID), Participant: proto.String(dm),
			QuotedMessage: text(quotedBody)}}}
}

// snippetHook is the M3 use case: copy the quoted text into the snippet.
func snippetHook(b *Backend, s *session, m *model.Message, content *waE2E.Message, _ *events.Message, _ bool) {
	if m.ReplyToID == "" {
		return
	}
	if q := content.GetExtendedTextMessage().GetContextInfo().GetQuotedMessage(); q != nil {
		m.ReplyToKind, m.ReplyToText = model.KindText, q.GetConversation()
	}
}

func TestSaveHookLiveHistorySend(t *testing.T) {
	withExtHooks(t)
	b, fk := newPairedFake(t)
	lg := &recordLog{Logger: waLog.Noop}
	b.log = lg
	var mu sync.Mutex
	var seen []string
	registerSaveHook(func(hb *Backend, s *session, m *model.Message, content *waE2E.Message, raw *events.Message, live bool) {
		if hb != b || s != b.cur() || raw == nil || content == nil {
			t.Errorf("save hook: wrong backend/session or nil raw/content")
		}
		if content.GetEphemeralMessage() != nil {
			t.Errorf("save hook got wrapped content for %s", m.ID)
		}
		if _, err := b.st().Message(m.ChatID, m.ID); err == nil {
			t.Errorf("save hook ran after %s was stored", m.ID)
		}
		mu.Lock()
		seen = append(seen, fmt.Sprintf("%s:%v", m.ID, live))
		mu.Unlock()
	})
	registerSaveHook(func(*Backend, *session, *model.Message, *waE2E.Message, *events.Message, bool) { panic("save boom") })
	registerSaveHook(snippetHook)
	registerSaveHook(func(_ *Backend, _ *session, m *model.Message, _ *waE2E.Message, _ *events.Message, _ bool) {
		if m.ID == "rekey" {
			m.ID, m.ChatID = "other", "x@s.whatsapp.net" // restored
		}
	})

	// Live.
	b.handleEvent(msgEvent(dm, dm, "q1", false, t0, text("original")))
	b.handleEvent(msgEvent(dm, dm, "live", false, t0.Add(time.Second), replyTo("answer", "gone", "lost text")))
	if m := mustMsg(t, b, dm, "live"); m.ReplyToID != "gone" || m.ReplyToText != "lost text" {
		t.Fatalf("live snippet: %+v", m)
	}
	// Wrapped (disappearing) content reaches hooks unwrapped.
	eph := &waE2E.Message{EphemeralMessage: &waE2E.FutureProofMessage{Message: replyTo("eph", "gone3", "wrapped quote")}}
	b.handleEvent(msgEvent(dm, dm, "eph", false, t0.Add(time.Second), eph))
	if m := mustMsg(t, b, dm, "eph"); m.ReplyToText != "wrapped quote" {
		t.Fatalf("ephemeral snippet: %+v", m)
	}
	// The same message again is not saved again: no hook.
	b.handleEvent(msgEvent(dm, dm, "live", false, t0.Add(time.Second), replyTo("answer", "gone", "lost text")))
	// Key changes are undone.
	b.handleEvent(msgEvent(dm, dm, "rekey", false, t0.Add(2*time.Second), text("k")))
	mustMsg(t, b, dm, "rekey")
	if !strings.Contains(logged(lg), "changed the key") || !strings.Contains(logged(lg), "save boom") {
		t.Fatalf("log: %s", logged(lg))
	}

	// History sync (and an orphan edit stored as its target).
	edit := &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(),
		Key: mkey("orph"), EditedMessage: text("edited")}}
	b.handleEvent(&events.HistorySync{Data: &waHistorySync.HistorySync{
		SyncType: waHistorySync.HistorySync_RECENT.Enum(),
		Conversations: []*waHistorySync.Conversation{{ID: proto.String(dm), Messages: []*waHistorySync.HistorySyncMsg{
			webMsg("hist", dm, false, t0.Unix()-60, replyTo("old answer", "gone2", "old quote")),
			webMsg("e1", dm, false, t0.Unix()-30, edit),
		}}},
	}})
	if m := mustMsg(t, b, dm, "hist"); m.ReplyToText != "old quote" {
		t.Fatalf("history snippet: %+v", m)
	}
	mustMsg(t, b, dm, "orph")

	// Our own send: the synthetic raw carries the content being sent.
	fk.send = func(_ context.Context, _ types.JID, _ *waE2E.Message, ex whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		return whatsmeow.SendResponse{ID: ex.ID, Timestamp: time.Now()}, nil
	}
	var sentRaw *events.Message
	registerSaveHook(func(_ *Backend, _ *session, m *model.Message, _ *waE2E.Message, raw *events.Message, _ bool) {
		if m.FromMe {
			sentRaw = raw
		}
	})
	drain(b)
	sent, err := b.Send(context.Background(), dm, Outgoing{Kind: OutText, Text: "mine", QuotedID: "q1"})
	if err != nil {
		t.Fatal(err)
	}
	if sentRaw == nil || sentRaw.Info.ID != sent.ID || !sentRaw.Info.IsFromMe || sentRaw.Message.GetExtendedTextMessage().GetText() != "mine" {
		t.Fatalf("send raw = %+v", sentRaw)
	}
	if m := mustMsg(t, b, dm, sent.ID); m.ReplyToID != "q1" || m.ReplyToText != "original" {
		t.Fatalf("sent snippet: %+v", m)
	}
	// The pending echo and the returned message are the message after the
	// save hooks (snippet set), with its arrival sequence.
	echo := ofType(drain(b), model.EventNewMessage)
	if len(echo) != 1 || echo[0].Message.ReplyToText != "original" || echo[0].Message.Seq == 0 {
		t.Fatalf("echo %+v", echo)
	}
	if sent.ReplyToText != "original" || sent.ReplyToKind != model.KindText || sent.Seq != echo[0].Message.Seq {
		t.Fatalf("result %+v", sent)
	}
	mu.Lock()
	defer mu.Unlock()
	want := "[q1:true live:true eph:true rekey:true hist:false orph:false " + sent.ID + ":true]"
	if fmt.Sprint(seen) != want {
		t.Fatalf("save hook saw %v, want %s", seen, want)
	}
}

func TestReceiptHook(t *testing.T) {
	withoutReceiptHooks(t) // the built-in path alone (M3's receipts hook would advance too)
	b, _ := newTestBackend(t)
	lg := &recordLog{Logger: waLog.Noop}
	b.log = lg
	b.handleEvent(msgEvent(dm, "777@s.whatsapp.net", "o1", true, t0, text("mine")))
	b.handleEvent(msgEvent(dm, dm, "i1", false, t0.Add(time.Second), text("theirs")))
	drain(b)
	var got []string
	handle := false
	registerReceiptHook(func(hb *Backend, s *session, evt *events.Receipt) bool {
		if hb != b || s != b.cur() {
			t.Error("receipt hook: wrong backend or session")
		}
		got = append(got, fmt.Sprintf("%s:%v", evt.Type, mustMsg(t, b, dm, "o1").Status))
		return false
	})
	registerReceiptHook(func(*Backend, *session, *events.Receipt) bool { panic("receipt boom") }) // not handled
	registerReceiptHook(func(*Backend, *session, *events.Receipt) bool { return handle })
	rcpt := func(typ types.ReceiptType, fromMe bool) *events.Receipt {
		return &events.Receipt{MessageSource: types.MessageSource{Chat: jid(dm), Sender: jid(dm), IsFromMe: fromMe},
			MessageIDs: []string{"o1"}, Type: typ, Timestamp: t0}
	}
	// Not handled: hooks run before the built-in advance, which still happens.
	b.handleEvent(rcpt(types.ReceiptTypeDelivered, false))
	if st := mustMsg(t, b, dm, "o1").Status; st != model.StatusDelivered {
		t.Fatalf("built-in advance skipped: %v", st)
	}
	if evs := ofType(drain(b), model.EventMessageStatus); len(evs) != 1 {
		t.Fatalf("built-in events %+v", evs)
	}
	// Handled: the status advance is skipped.
	handle = true
	b.handleEvent(rcpt(types.ReceiptTypeRead, false))
	if st := mustMsg(t, b, dm, "o1").Status; st != model.StatusDelivered {
		t.Fatalf("handled receipt advanced the status: %v", st)
	}
	if evs := drain(b); len(evs) != 0 {
		t.Fatalf("handled receipt published %+v", evs)
	}
	// Read on another device: the unread handling runs even when handled.
	if c := mustChat(t, b, dm); c.Unread != 1 {
		t.Fatalf("unread %d", c.Unread)
	}
	b.handleEvent(rcpt(types.ReceiptTypeReadSelf, true))
	if c := mustChat(t, b, dm); c.Unread != 0 {
		t.Fatalf("read elsewhere not applied: %d", c.Unread)
	}
	if evs := ofType(drain(b), model.EventChatUpdate); len(evs) != 1 {
		t.Fatalf("read elsewhere events %+v", evs)
	}
	want := fmt.Sprintf("[:%v read:%v read-self:%v]", model.StatusSent, model.StatusDelivered, model.StatusDelivered)
	if fmt.Sprint(got) != want {
		t.Fatalf("receipt hook saw %v, want %s", got, want)
	}
	if !strings.Contains(logged(lg), "receipt boom") {
		t.Fatal("panic not logged")
	}
}

func TestHistoryHook(t *testing.T) {
	withExtHooks(t)
	b, _ := newTestBackend(t)
	var got []string
	registerHistoryHook(func(hb *Backend, s *session, conv *waHistorySync.Conversation) {
		if hb != b || s != b.cur() {
			t.Error("history hook: wrong backend or session")
		}
		stored := 0
		for _, hm := range conv.GetMessages() {
			if _, err := b.st().Message(conv.GetID(), hm.GetMessage().GetKey().GetID()); err == nil {
				stored++
			}
		}
		got = append(got, fmt.Sprintf("%s:%d", conv.GetID(), stored))
	})
	registerHistoryHook(func(*Backend, *session, *waHistorySync.Conversation) { panic("history boom") })
	b.handleEvent(&events.HistorySync{Data: &waHistorySync.HistorySync{
		SyncType: waHistorySync.HistorySync_FULL.Enum(),
		Conversations: []*waHistorySync.Conversation{
			{ID: proto.String(dm), Messages: []*waHistorySync.HistorySyncMsg{
				webMsg("h1", dm, false, t0.Unix(), text("a")), webMsg("h2", dm, false, t0.Unix()+1, text("b")),
			}},
			{ID: proto.String("@@")}, // invalid JID: skipped
			{ID: proto.String(group)},
		},
	}})
	if want := "[" + dm + ":2 " + group + ":0]"; fmt.Sprint(got) != want {
		t.Fatalf("history hook saw %v, want %s", got, want)
	}
}

func TestOpAppliedHook(t *testing.T) {
	withExtHooks(t)
	b, _ := newTestBackend(t)
	b.handleEvent(msgEvent(group, dm, "m1", false, t0, text("hello")))
	drain(b)
	var got []string
	hookQueued := -1 // events queued when the hook last ran
	registerOpAppliedHook(func(hb *Backend, s *session, op appliedOp) {
		if hb != b || s != b.cur() {
			t.Error("op hook: wrong backend or session")
		}
		hookQueued = len(b.Events())
		raw := op.Raw != nil && op.Raw.Info.Chat.String() == op.ChatID
		got = append(got, fmt.Sprintf("%d %s/%s by %s emoji=%q pin=%v exp=%v live=%v raw=%v text=%q",
			op.Kind, op.ChatID, op.TargetID, op.Msg.SenderID, op.Emoji, op.Pin, op.Expiry, op.Live, raw, op.Msg.Text))
	})
	registerOpAppliedHook(func(*Backend, *session, appliedOp) { panic("op boom") })

	// live runs one operation; the hook must have run before its event
	// was queued (fewer events queued at hook time than afterwards).
	live := func(evt *events.Message, wantType model.EventType) {
		t.Helper()
		hookQueued = -1
		b.handleEvent(evt)
		evs := drain(b)
		if wantType < 0 {
			if hookQueued != -1 || len(ofType(evs, model.EventReaction))+len(ofType(evs, model.EventMessageUpdate))+
				len(ofType(evs, model.EventMessageDeleted))+len(ofType(evs, model.EventPinsChanged)) != 0 {
				t.Errorf("%s: hook ran (%d) or op published %+v", evt.Info.ID, hookQueued, evs)
			}
			return
		}
		if hookQueued < 0 || hookQueued >= len(evs) || len(ofType(evs, wantType)) != 1 {
			t.Errorf("%s: hook saw %d queued, then events %+v", evt.Info.ID, hookQueued, evs)
		}
	}
	react := &waE2E.Message{ReactionMessage: &waE2E.ReactionMessage{Key: mkey("m1"), Text: proto.String("👍")}}
	live(msgEvent(group, "111@lid", "r1", false, t0, react), model.EventReaction)
	week := uint32(604800)
	live(msgEvent(group, dm, "p1", false, time.Now(), &waE2E.Message{
		PinInChatMessage:   &waE2E.PinInChatMessage{Key: mkey("m1"), Type: waE2E.PinInChatMessage_PIN_FOR_ALL.Enum()},
		MessageContextInfo: &waE2E.MessageContextInfo{MessageAddOnDurationInSecs: &week},
	}), model.EventPinsChanged)
	live(msgEvent(group, dm, "e1", false, t0, editOf("m1", "changed")), model.EventMessageUpdate)
	live(msgEvent(group, "888@s.whatsapp.net", "e2", false, t0, editOf("m1", "spoof")), -1) // rejected
	live(msgEvent(group, dm, "x1", false, t0, revokeOf("unstored")), -1)                    // nothing stored
	live(msgEvent(group, dm, "d1", false, t0, revokeOf("m1")), model.EventMessageDeleted)
	// History applies quietly.
	b.handleEvent(msgEvent(group, dm, "m2", false, t0, text("two")))
	drain(b)
	b.handleEvent(&events.HistorySync{Data: &waHistorySync.HistorySync{
		SyncType: waHistorySync.HistorySync_FULL.Enum(),
		Conversations: []*waHistorySync.Conversation{{ID: proto.String(group), Messages: []*waHistorySync.HistorySyncMsg{
			webMsgFrom("hr", group, dm, t0.Unix(), &waE2E.Message{ReactionMessage: &waE2E.ReactionMessage{Key: mkey("m2"), Text: proto.String("❤")}}),
		}}},
	}})
	want := []string{
		fmt.Sprintf(`%d %s/m1 by 999@s.whatsapp.net emoji="👍" pin=false exp=0s live=true raw=true text=""`, opReaction, group),
		fmt.Sprintf(`%d %s/m1 by %s emoji="" pin=true exp=168h0m0s live=true raw=true text=""`, opPin, group, dm),
		fmt.Sprintf(`%d %s/m1 by %s emoji="" pin=false exp=0s live=true raw=true text="changed"`, opEdit, group, dm),
		fmt.Sprintf(`%d %s/m1 by %s emoji="" pin=false exp=0s live=true raw=true text=""`, opRevoke, group, dm),
		fmt.Sprintf(`%d %s/m2 by %s emoji="❤" pin=false exp=0s live=false raw=true text=""`, opReaction, group, dm),
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("op hook saw\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// webMsgFrom is webMsg for a group message from participant.
func webMsgFrom(id, chat, participant string, ts int64, m *waE2E.Message) *waHistorySync.HistorySyncMsg {
	hm := webMsg(id, chat, false, ts, m)
	hm.Message.Participant = proto.String(participant)
	return hm
}

func TestSendMutator(t *testing.T) {
	withExtHooks(t)
	b, fk := newPairedFake(t)
	lg := &recordLog{Logger: waLog.Noop}
	b.log = lg
	var mu sync.Mutex
	var sent []*waE2E.Message
	fk.send = func(_ context.Context, _ types.JID, msg *waE2E.Message, ex whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		mu.Lock()
		sent = append(sent, msg)
		mu.Unlock()
		return whatsmeow.SendResponse{ID: ex.ID, Timestamp: time.Now()}, nil
	}
	calls := 0
	registerSendMutator(func(hb *Backend, chatID string, msg *waE2E.Message) {
		if hb != b || chatID != dm {
			t.Errorf("mutator: backend or chat %q", chatID)
		}
		calls++
		if etm := msg.GetExtendedTextMessage(); etm != nil {
			etm.Text = proto.String(etm.GetText() + " @111")
			etm.ContextInfo = &waE2E.ContextInfo{MentionedJID: []string{"111@lid"}}
		}
	})
	registerSendMutator(func(_ *Backend, _ string, msg *waE2E.Message) {
		if etm := msg.GetExtendedTextMessage(); etm != nil {
			etm.Text = proto.String("PARTIAL") // discarded: the mutator panics
		}
		panic("mutator boom")
	})

	m, err := b.Send(context.Background(), dm, Outgoing{Kind: OutText, Text: "hi @999"})
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("mutator ran %d times for one send", calls)
	}
	if len(sent) != 1 || sent[0].GetExtendedTextMessage().GetContextInfo().GetMentionedJID()[0] != "111@lid" {
		t.Fatalf("sent %+v", sent)
	}
	// The stored row (and result) match what was sent.
	if stored := mustMsg(t, b, dm, m.ID); stored.Text != "hi @999 @111" || m.Text != stored.Text {
		t.Fatalf("stored %q result %q", stored.Text, m.Text)
	}
	// Other sends (a reaction) go through the mutators too.
	if err := b.SendReaction(context.Background(), dm, dm, m.ID, "👍"); err != nil {
		t.Fatal(err)
	}
	if calls != 2 || len(sent) != 2 {
		t.Fatalf("reaction: calls %d sent %d", calls, len(sent))
	}
	if !strings.Contains(logged(lg), "mutator boom") {
		t.Fatal("panic not logged")
	}
	// mutateSend never modifies its argument; a panicking mutator's partial
	// change is dropped.
	in := &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("x")}}
	out := b.mutateSend(dm, in)
	if in.GetExtendedTextMessage().GetText() != "x" || in.GetExtendedTextMessage().GetContextInfo() != nil {
		t.Fatalf("argument modified: %v", in)
	}
	if out == in || out.GetExtendedTextMessage().GetText() != "x @111" {
		t.Fatalf("result %v", out)
	}
}

func TestMutateSendWithoutMutatorsReturnsMsg(t *testing.T) {
	withExtHooks(t)
	hookMu.Lock()
	sendMutators = nil
	hookMu.Unlock()
	b, _ := newTestBackend(t)
	in := &waE2E.Message{Conversation: proto.String("x")}
	if out := b.mutateSend(dm, in); out != in {
		t.Fatal("copied without mutators")
	}
}

func TestRegisterExtHooksPanicOnNil(t *testing.T) {
	withExtHooks(t)
	count := func() int {
		hookMu.RLock()
		defer hookMu.RUnlock()
		return len(saveHooks) + len(storedHooks) + len(receiptHooks) + len(historyHooks) + len(opHooks) + len(sendMutators)
	}
	before := count() // milestone init() registrations may already be present
	for name, f := range map[string]func(){
		"save":    func() { registerSaveHook(nil) },
		"stored":  func() { registerStoredHook(nil) },
		"receipt": func() { registerReceiptHook(nil) },
		"history": func() { registerHistoryHook(nil) },
		"op":      func() { registerOpAppliedHook(nil) },
		"mutator": func() { registerSendMutator(nil) },
	} {
		func() {
			defer func() {
				if r := recover(); r == nil || !strings.Contains(fmt.Sprint(r), "nil") {
					t.Errorf("%s: recover = %v", name, r)
				}
			}()
			f()
		}()
	}
	if count() != before {
		t.Fatal("nil hook registered")
	}
}

// Without hooks the call sites are no-ops.
func TestNoExtHooks(t *testing.T) {
	withExtHooks(t)
	hookMu.Lock()
	saveHooks, storedHooks, receiptHooks, historyHooks, opHooks, sendMutators = nil, nil, nil, nil, nil, nil
	hookMu.Unlock()
	b, _ := newTestBackend(t)
	m := model.Message{ID: "a", ChatID: dm}
	b.runSaveHooks(&m, nil, nil, true)
	b.runStoredHooks(m, true)
	if b.runReceiptHooks(&events.Receipt{}) {
		t.Fatal("handled without hooks")
	}
	b.runHistoryHooks(&waHistorySync.Conversation{})
	b.runOpHooks(converted{}, true)
	_ = b.mutateSend(dm, &waE2E.Message{})
	if m.ID != "a" || m.ChatID != dm {
		t.Fatal("message changed")
	}
}

// Stored hooks run after the row is stored (after the save hooks, with
// its Seq), for live, history and our own sends; never for a message that
// was already stored; a panic is contained.
func TestStoredHook(t *testing.T) {
	withExtHooks(t)
	b, fk := newPairedFake(t)
	lg := &recordLog{Logger: waLog.Noop}
	b.log = lg
	var mu sync.Mutex
	var seen []string
	registerSaveHook(func(_ *Backend, _ *session, m *model.Message, _ *waE2E.Message, _ *events.Message, _ bool) {
		m.ReplyToText = "from save hook"
	})
	registerStoredHook(func(*Backend, *session, model.Message, bool) { panic("stored boom") })
	registerStoredHook(func(hb *Backend, s *session, m model.Message, live bool) {
		if hb != b || s != b.cur() {
			t.Errorf("stored hook: wrong backend/session")
		}
		if ok, err := b.st().HasMessage(m.ChatID, m.ID); err != nil || !ok {
			t.Errorf("stored hook ran before %s was stored", m.ID)
		}
		if m.Seq == 0 || m.ReplyToText != "from save hook" {
			t.Errorf("stored hook got %+v", m)
		}
		mu.Lock()
		seen = append(seen, fmt.Sprintf("%s:%v", m.ID, live))
		mu.Unlock()
	})
	b.handleEvent(msgEvent(dm, dm, "live", false, t0, text("a")))
	b.handleEvent(msgEvent(dm, dm, "live", false, t0, text("a"))) // already stored
	b.handleEvent(histSync(&waHistorySync.Conversation{ID: proto.String(dm), Messages: []*waHistorySync.HistorySyncMsg{
		webMsg("hist", dm, false, t0.Unix()-60, text("old"))}}))
	fk.send = func(_ context.Context, _ types.JID, _ *waE2E.Message, ex whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		return whatsmeow.SendResponse{ID: ex.ID, Timestamp: time.Now()}, nil
	}
	sent, err := b.Send(context.Background(), dm, Outgoing{Kind: OutText, Text: "mine"})
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if want := "[live:true hist:false " + sent.ID + ":true]"; fmt.Sprint(seen) != want {
		t.Fatalf("stored hook saw %v, want %s", seen, want)
	}
	if !strings.Contains(logged(lg), "stored boom") {
		t.Fatalf("panic not logged: %s", logged(lg))
	}
}
