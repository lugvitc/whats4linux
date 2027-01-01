package backend

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
	"google.golang.org/protobuf/proto"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
)

// dropType returns evs without the events of type t.
func dropType(evs []model.Event, t model.EventType) []model.Event {
	var out []model.Event
	for _, e := range evs {
		if e.Type != t {
			out = append(out, e)
		}
	}
	return out
}

// withoutReceiptHooks runs a test of the built-in receipt path with no
// receipt hooks registered (restored afterwards).
func withoutReceiptHooks(t *testing.T) {
	t.Helper()
	withExtHooks(t)
	hookMu.Lock()
	receiptHooks = nil
	hookMu.Unlock()
}

// sixGroup is rosterGroup with us (777 / LID 778) and five members: 999
// (LID 111) and 1001…1004.
func sixGroup() *types.GroupInfo {
	ps := []types.GroupParticipant{
		{JID: jid("777@s.whatsapp.net"), LID: jid("778@lid")},
		{JID: jid("999@s.whatsapp.net"), LID: jid("111@lid")},
	}
	for _, u := range []string{"1001", "1002", "1003", "1004"} {
		ps = append(ps, types.GroupParticipant{JID: jid(u + "@s.whatsapp.net")})
	}
	return &types.GroupInfo{JID: jid(rosterGroup), Participants: ps, AddressingMode: types.AddressingModePN}
}

// groupRcpt is a receipt from sender for ids in rosterGroup at t0+sec.
func groupRcpt(sender string, typ types.ReceiptType, sec int, ids ...string) *events.Receipt {
	return &events.Receipt{MessageSource: types.MessageSource{Chat: jid(rosterGroup), Sender: jid(sender), IsGroup: true},
		MessageIDs: ids, Type: typ, Timestamp: t0.Add(time.Duration(sec) * time.Second)}
}

func TestAggregateStatus(t *testing.T) {
	c := func(d, r, p int) store.ReceiptCount { return store.ReceiptCount{Delivered: d, Read: r, Played: p} }
	for _, tc := range []struct {
		c        store.ReceiptCount
		expected int
		want     model.MessageStatus
	}{
		{c(0, 0, 0), 0, model.StatusSent},
		{c(1, 1, 0), 0, model.StatusDelivered}, // roster unknown: M2 rule
		{c(3, 3, 3), -1, model.StatusDelivered},
		{c(0, 0, 0), 1, model.StatusSent},
		{c(1, 0, 0), 1, model.StatusDelivered},
		{c(1, 1, 0), 1, model.StatusRead},
		{c(1, 1, 1), 1, model.StatusPlayed}, // a voice note played by the only member
		{c(4, 4, 4), 5, model.StatusSent},
		{c(5, 4, 4), 5, model.StatusDelivered},
		{c(5, 5, 4), 5, model.StatusRead}, // played only when every member played
		{c(5, 5, 5), 5, model.StatusPlayed},
		{c(6, 6, 0), 5, model.StatusRead}, // more than expected (counting race) still reads
	} {
		if got := aggregateStatus(tc.c, tc.expected); got != tc.want {
			t.Errorf("aggregateStatus(%+v, %d) = %v, want %v", tc.c, tc.expected, got, tc.want)
		}
	}
}

// Review Focus 1: a 6-member group — double grey only when all five other
// members have it, blue only when all five read it; duplicates, read before
// delivered, a member who left and device/LID senders; never backwards.
func TestGroupAggregateAllRead(t *testing.T) {
	b, g, _ := newGroupFake(t)
	g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) { return sixGroup(), nil }
	if _, err := b.roster(context.Background(), rosterGroup, rosterMaxAge); err != nil {
		t.Fatal(err)
	}
	b.handleEvent(msgEvent(rosterGroup, "777@s.whatsapp.net", "g1", true, t0, text("hello all")))
	b.handleEvent(msgEvent(rosterGroup, "777@s.whatsapp.net", "g2", true, t0, text("second")))
	drain(b)
	status := func() model.MessageStatus { return mustMsg(t, b, rosterGroup, "g1").Status }
	step := func(evt *events.Receipt, wantStatus model.MessageStatus, wantReceipts, wantStatusEvents int) {
		t.Helper()
		b.handleEvent(evt)
		evs := drain(b)
		if n := len(ofType(evs, model.EventReceipt)); n != wantReceipts {
			t.Fatalf("%s %s: %d receipt events %+v", evt.Sender, evt.Type, n, evs)
		}
		if n := len(ofType(evs, model.EventMessageStatus)); n != wantStatusEvents {
			t.Fatalf("%s %s: %d status events %+v", evt.Sender, evt.Type, n, evs)
		}
		if st := status(); st != wantStatus {
			t.Fatalf("%s %s: status %v, want %v", evt.Sender, evt.Type, st, wantStatus)
		}
	}
	// Four members delivered: still Sent (the stored status of our echo).
	sent := status()
	step(groupRcpt("1001:4@s.whatsapp.net", types.ReceiptTypeDelivered, 1, "g1"), sent, 1, 0)
	step(groupRcpt("1002@s.whatsapp.net", types.ReceiptTypeDelivered, 2, "g1"), sent, 1, 0)
	step(groupRcpt("1002@s.whatsapp.net", types.ReceiptTypeDelivered, 3, "g1"), sent, 0, 0) // duplicate
	step(groupRcpt("1003@s.whatsapp.net", types.ReceiptTypeDelivered, 3, "g1"), sent, 1, 0)
	step(groupRcpt("111@lid", types.ReceiptTypeDelivered, 4, "g1"), sent, 1, 0) // LID of 999
	// The last one reads before its delivery receipt: all five delivered.
	step(groupRcpt("1004@s.whatsapp.net", types.ReceiptTypeRead, 5, "g1"), model.StatusDelivered, 1, 1)
	step(groupRcpt("1004@s.whatsapp.net", types.ReceiptTypeDelivered, 6, "g1"), model.StatusDelivered, 1, 0)
	// Someone who left reads: recorded, but no tick change.
	step(groupRcpt("4444@s.whatsapp.net", types.ReceiptTypeRead, 6, "g1"), model.StatusDelivered, 1, 0)
	for i, u := range []string{"1001", "1002", "1003"} {
		step(groupRcpt(u+"@s.whatsapp.net", types.ReceiptTypeRead, 7+i, "g1"), model.StatusDelivered, 1, 0)
	}
	step(groupRcpt("1001@s.whatsapp.net", types.ReceiptTypeRead, 11, "g1"), model.StatusDelivered, 0, 0) // duplicate
	b.handleEvent(groupRcpt("999:2@s.whatsapp.net", types.ReceiptTypeRead, 12, "g1", "zz"))
	evs := drain(b)
	rc, sc := ofType(evs, model.EventReceipt), ofType(evs, model.EventMessageStatus)
	if len(rc) != 1 || rc[0].SenderID != "999@s.whatsapp.net" || rc[0].NewStatus != model.StatusRead ||
		!rc[0].At.Equal(t0.Add(12*time.Second)) || !reflect.DeepEqual(rc[0].MessageIDs, []string{"g1"}) {
		t.Fatalf("last read receipt event %+v", rc)
	}
	if len(sc) != 1 || sc[0].NewStatus != model.StatusRead || !reflect.DeepEqual(sc[0].MessageIDs, []string{"g1"}) {
		t.Fatalf("all read status event %+v", sc)
	}
	// Late delivery receipts never move it back.
	step(groupRcpt("1003@s.whatsapp.net", types.ReceiptTypeDelivered, 20, "g1"), model.StatusRead, 0, 0)
	// One receipt naming two messages advances each by its own counts.
	for _, u := range []string{"999", "1001", "1002", "1003"} {
		b.handleEvent(groupRcpt(u+"@s.whatsapp.net", types.ReceiptTypeRead, 30, "g2"))
	}
	if st := mustMsg(t, b, rosterGroup, "g2").Status; st != model.StatusDelivered && st != model.StatusSent {
		t.Fatalf("g2 after four reads: %v", st)
	}
	drain(b)
	b.handleEvent(groupRcpt("1004@s.whatsapp.net", types.ReceiptTypeRead, 31, "g2", "g1", "g2"))
	if st := mustMsg(t, b, rosterGroup, "g2").Status; st != model.StatusRead {
		t.Fatalf("g2 after five reads: %v", st)
	}
	// Our own account never counts as a recipient (a receipt from our LID).
	if among := recipientsOf(groupRoster{Members: []model.Member{{JID: "777@s.whatsapp.net"}, {JID: "778@lid"}, {JID: ""}, {JID: "1@s.whatsapp.net"}}}, b.selfJIDs()); len(among) != 1 || !among["1@s.whatsapp.net"] {
		t.Fatalf("recipientsOf = %v", among)
	}
}

// Before the roster is known the M2 rule applies; the background fetch
// then recomputes the ticks to Read. Fetch failures are throttled.
func TestAggregateWithoutRoster(t *testing.T) {
	b, g, clk := newGroupFake(t)
	var fail atomic.Bool
	release := make(chan struct{})
	g.groupInfo = func(ctx context.Context, _ types.JID) (*types.GroupInfo, error) {
		<-release
		if fail.Load() {
			return nil, errors.New("offline")
		}
		return &types.GroupInfo{JID: jid(rosterGroup), Participants: []types.GroupParticipant{
			{JID: jid("777@s.whatsapp.net")}, {JID: jid("1001@s.whatsapp.net")}, {JID: jid("1002@s.whatsapp.net")},
		}}, nil
	}
	b.handleEvent(msgEvent(rosterGroup, "777@s.whatsapp.net", "g1", true, t0, text("x")))
	drain(b)
	b.handleEvent(groupRcpt("1001@s.whatsapp.net", types.ReceiptTypeRead, 1, "g1"))
	b.handleEvent(groupRcpt("1002@s.whatsapp.net", types.ReceiptTypeRead, 2, "g1"))
	if st := mustMsg(t, b, rosterGroup, "g1").Status; st != model.StatusDelivered {
		t.Fatalf("M2 rule: %v", st)
	}
	drain(b)
	close(release)
	waitTasks(b)
	if n := g.count("GetGroupInfo"); n != 1 {
		t.Fatalf("roster fetched %d times", n)
	}
	if st := mustMsg(t, b, rosterGroup, "g1").Status; st != model.StatusRead {
		t.Fatalf("after roster: %v", st)
	}
	if evs := ofType(drain(b), model.EventMessageStatus); len(evs) != 1 || evs[0].NewStatus != model.StatusRead {
		t.Fatalf("recompute events %+v", evs)
	}
	// A group change makes the roster stale: M2 rule again, then a refetch
	// that fails; within a minute no new fetch starts, after it one does.
	// g2 has no recipient snapshot (as from history sync).
	if err := b.st().SaveMessage(model.Message{ID: "g2", ChatID: rosterGroup, SenderID: "777@s.whatsapp.net", FromMe: true,
		At: t0, Kind: model.KindText, Text: "y", Status: model.StatusSent}); err != nil {
		t.Fatal(err)
	}
	b.handleEvent(&events.GroupInfo{JID: jid(rosterGroup)})
	fail.Store(true)
	b.handleEvent(groupRcpt("1001@s.whatsapp.net", types.ReceiptTypeRead, 3, "g2"))
	waitTasks(b)
	b.handleEvent(groupRcpt("1002@s.whatsapp.net", types.ReceiptTypeRead, 4, "g2"))
	waitTasks(b)
	if n := g.count("GetGroupInfo"); n != 2 {
		t.Fatalf("throttled fetches: %d", n)
	}
	if st := mustMsg(t, b, rosterGroup, "g2").Status; st != model.StatusDelivered {
		t.Fatalf("stale roster: %v", st)
	}
	clk.add(rosterRetryEvery + time.Second)
	fail.Store(false)
	b.handleEvent(groupRcpt("1002@s.whatsapp.net", types.ReceiptTypeDelivered, 5, "g2"))
	waitTasks(b)
	if n := g.count("GetGroupInfo"); n != 3 {
		t.Fatalf("retry fetches: %d", n)
	}
	if st := mustMsg(t, b, rosterGroup, "g2").Status; st != model.StatusRead {
		t.Fatalf("after retry: %v", st)
	}
	// recomputeGroupTicks without a roster, or with nothing to do, is a no-op.
	drain(b)
	b.recomputeGroupTicks("120363000000000009@g.us")
	b.recomputeGroupTicks(rosterGroup)
	if evs := drain(b); len(ofType(evs, model.EventMessageStatus)) != 0 {
		t.Fatalf("no-op recompute published %+v", evs)
	}
}

// A roster that arrives after the session changed does not touch the new
// session's store.
func TestRecomputeSkipsReplacedSession(t *testing.T) {
	b, g, _ := newGroupFake(t)
	release := make(chan struct{})
	g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) {
		<-release
		return sixGroup(), nil
	}
	b.handleEvent(msgEvent(rosterGroup, "777@s.whatsapp.net", "g1", true, t0, text("x")))
	b.handleEvent(groupRcpt("1001@s.whatsapp.net", types.ReceiptTypeRead, 1, "g1"))
	old := b.cur()
	b.sess.Store(&session{store: old.store, wa: old.wa}) // a different session object
	close(release)
	waitTasks(b)
	b.sess.Store(old)
	if st := mustMsg(t, b, rosterGroup, "g1").Status; st != model.StatusDelivered {
		t.Fatalf("status %v", st)
	}
}

func TestDirectReceipts(t *testing.T) {
	b, _ := newTestBackend(t)
	b.handleEvent(msgEvent(dm, "777@s.whatsapp.net", "d1", true, t0, text("hi")))
	drain(b)
	rcpt := func(typ types.ReceiptType, sec int) *events.Receipt {
		return &events.Receipt{MessageSource: types.MessageSource{Chat: jid(dm), Sender: jid("555:7@s.whatsapp.net")},
			MessageIDs: []string{"d1"}, Type: typ, Timestamp: t0.Add(time.Duration(sec) * time.Second)}
	}
	b.handleEvent(rcpt(types.ReceiptTypeDelivered, 1))
	evs := drain(b)
	if len(evs) != 2 || evs[0].Type != model.EventReceipt || evs[0].SenderID != dm || evs[0].NewStatus != model.StatusDelivered ||
		evs[1].Type != model.EventMessageStatus || evs[1].NewStatus != model.StatusDelivered {
		t.Fatalf("delivered events %+v", evs)
	}
	b.handleEvent(rcpt(types.ReceiptTypeRead, 2))
	b.handleEvent(rcpt(types.ReceiptTypePlayed, 3))
	b.handleEvent(rcpt(types.ReceiptTypeRead, 4)) // duplicate: nothing
	if st := mustMsg(t, b, dm, "d1").Status; st != model.StatusPlayed {
		t.Fatalf("status %v", st)
	}
	if n := len(drain(b)); n != 4 {
		t.Fatalf("%d events after read+played", n)
	}
	rs, err := b.st().Receipts(dm, "d1")
	if err != nil || len(rs) != 1 || rs[0].RecipientJID != dm || !rs[0].DeliveredAt.Equal(t0.Add(time.Second)) ||
		!rs[0].ReadAt.Equal(t0.Add(2*time.Second)) || !rs[0].PlayedAt.Equal(t0.Add(3*time.Second)) {
		t.Fatalf("receipts %+v %v", rs, err)
	}
	// A receipt without a time is stamped with the clock; LID chats are
	// canonicalised to the PN peer.
	b.handleEvent(msgEvent("999@s.whatsapp.net", "777@s.whatsapp.net", "n1", true, t0, text("to nine")))
	drain(b)
	b.handleEvent(&events.Receipt{MessageSource: types.MessageSource{Chat: jid("111@lid"), Sender: jid("111@lid")},
		MessageIDs: []string{"n1"}, Type: types.ReceiptTypeDelivered})
	evs = ofType(drain(b), model.EventReceipt)
	if len(evs) != 1 || evs[0].ChatID != "999@s.whatsapp.net" || evs[0].SenderID != "999@s.whatsapp.net" || evs[0].At.IsZero() {
		t.Fatalf("LID receipt %+v", evs)
	}
}

// Receipts the hook leaves to the built-in path.
func TestServerErrorKeepsDefault(t *testing.T) {
	b, _ := newTestBackend(t)
	s := b.cur()
	src := func(chat, sender string, fromMe bool) types.MessageSource {
		return types.MessageSource{Chat: jid(chat), Sender: jid(sender), IsFromMe: fromMe}
	}
	for name, v := range map[string]*events.Receipt{
		"server error": {MessageSource: src(dm, dm, false), MessageIDs: []string{"x"}, Type: types.ReceiptTypeServerError},
		"read self":    {MessageSource: src(dm, dm, true), MessageIDs: []string{"x"}, Type: types.ReceiptTypeReadSelf},
		"from me":      {MessageSource: src(dm, "777@s.whatsapp.net", true), MessageIDs: []string{"x"}, Type: types.ReceiptTypeRead},
		"retry":        {MessageSource: src(dm, dm, false), MessageIDs: []string{"x"}, Type: types.ReceiptTypeRetry},
		"no ids":       {MessageSource: src(dm, dm, false), Type: types.ReceiptTypeRead},
		"broadcast":    {MessageSource: src("status@broadcast", dm, false), MessageIDs: []string{"x"}, Type: types.ReceiptTypeRead},
		"newsletter":   {MessageSource: src("1@newsletter", dm, false), MessageIDs: []string{"x"}, Type: types.ReceiptTypeRead},
		"no sender":    {MessageSource: types.MessageSource{Chat: jid(group)}, MessageIDs: []string{"x"}, Type: types.ReceiptTypeRead},
		"no chat":      {MessageIDs: []string{"x"}, Type: types.ReceiptTypeRead},
	} {
		if b.onReceipt(s, v) {
			t.Errorf("%s handled", name)
		}
	}
	if b.onReceipt(s, nil) || b.onReceipt(nil, &events.Receipt{}) || b.onReceipt(&session{}, &events.Receipt{}) {
		t.Error("nil input handled")
	}
	// A server error still marks a pending message failed (built-in).
	b.handleEvent(msgEvent(dm, "777@s.whatsapp.net", "p1", true, t0, text("x")))
	if _, err := b.st().AdvanceStatus(dm, []string{"p1"}, model.StatusSent); err != nil {
		t.Fatal(err)
	}
	drain(b)
	b.handleEvent(&events.Receipt{MessageSource: src(dm, dm, false), MessageIDs: []string{"p1"}, Type: types.ReceiptTypeServerError})
	if evs := ofType(drain(b), model.EventReceipt); len(evs) != 0 {
		t.Fatalf("server error stored as a receipt: %+v", evs)
	}
	// A closed store logs and still advances the direct status path.
	_ = b.st().Close()
	if !b.onReceipt(s, &events.Receipt{MessageSource: src(dm, dm, false), MessageIDs: []string{"p1"}, Type: types.ReceiptTypeRead, Timestamp: t0}) {
		t.Fatal("closed store: not handled")
	}
}

func TestHistoryUserReceipts(t *testing.T) {
	b, g, _ := newGroupFake(t)
	_ = g
	b.handleEvent(msgEvent(rosterGroup, "777@s.whatsapp.net", "h1", true, t0, text("x")))
	b.handleEvent(msgEvent(rosterGroup, "999@s.whatsapp.net", "h2", false, t0, text("theirs")))
	b.handleEvent(msgEvent(dm, "777@s.whatsapp.net", "h3", true, t0, text("y")))
	drain(b)
	ur := func(user string, rec, read, played int64) *waWeb.UserReceipt {
		u := &waWeb.UserReceipt{UserJID: proto.String(user)}
		if rec != 0 {
			u.ReceiptTimestamp = proto.Int64(rec)
		}
		if read != 0 {
			u.ReadTimestamp = proto.Int64(read)
		}
		if played != 0 {
			u.PlayedTimestamp = proto.Int64(played)
		}
		return u
	}
	web := func(id string, fromMe bool, rs ...*waWeb.UserReceipt) *waHistorySync.HistorySyncMsg {
		return &waHistorySync.HistorySyncMsg{Message: &waWeb.WebMessageInfo{
			Key: &waCommon.MessageKey{RemoteJID: proto.String(rosterGroup), FromMe: proto.Bool(fromMe), ID: proto.String(id)}, UserReceipt: rs}}
	}
	ms := t0.Add(time.Minute).UnixMilli()
	conv := &waHistorySync.Conversation{ID: proto.String(rosterGroup), Messages: []*waHistorySync.HistorySyncMsg{
		web("h1", true,
			ur("999@s.whatsapp.net", 100, 200, 0),
			ur("111@lid", 50, 0, 0),               // same member by LID: fills nothing new
			ur("1001:3@s.whatsapp.net", ms, 0, 0), // milliseconds, device part
			ur("777@s.whatsapp.net", 1, 1, 1),     // ourselves
			ur("778@lid", 1, 1, 1),                // ourselves by LID
			ur("garbage@@", 1, 1, 1),
			ur("1002@s.whatsapp.net", 0, 0, 0)), // no time
		web("h2", false, ur("1003@s.whatsapp.net", 1, 1, 1)), // not ours
		web("zz", true, ur("1003@s.whatsapp.net", 1, 1, 1)),  // not stored
		web("", true, ur("1003@s.whatsapp.net", 1, 1, 1)),
		web("h1", true), // no receipts
		{},
	}}
	b.runHistoryHooks(conv)
	if evs := drain(b); len(evs) != 0 {
		t.Fatalf("history receipts published %+v", evs)
	}
	rs, err := b.st().Receipts(rosterGroup, "h1")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]store.Receipt{}
	for _, r := range rs {
		got[r.RecipientJID] = r
	}
	if len(got) != 2 || !got["999@s.whatsapp.net"].ReadAt.Equal(time.Unix(200, 0)) ||
		!got["999@s.whatsapp.net"].DeliveredAt.Equal(time.Unix(100, 0)) ||
		!got["1001@s.whatsapp.net"].DeliveredAt.Equal(t0.Add(time.Minute)) {
		t.Fatalf("history receipts %+v", rs)
	}
	// Direct chat: the recipient is the peer whatever JID form it carries.
	b.runHistoryHooks(&waHistorySync.Conversation{ID: proto.String("111@lid"), Messages: nil})
	b.runHistoryHooks(&waHistorySync.Conversation{ID: proto.String(dm), Messages: []*waHistorySync.HistorySyncMsg{
		{Message: &waWeb.WebMessageInfo{Key: &waCommon.MessageKey{RemoteJID: proto.String(dm), FromMe: proto.Bool(true), ID: proto.String("h3")},
			UserReceipt: []*waWeb.UserReceipt{ur("555:2@s.whatsapp.net", 0, 300, 0)}}},
	}})
	if rs, _ := b.st().Receipts(dm, "h3"); len(rs) != 1 || rs[0].RecipientJID != dm || !rs[0].ReadAt.Equal(time.Unix(300, 0)) {
		t.Fatalf("direct history receipts %+v", rs)
	}
	// Invalid and unsupported conversations, nil input: nothing happens.
	b.importHistoryReceipts(b.cur(), nil)
	b.importHistoryReceipts(nil, conv)
	b.importHistoryReceipts(b.cur(), &waHistorySync.Conversation{ID: proto.String("x@@")})
	b.importHistoryReceipts(b.cur(), &waHistorySync.Conversation{ID: proto.String("status@broadcast"),
		Messages: conv.Messages})
	// A closed store is logged.
	_ = b.st().Close()
	b.importHistoryReceipts(b.cur(), conv)
}

func TestReceiptTime(t *testing.T) {
	if !receiptTime(0).IsZero() || !receiptTime(-5).IsZero() {
		t.Fatal("non-positive")
	}
	if !receiptTime(1700000000).Equal(time.Unix(1700000000, 0)) {
		t.Fatal("seconds")
	}
	if !receiptTime(1700000000123).Equal(time.UnixMilli(1700000000123)) {
		t.Fatal("milliseconds")
	}
}

func TestSelfJIDs(t *testing.T) {
	b, _ := newPairedFake(t)
	got := b.selfJIDs()
	for _, want := range []string{"777@s.whatsapp.net", "778@lid"} {
		if !got[want] {
			t.Errorf("selfJIDs missing %s: %v", want, got)
		}
	}
	if len(backendWithClient(nil).selfJIDs()) != 0 {
		t.Fatal("no client")
	}
	if len(backendWithClient(&fakeWA{}).selfJIDs()) != 0 {
		t.Fatal("no device store")
	}
	if len(backendWithClient(newFakeWA()).selfJIDs()) != 0 {
		t.Fatal("unpaired")
	}
}

// A group where we are alone (or the roster lists only us) keeps the M2
// rule; store failures are logged without publishing.
func TestAggregateEdgeCases(t *testing.T) {
	b, g, _ := newGroupFake(t)
	g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) {
		return &types.GroupInfo{JID: jid(rosterGroup), Participants: []types.GroupParticipant{{JID: jid("777@s.whatsapp.net")}}}, nil
	}
	if _, err := b.roster(context.Background(), rosterGroup, rosterMaxAge); err != nil {
		t.Fatal(err)
	}
	b.handleEvent(msgEvent(rosterGroup, "777@s.whatsapp.net", "g1", true, t0, text("x")))
	b.handleEvent(groupRcpt("1001@s.whatsapp.net", types.ReceiptTypeRead, 1, "g1"))
	if st := mustMsg(t, b, rosterGroup, "g1").Status; st != model.StatusDelivered {
		t.Fatalf("alone: %v", st)
	}
	// No store on the current session: recompute does nothing.
	old := b.cur()
	b.sess.Store(&session{wa: old.wa})
	b.recomputeGroupTicks(rosterGroup)
	b.sess.Store(old)
	drain(b)
	_ = b.st().Close()
	b.applyAggregate(b.cur(), rosterGroup, []string{"g1"}, groupRoster{Members: []model.Member{{JID: "1@s.whatsapp.net"}}, FetchedAt: t0}, true)
	b.recomputeGroupTicks(rosterGroup)
	if evs := drain(b); len(evs) != 0 {
		t.Fatalf("closed store published %+v", evs)
	}
}

// threeGroup is rosterGroup with us and members 1001, 1002 (+ extra).
func threeGroup(extra ...string) func(context.Context, types.JID) (*types.GroupInfo, error) {
	return func(context.Context, types.JID) (*types.GroupInfo, error) {
		ps := []types.GroupParticipant{{JID: jid("777@s.whatsapp.net"), LID: jid("778@lid")},
			{JID: jid("1001@s.whatsapp.net")}, {JID: jid("1002@s.whatsapp.net")}}
		for _, e := range extra {
			ps = append(ps, types.GroupParticipant{JID: jid(e)})
		}
		return &types.GroupInfo{JID: jid(rosterGroup), Participants: ps}, nil
	}
}

func rowJIDs(t *testing.T, b *Backend, id string) string {
	t.Helper()
	got, err := b.st().ReceiptsOf(rosterGroup, []string{id})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, r := range got[id] {
		out = append(out, r.RecipientJID)
	}
	return strings.Join(out, ",")
}

// A member who joins after the message was sent is not waited for.
func TestSnapshotJoinerNotAwaited(t *testing.T) {
	b, g, _ := newGroupFake(t)
	g.groupInfo = threeGroup()
	ctx := context.Background()
	if _, err := b.roster(ctx, rosterGroup, rosterMaxAge); err != nil {
		t.Fatal(err)
	}
	b.handleEvent(msgEvent(rosterGroup, "777@s.whatsapp.net", "s1", true, t0, text("echo from our phone")))
	if got := rowJIDs(t, b, "s1"); got != "1001@s.whatsapp.net,1002@s.whatsapp.net,777@s.whatsapp.net" {
		t.Fatalf("snapshot rows %q", got)
	}
	g.groupInfo = threeGroup("1003@s.whatsapp.net")
	b.handleEvent(&events.GroupInfo{JID: jid(rosterGroup), Join: []types.JID{jid("1003@s.whatsapp.net")}})
	if _, err := b.roster(ctx, rosterGroup, rosterMaxAge); err != nil {
		t.Fatal(err)
	}
	b.handleEvent(groupRcpt("1001@s.whatsapp.net", types.ReceiptTypeRead, 1, "s1"))
	b.handleEvent(groupRcpt("1002@s.whatsapp.net", types.ReceiptTypeRead, 2, "s1"))
	if st := mustMsg(t, b, rosterGroup, "s1").Status; st != model.StatusRead {
		t.Fatalf("all snapshot members read: %v", st)
	}
	// A message sent after the join waits for the new member too.
	b.handleEvent(msgEvent(rosterGroup, "777@s.whatsapp.net", "s2", true, t0, text("later")))
	b.handleEvent(groupRcpt("1001@s.whatsapp.net", types.ReceiptTypeRead, 3, "s2"))
	b.handleEvent(groupRcpt("1002@s.whatsapp.net", types.ReceiptTypeRead, 4, "s2"))
	if st := mustMsg(t, b, rosterGroup, "s2").Status; st == model.StatusRead {
		t.Fatal("read before the new member read")
	}
	// Message info lists exactly the snapshot recipients.
	info, err := b.MessageInfoOf(ctx, rosterGroup, "s1")
	if err != nil || len(info.Recipients) != 2 || info.Recipients[0].Status != model.StatusRead {
		t.Fatalf("info %+v %v", info.Recipients, err)
	}
	for _, r := range info.Recipients {
		if r.JID == "1003@s.whatsapp.net" || r.JID == "777@s.whatsapp.net" {
			t.Fatalf("info lists %s", r.JID)
		}
	}
	// Receipts from our own account never count or mark anything.
	if !b.onReceipt(b.cur(), groupRcpt("778@lid", types.ReceiptTypeRead, 5, "s2")) {
		t.Fatal("own receipt not handled")
	}
}

// The member list fetched because somebody left is not thrown away by the
// other hooks of that event, which call the cached list stale: an answer
// that came before them left the ticks as they were.
func TestLeaveRefetchStaysFresh(t *testing.T) {
	hookMu.Lock()
	hooks := eventHooks
	var waiting []eventHook // the answer is there before the next hook runs
	for _, h := range hooks {
		waiting = append(waiting, func(b *Backend, s *session, evt any) { h(b, s, evt); waitTasks(b) })
	}
	eventHooks = waiting
	hookMu.Unlock()
	t.Cleanup(func() { hookMu.Lock(); eventHooks = hooks; hookMu.Unlock() })

	b, g, _ := newGroupFake(t)
	g.groupInfo = threeGroup()
	if _, err := b.roster(context.Background(), rosterGroup, rosterMaxAge); err != nil {
		t.Fatal(err)
	}
	b.handleEvent(msgEvent(rosterGroup, "777@s.whatsapp.net", "s1", true, t0, text("x")))
	before := g.count("GetGroupInfo")
	b.handleEvent(&events.GroupInfo{JID: jid(rosterGroup), Leave: []types.JID{jid("1002@s.whatsapp.net")}})
	waitTasks(b)
	if n := g.count("GetGroupInfo") - before; n != 1 {
		t.Fatalf("%d fetches", n)
	}
	if r, ok := b.cachedRoster(rosterGroup); !ok || r.FetchedAt.IsZero() {
		t.Fatalf("the fetched list is stale already: %v %v", ok, r.FetchedAt)
	}
}

// A snapshot member who leaves is no longer waited for: the leave event
// refetches the roster and recomputes the ticks.
func TestSnapshotLeaverExcluded(t *testing.T) {
	b, g, _ := newGroupFake(t)
	g.groupInfo = threeGroup()
	ctx := context.Background()
	if _, err := b.roster(ctx, rosterGroup, rosterMaxAge); err != nil {
		t.Fatal(err)
	}
	b.handleEvent(msgEvent(rosterGroup, "777@s.whatsapp.net", "s1", true, t0, text("x")))
	b.handleEvent(groupRcpt("1001@s.whatsapp.net", types.ReceiptTypeRead, 1, "s1"))
	if st := mustMsg(t, b, rosterGroup, "s1").Status; st == model.StatusRead {
		t.Fatalf("read with 1002 pending: %v", st)
	}
	g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) {
		return &types.GroupInfo{JID: jid(rosterGroup), Participants: []types.GroupParticipant{
			{JID: jid("777@s.whatsapp.net")}, {JID: jid("1001@s.whatsapp.net")}}}, nil
	}
	before := g.count("GetGroupInfo")
	b.handleEvent(&events.GroupInfo{JID: jid(rosterGroup), Leave: []types.JID{jid("1002@s.whatsapp.net")}})
	waitTasks(b)
	if g.count("GetGroupInfo") != before+1 {
		t.Fatal("leave did not refetch the roster")
	}
	if st := mustMsg(t, b, rosterGroup, "s1").Status; st != model.StatusRead {
		t.Fatalf("after the leaver left: %v", st)
	}
	// The leaver stays in message info (it was a recipient).
	if info, _ := b.MessageInfoOf(ctx, rosterGroup, "s1"); len(info.Recipients) != 2 {
		t.Fatalf("info %+v", info.Recipients)
	}
	// Nothing waits now, we leave ourselves, a closed store: no fetch.
	before = g.count("GetGroupInfo")
	b.handleEvent(&events.GroupInfo{JID: jid(rosterGroup), Leave: []types.JID{jid("1001@s.whatsapp.net")}})
	b.handleEvent(msgEvent(rosterGroup, "777@s.whatsapp.net", "s2", true, t0, text("y")))
	b.handleEvent(&events.GroupInfo{JID: jid(rosterGroup), Leave: []types.JID{jid("778:2@lid")}})
	b.onMembersLeft(nil, rosterGroup, nil)
	waitTasks(b)
	if g.count("GetGroupInfo") != before {
		t.Fatalf("needless fetches: %d", g.count("GetGroupInfo")-before)
	}
}

// Without a cached roster at send time there is no snapshot: the M2 rule,
// then the current roster.
func TestSnapshotNoRosterFallback(t *testing.T) {
	b, g, _ := newGroupFake(t)
	release := make(chan struct{})
	g.groupInfo = func(ctx context.Context, j types.JID) (*types.GroupInfo, error) {
		<-release
		return threeGroup("1003@s.whatsapp.net")(ctx, j)
	}
	b.handleEvent(msgEvent(rosterGroup, "777@s.whatsapp.net", "s1", true, t0, text("x")))
	if got := rowJIDs(t, b, "s1"); got != "" {
		t.Fatalf("snapshot without roster: %q", got)
	}
	b.handleEvent(groupRcpt("1001@s.whatsapp.net", types.ReceiptTypeRead, 1, "s1"))
	b.handleEvent(groupRcpt("1002@s.whatsapp.net", types.ReceiptTypeRead, 2, "s1"))
	if st := mustMsg(t, b, rosterGroup, "s1").Status; st != model.StatusDelivered {
		t.Fatalf("M2 rule: %v", st)
	}
	close(release)
	waitTasks(b)
	if st := mustMsg(t, b, rosterGroup, "s1").Status; st != model.StatusDelivered {
		t.Fatalf("current roster waits for 1003: %v", st)
	}
	// History messages never get a snapshot.
	seedRow(t, b, model.Message{ID: "h", ChatID: rosterGroup, SenderID: "777@s.whatsapp.net", FromMe: true, At: t0, Status: model.StatusSent})
	b.snapshotOnStored(b.cur(), mustMsg(t, b, rosterGroup, "h"), false)
	if got := rowJIDs(t, b, "h"); got != "" {
		t.Fatalf("history snapshot %q", got)
	}
}

// An early receipt (before the send returns) sees the snapshot of its
// message: the receipt's time survives and the marker is there.
func TestSnapshotEarlyReceipt(t *testing.T) {
	b, g, _ := newGroupFake(t)
	g.groupInfo = threeGroup()
	if _, err := b.roster(context.Background(), rosterGroup, rosterMaxAge); err != nil {
		t.Fatal(err)
	}
	g.send = func(_ context.Context, chat types.JID, _ *waE2E.Message, extra whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		b.handleEvent(groupRcpt("1001@s.whatsapp.net", types.ReceiptTypeRead, 1, extra.ID))
		return whatsmeow.SendResponse{ID: extra.ID}, nil
	}
	m, err := b.SendText(context.Background(), rosterGroup, "hi")
	if err != nil {
		t.Fatal(err)
	}
	if got := rowJIDs(t, b, m.ID); got != "1001@s.whatsapp.net,1002@s.whatsapp.net,777@s.whatsapp.net" {
		t.Fatalf("rows %q", got)
	}
	rs, _ := b.st().ReceiptsOf(rosterGroup, []string{m.ID})
	if !rs[m.ID][0].ReadAt.Equal(t0.Add(time.Second)) {
		t.Fatalf("early read lost: %+v", rs[m.ID])
	}
	if st := mustMsg(t, b, rosterGroup, m.ID).Status; st == model.StatusRead {
		t.Fatalf("read with 1002 pending")
	}
	b.handleEvent(groupRcpt("1002@s.whatsapp.net", types.ReceiptTypeRead, 2, m.ID))
	if st := mustMsg(t, b, rosterGroup, m.ID).Status; st != model.StatusRead {
		t.Fatalf("all read: %v", st)
	}
}

// The stored hook: skips, a direct write right after the row, and write
// failures.
func TestSnapshotOnStored(t *testing.T) {
	b, g, _ := newGroupFake(t)
	lg := &recordLog{Logger: waLog.Noop}
	b.log = lg
	g.groupInfo = threeGroup()
	if _, err := b.roster(context.Background(), rosterGroup, rosterMaxAge); err != nil {
		t.Fatal(err)
	}
	s := b.cur()
	own := func(id string) model.Message {
		m := model.Message{ID: id, ChatID: rosterGroup, SenderID: "777@s.whatsapp.net", FromMe: true, Kind: model.KindText, At: t0, Status: model.StatusSent}
		seedRow(t, b, m)
		return m
	}
	for _, m := range []model.Message{
		{ID: "x1", ChatID: rosterGroup},                                          // not ours
		{ID: "x2", ChatID: rosterGroup, FromMe: true, Kind: model.KindPinNotice}, // notice
		{ID: "", ChatID: rosterGroup, FromMe: true},
		{ID: "x3", ChatID: dm, FromMe: true},                        // direct chat
		{ID: "x4", ChatID: "x@@", FromMe: true},                     // invalid
		{ID: "x5", ChatID: "120363000000000009@g.us", FromMe: true}, // no roster
	} {
		b.snapshotOnStored(s, m, true)
		if m.ID != "" && m.ChatID == rosterGroup {
			if got := rowJIDs(t, b, m.ID); got != "" {
				t.Fatalf("skip %s wrote %q", m.ID, got)
			}
		}
	}
	b.snapshotOnStored(nil, own("n"), true)
	b.snapshotOnStored(&session{}, own("n2"), true)
	if rowJIDs(t, b, "n")+rowJIDs(t, b, "n2") != "" {
		t.Fatal("nil session wrote rows")
	}
	// Written at once, members then our marker.
	b.snapshotOnStored(s, own("m1"), true)
	if got := rowJIDs(t, b, "m1"); got != "1001@s.whatsapp.net,1002@s.whatsapp.net,777@s.whatsapp.net" {
		t.Fatalf("rows %q", got)
	}
	// Not logged in: no marker, no snapshot.
	b2, g2, _ := newGroupFake(t)
	g2.groupInfo = threeGroup()
	if _, err := b2.roster(context.Background(), rosterGroup, rosterMaxAge); err != nil {
		t.Fatal(err)
	}
	g2.dev.ID = nil
	m := model.Message{ID: "y", ChatID: rosterGroup, SenderID: "777@s.whatsapp.net", FromMe: true, At: t0, Status: model.StatusSent}
	seedRow(t, b2, m)
	b2.snapshotOnStored(b2.cur(), m, true)
	if got := rowJIDs(t, b2, "y"); got != "" {
		t.Fatalf("logged out wrote %q", got)
	}
	// A failing write is logged.
	z := own("z")
	_ = b.st().Close()
	b.snapshotOnStored(s, z, true)
	if !strings.Contains(logged(lg), "recipient snapshot") {
		t.Fatal("failed snapshot not logged")
	}
}

// Rows stored under a member's LID before the LID store knew it are folded
// into the member: for the ticks and in message info.
func TestFoldPreMappingLID(t *testing.T) {
	b, g, _ := newGroupFake(t)
	g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) {
		return &types.GroupInfo{JID: jid(rosterGroup), Participants: []types.GroupParticipant{
			{JID: jid("777@s.whatsapp.net")}, {JID: jid("1001@s.whatsapp.net"), LID: jid("3333@lid")},
			{JID: jid("1002@s.whatsapp.net")}}}, nil
	}
	ctx := context.Background()
	if _, err := b.roster(ctx, rosterGroup, rosterMaxAge); err != nil {
		t.Fatal(err)
	}
	b.handleEvent(msgEvent(rosterGroup, "777@s.whatsapp.net", "s1", true, t0, text("x")))
	b.handleEvent(groupRcpt("3333@lid", types.ReceiptTypeRead, 1, "s1"))
	b.handleEvent(groupRcpt("1002@s.whatsapp.net", types.ReceiptTypeRead, 2, "s1"))
	if st := mustMsg(t, b, rosterGroup, "s1").Status; st != model.StatusRead {
		t.Fatalf("folded LID read: %v", st)
	}
	info, err := b.MessageInfoOf(ctx, rosterGroup, "s1")
	if err != nil || len(info.Recipients) != 2 {
		t.Fatalf("snapshot info %+v %v", info.Recipients, err)
	}
	by := recipientsByJID(info.Recipients)
	if r := by["1001@s.whatsapp.net"]; !r.ReadAt.Equal(t0.Add(time.Second)) || r.Status != model.StatusRead {
		t.Fatalf("1001 %+v", info.Recipients)
	}
	// Without a snapshot (history) the current-roster path folds too.
	if err := b.st().SaveMessage(model.Message{ID: "h1", ChatID: rosterGroup, SenderID: "777@s.whatsapp.net", FromMe: true,
		At: t0, Kind: model.KindText, Text: "old", Status: model.StatusSent}); err != nil {
		t.Fatal(err)
	}
	b.handleEvent(groupRcpt("3333@lid", types.ReceiptTypeDelivered, 3, "h1"))
	info, err = b.MessageInfoOf(ctx, rosterGroup, "h1")
	if err != nil || len(info.Recipients) != 2 || recipientsByJID(info.Recipients)["1001@s.whatsapp.net"].Status != model.StatusDelivered {
		t.Fatalf("history info %+v %v", info.Recipients, err)
	}
}

func TestFoldRows(t *testing.T) {
	at := func(s int) time.Time { return t0.Add(time.Duration(s) * time.Second) }
	rs := []store.Receipt{
		{RecipientJID: "1@s", DeliveredAt: at(5), ReadAt: at(9)},
		{RecipientJID: "9@lid", DeliveredAt: at(3), PlayedAt: at(10)},
		{RecipientJID: "2@s"},
	}
	got := foldRows(rs, map[string]string{"9@lid": "1@s"})
	want := []store.Receipt{{RecipientJID: "1@s", DeliveredAt: at(3), ReadAt: at(9), PlayedAt: at(10)}, {RecipientJID: "2@s"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("fold = %+v", got)
	}
	if rs[1].RecipientJID != "9@lid" {
		t.Fatal("input modified")
	}
	if got := foldRows(rs, nil); len(got) != 3 {
		t.Fatal("no mapping changed rows")
	}
	if lidToPN(groupRoster{}) != nil {
		t.Fatal("empty roster mapping")
	}
}

// A receipt that changes no row (duplicate) does not touch the ticks or
// start a roster fetch.
func TestDuplicateReceiptSkipsAggregate(t *testing.T) {
	b, g, clk := newGroupFake(t)
	g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) { return nil, errors.New("offline") }
	b.handleEvent(msgEvent(rosterGroup, "777@s.whatsapp.net", "s1", true, t0, text("x")))
	b.handleEvent(groupRcpt("1001@s.whatsapp.net", types.ReceiptTypeRead, 1, "s1"))
	waitTasks(b)
	n := g.count("GetGroupInfo")
	clk.add(10 * time.Minute)
	b.handleEvent(groupRcpt("1001@s.whatsapp.net", types.ReceiptTypeRead, 2, "s1"))
	b.handleEvent(groupRcpt("1001@s.whatsapp.net", types.ReceiptTypeRead, 2, "unknown"))
	waitTasks(b)
	if g.count("GetGroupInfo") != n {
		t.Fatal("duplicate receipt started a fetch")
	}
	if evs := dropType(drain(b), model.EventReceipt); len(ofType(evs, model.EventMessageStatus)) != 1 {
		t.Fatalf("status events %+v", evs)
	}
}
