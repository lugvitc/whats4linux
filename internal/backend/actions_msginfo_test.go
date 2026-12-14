package backend

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"

	"github.com/lugvitc/whats4linux/internal/model"
)

func recipientsByJID(rs []model.RecipientStatus) map[string]model.RecipientStatus {
	out := map[string]model.RecipientStatus{}
	for _, r := range rs {
		out[r.JID] = r
	}
	return out
}

func TestMessageInfoGroup(t *testing.T) {
	b, g, _ := newGroupFake(t)
	g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) { return sixGroup(), nil }
	b.handleEvent(msgEvent(rosterGroup, "777@s.whatsapp.net", "g1", true, t0, text("hello")))
	for i, ev := range []*events.Receipt{
		groupRcpt("1001@s.whatsapp.net", types.ReceiptTypeDelivered, 1, "g1"),
		groupRcpt("1001@s.whatsapp.net", types.ReceiptTypeRead, 5, "g1"),
		groupRcpt("1002@s.whatsapp.net", types.ReceiptTypeRead, 3, "g1"), // read, delivery unknown
		groupRcpt("1003@s.whatsapp.net", types.ReceiptTypeDelivered, 2, "g1"),
		groupRcpt("111@lid", types.ReceiptTypeDelivered, 4, "g1"),             // 999 by LID
		groupRcpt("4444@s.whatsapp.net", types.ReceiptTypeRead, 6, "g1"),      // left the group
		groupRcpt("1004@s.whatsapp.net", types.ReceiptTypeDelivered, 2, "g1"), // ties 1003 on time
	} {
		_ = i
		b.handleEvent(ev)
	}
	info, err := b.MessageInfoOf(context.Background(), rosterGroup, "g1")
	if err != nil {
		t.Fatal(err)
	}
	if info.ChatID != rosterGroup || info.MessageID != "g1" || !info.SentAt.Equal(t0) {
		t.Fatalf("info header %+v", info)
	}
	var order []string
	for _, r := range info.Recipients {
		order = append(order, r.JID)
	}
	want := []string{
		"4444@s.whatsapp.net", // read at 6 (left, still listed)
		"1001@s.whatsapp.net", // read at 5
		"1002@s.whatsapp.net", // read at 3
		"999@s.whatsapp.net",  // delivered at 4
		"1003@s.whatsapp.net", // delivered at 2, name "+1003" < "+1004"
		"1004@s.whatsapp.net",
	}
	if strings.Join(order, " ") != strings.Join(want, " ") {
		t.Fatalf("order %v, want %v", order, want)
	}
	by := recipientsByJID(info.Recipients)
	if r := by["1001@s.whatsapp.net"]; r.Status != model.StatusRead || !r.DeliveredAt.Equal(t0.Add(time.Second)) || !r.ReadAt.Equal(t0.Add(5*time.Second)) {
		t.Fatalf("1001 %+v", r)
	}
	if r := by["1002@s.whatsapp.net"]; !r.DeliveredAt.IsZero() || r.Status != model.StatusRead {
		t.Fatalf("1002 %+v", r)
	}
	if r := by["999@s.whatsapp.net"]; r.Name != "Nine Nine" || r.Status != model.StatusDelivered {
		t.Fatalf("999 %+v", r)
	}
	if r := by["4444@s.whatsapp.net"]; r.Name != "+4444" {
		t.Fatalf("leaver %+v", r)
	}
	if _, ok := by["777@s.whatsapp.net"]; ok {
		t.Fatal("we are listed")
	}
	// A member without any receipt is Sent; a new member joins.
	g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) {
		gi := sixGroup()
		gi.Participants = append(gi.Participants, types.GroupParticipant{JID: jid("1005@s.whatsapp.net")},
			types.GroupParticipant{JID: jid("1005@s.whatsapp.net")}) // listed twice
		return gi, nil
	}
	b.handleEvent(&events.GroupInfo{JID: jid(rosterGroup)}) // stale → refetch
	info, err = b.MessageInfoOf(context.Background(), rosterGroup, "g1")
	if err != nil {
		t.Fatal(err)
	}
	last := info.Recipients[len(info.Recipients)-1]
	if len(info.Recipients) != 7 || last.JID != "1005@s.whatsapp.net" || last.Status != model.StatusSent || !last.DeliveredAt.IsZero() {
		t.Fatalf("new member %+v", info.Recipients)
	}
	// Roster fetch fails: the cached roster is used.
	g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) { return nil, errors.New("offline") }
	b.handleEvent(&events.GroupInfo{JID: jid(rosterGroup)})
	if info, err = b.MessageInfoOf(context.Background(), rosterGroup, "g1"); err != nil || len(info.Recipients) != 7 {
		t.Fatalf("cached fallback %d %v", len(info.Recipients), err)
	}
}

// Without any roster (fetch failure, nothing cached) only recipients with
// receipts are listed; a cancelled ctx during the fetch is an error.
func TestMessageInfoRosterFailure(t *testing.T) {
	b, g, _ := newGroupFake(t)
	g.groupInfo = func(context.Context, types.JID) (*types.GroupInfo, error) { return nil, errors.New("offline") }
	b.handleEvent(msgEvent(rosterGroup, "777@s.whatsapp.net", "g1", true, t0, text("hello")))
	b.handleEvent(groupRcpt("1001@s.whatsapp.net", types.ReceiptTypeRead, 1, "g1"))
	b.handleEvent(groupRcpt("777@s.whatsapp.net", types.ReceiptTypeRead, 1, "g1")) // ourselves
	waitTasks(b)
	info, err := b.MessageInfoOf(context.Background(), rosterGroup, "g1")
	if err != nil || len(info.Recipients) != 1 || info.Recipients[0].JID != "1001@s.whatsapp.net" {
		t.Fatalf("receipts only %+v %v", info.Recipients, err)
	}
	block := make(chan struct{})
	defer close(block)
	g.groupInfo = func(ctx context.Context, _ types.JID) (*types.GroupInfo, error) {
		<-block
		return nil, errors.New("late")
	}
	// The failed fetch above started the roster backoff; a group change
	// clears it so the next call fetches again.
	b.handleEvent(&events.GroupInfo{JID: jid(rosterGroup)})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := b.MessageInfoOf(ctx, rosterGroup, "g1"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("ctx during fetch: %v", err)
	}
}

func TestMessageInfoDirect(t *testing.T) {
	b, _ := newTestBackend(t)
	b.handleEvent(msgEvent(dm, "777@s.whatsapp.net", "d1", true, t0, text("hi")))
	b.handleEvent(msgEvent(dm, "777@s.whatsapp.net", "d2", true, t0, text("old")))
	b.handleEvent(msgEvent(dm, "777@s.whatsapp.net", "d3", true, t0, text("none")))
	rcpt := func(typ types.ReceiptType, sec int, id string) *events.Receipt {
		return &events.Receipt{MessageSource: types.MessageSource{Chat: jid(dm), Sender: jid(dm)},
			MessageIDs: []string{id}, Type: typ, Timestamp: t0.Add(time.Duration(sec) * time.Second)}
	}
	b.handleEvent(rcpt(types.ReceiptTypeDelivered, 1, "d1"))
	b.handleEvent(rcpt(types.ReceiptTypeRead, 2, "d1"))
	info, err := b.MessageInfoOf(context.Background(), dm, "d1")
	if err != nil {
		t.Fatal(err)
	}
	if len(info.Recipients) != 1 {
		t.Fatalf("direct recipients %+v", info.Recipients)
	}
	r := info.Recipients[0]
	if r.JID != dm || r.Name != "Five" || r.Status != model.StatusRead || info.Status != model.StatusRead ||
		!r.DeliveredAt.Equal(t0.Add(time.Second)) || !r.ReadAt.Equal(t0.Add(2*time.Second)) || !r.PlayedAt.IsZero() {
		t.Fatalf("peer %+v (info %+v)", r, info)
	}
	// Ticks from before per-recipient receipts: the message status, no times.
	if _, err := b.st().AdvanceStatus(dm, []string{"d2"}, model.StatusRead); err != nil {
		t.Fatal(err)
	}
	if info, _ := b.MessageInfoOf(context.Background(), dm, "d2"); info.Recipients[0].Status != model.StatusRead || !info.Recipients[0].ReadAt.IsZero() {
		t.Fatalf("legacy %+v", info.Recipients)
	}
	// No receipt at all: Sent.
	if info, _ := b.MessageInfoOf(context.Background(), dm, "d3"); info.Recipients[0].Status != model.StatusSent {
		t.Fatalf("none %+v", info.Recipients)
	}
	// A row under an unmapped LID fills the times the peer row lacks; the
	// LID form of the chat resolves to the PN chat.
	b.handleEvent(msgEvent("999@s.whatsapp.net", "777@s.whatsapp.net", "n1", true, t0, text("to nine")))
	if _, err := b.st().UpsertReceipts("999@s.whatsapp.net", []string{"n1"}, "222@lid", model.StatusPlayed, t0.Add(9*time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := b.st().UpsertReceipts("999@s.whatsapp.net", []string{"n1"}, "999@s.whatsapp.net", model.StatusRead, t0.Add(3*time.Second)); err != nil {
		t.Fatal(err)
	}
	info, err = b.MessageInfoOf(context.Background(), "111@lid", "n1")
	if err != nil || len(info.Recipients) != 1 {
		t.Fatalf("lid chat %+v %v", info, err)
	}
	if r := info.Recipients[0]; r.JID != "999@s.whatsapp.net" || r.Status != model.StatusPlayed ||
		!r.ReadAt.Equal(t0.Add(3*time.Second)) || !r.PlayedAt.Equal(t0.Add(9*time.Second)) {
		t.Fatalf("merged peer %+v", r)
	}
}

// Broadcast lists: the receipts hook stores none (empty in practice); rows
// that exist are listed.
func TestMessageInfoBroadcast(t *testing.T) {
	b, _ := newTestBackend(t)
	const bc = "1234@broadcast"
	b.handleEvent(msgEvent(bc, "777@s.whatsapp.net", "b1", true, t0, text("to many")))
	if _, err := b.st().UpsertReceipts(bc, []string{"b1"}, dm, model.StatusDelivered, t0); err != nil {
		t.Fatal(err)
	}
	info, err := b.MessageInfoOf(context.Background(), bc, "b1")
	if err != nil || len(info.Recipients) != 1 || info.Recipients[0].Name != "Five" {
		t.Fatalf("broadcast %+v %v", info, err)
	}
}

func TestMessageInfoErrors(t *testing.T) {
	b, _ := newTestBackend(t)
	ctx := context.Background()
	b.handleEvent(msgEvent(dm, dm, "theirs", false, t0, text("x")))
	b.handleEvent(msgEvent(dm, "777@s.whatsapp.net", "mine", true, t0, text("y")))
	if err := b.st().SaveMessage(model.Message{ID: "pin", ChatID: dm, SenderID: "777@s.whatsapp.net", FromMe: true,
		At: t0, Kind: model.KindPinNotice, ReplyToID: "mine"}); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		chat, id string
		want     error
	}{
		"not ours":     {dm, "theirs", model.ErrNotAllowed},
		"notice":       {dm, "pin", model.ErrNotAllowed},
		"unknown":      {dm, "nope", model.ErrNotFound},
		"unknown chat": {"404@s.whatsapp.net", "mine", model.ErrNotFound},
		"bad chat":     {"x@@", "mine", model.ErrNotFound},
		"empty chat":   {"", "mine", model.ErrNotFound},
		"empty id":     {dm, "", model.ErrNotFound},
		"huge chat":    {strings.Repeat("9", 1<<20) + "@s.whatsapp.net", "mine", model.ErrNotFound},
		"bad utf8":     {dm, "\xff\xfe", model.ErrNotFound},
	} {
		if _, err := b.MessageInfoOf(ctx, tc.chat, tc.id); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := b.MessageInfoOf(cctx, dm, "mine"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
	_ = b.Close()
	if _, err := b.MessageInfoOf(ctx, dm, "mine"); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed: %v", err)
	}
}

// Store failures after the message lookup are returned as is.
func TestMessageInfoStoreErrors(t *testing.T) {
	b, _ := newTestBackend(t)
	b.handleEvent(msgEvent(dm, "777@s.whatsapp.net", "mine", true, t0, text("y")))
	if _, err := b.st().UpsertReceipts(dm, []string{"mine"}, dm, model.StatusRead, t0); err != nil {
		t.Fatal(err)
	}
	execStore(t, b, `UPDATE message_receipts SET read_at = 'bad'`)
	if _, err := b.MessageInfoOf(context.Background(), dm, "mine"); err == nil || errors.Is(err, model.ErrNotFound) {
		t.Fatalf("corrupt receipt: %v", err)
	}
	execStore(t, b, `UPDATE messages SET ts = 'bad'`)
	if _, err := b.MessageInfoOf(context.Background(), dm, "mine"); err == nil || errors.Is(err, model.ErrNotFound) {
		t.Fatalf("corrupt message: %v", err)
	}
}

func TestSortRecipients(t *testing.T) {
	at := func(s int) time.Time { return t0.Add(time.Duration(s) * time.Second) }
	rs := []model.RecipientStatus{
		{JID: "b", Name: "B", Status: model.StatusSent},
		{JID: "a2", Name: "A", Status: model.StatusSent},
		{JID: "a1", Name: "A", Status: model.StatusSent},
		{JID: "r", Name: "R", Status: model.StatusRead, ReadAt: at(1)},
		{JID: "p", Name: "P", Status: model.StatusPlayed, PlayedAt: at(0)},
		{JID: "r2", Name: "Z", Status: model.StatusRead, DeliveredAt: at(9), ReadAt: at(2)},
	}
	sortRecipients(rs)
	var got []string
	for _, r := range rs {
		got = append(got, r.JID)
	}
	if strings.Join(got, ",") != "p,r2,r,a1,a2,b" {
		t.Fatalf("order %v", got)
	}
	sortRecipients(nil)
}

// execStore runs stmt on the data store through a second connection.
func execStore(t *testing.T, b *Backend, stmt string) {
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
