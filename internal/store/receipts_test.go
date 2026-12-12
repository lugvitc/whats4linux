package store

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// Advance-only rules of UpsertReceipts as the M3 tick aggregate relies on
// them: a played receipt is never undone by a later read one, the same
// status keeps the earliest time, unstored messages are skipped and rows
// follow their message (delete cascade, LID→PN rewrite).
func TestUpsertReceiptsAdvanceOnly(t *testing.T) {
	s := newTestStore(t)
	const g = "g@g.us"
	mustSave(t, s, msg(g, "a", 1, "a"))
	t10, t20, t30 := time.Unix(10, 0), time.Unix(20, 0), time.Unix(30, 0)
	if _, err := s.UpsertReceipts(g, []string{"a"}, "r@s", model.StatusPlayed, t20); err != nil {
		t.Fatal(err)
	}
	// A later read receipt fills read_at (unknown so far) but played stays.
	if got, _ := s.UpsertReceipts(g, []string{"a"}, "r@s", model.StatusRead, t30); len(got) != 1 {
		t.Fatalf("read after played = %v", got)
	}
	if got, _ := s.UpsertReceipts(g, []string{"a"}, "r@s", model.StatusPlayed, t10); got != nil {
		t.Fatalf("second played changed %v", got)
	}
	rs, _ := s.Receipts(g, "a")
	if len(rs) != 1 || !rs[0].PlayedAt.Equal(t20) || !rs[0].ReadAt.Equal(t30) {
		t.Fatalf("receipt = %+v", rs)
	}
	c, _ := s.ReceiptCounts(g, []string{"a"}, nil)
	if c["a"] != (ReceiptCount{Delivered: 1, Read: 1, Played: 1}) {
		t.Fatalf("played counts = %+v", c)
	}
	// Unstored message: skipped, nothing stored.
	if got, err := s.UpsertReceipts(g, []string{"zz"}, "r@s", model.StatusRead, t10); err != nil || got != nil {
		t.Fatalf("unstored = %v %v", got, err)
	}
	// LID→PN merge carries the rows (ON UPDATE CASCADE of the chat key).
	const lidChat, pnChat = "111@lid", "999@s.whatsapp.net"
	mustSave(t, s, msg(lidChat, "x", 1, "x"))
	if _, err := s.UpsertReceipts(lidChat, []string{"x"}, lidChat, model.StatusRead, t10); err != nil {
		t.Fatal(err)
	}
	if err := s.MergeChat(lidChat, pnChat); err != nil {
		t.Fatal(err)
	}
	if rs, _ := s.Receipts(pnChat, "x"); len(rs) != 1 || !rs[0].ReadAt.Equal(t10) {
		t.Fatalf("receipts after merge = %+v", rs)
	}
	// Delete cascades.
	mustExec(t, s, `DELETE FROM messages WHERE chat_jid = ? AND id = 'a'`, g)
	if n := count(t, s, `SELECT COUNT(*) FROM message_receipts WHERE chat_jid = ?`, g); n != 0 {
		t.Fatalf("rows after delete = %d", n)
	}
}

func TestReceiptCounts(t *testing.T) {
	s := newTestStore(t)
	const g = "g@g.us"
	for _, id := range []string{"a", "b", "c"} {
		mustSave(t, s, msg(g, id, 1, id))
	}
	at := time.Unix(10, 0)
	up := func(id, r string, st model.MessageStatus) {
		t.Helper()
		if _, err := s.UpsertReceipts(g, []string{id}, r, st, at); err != nil {
			t.Fatal(err)
		}
	}
	up("a", "1@s", model.StatusDelivered)
	up("a", "2@s", model.StatusRead) // read without delivered counts as delivered
	up("a", "3@s", model.StatusPlayed)
	up("a", "left@s", model.StatusRead)
	up("b", "1@s", model.StatusDelivered)
	got, err := s.ReceiptCounts(g, []string{"a", "b", "c", "zz", "a"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]ReceiptCount{"a": {Delivered: 4, Read: 3, Played: 1}, "b": {Delivered: 1}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("counts = %+v", got)
	}
	// Restricted to current members: the leaver does not count.
	among := map[string]bool{"1@s": true, "2@s": true, "3@s": true}
	got, _ = s.ReceiptCounts(g, []string{"a"}, among)
	if got["a"] != (ReceiptCount{Delivered: 3, Read: 2, Played: 1}) {
		t.Fatalf("among counts = %+v", got)
	}
	// Empty member set: nothing counts; empty ID list: empty map.
	if got, _ := s.ReceiptCounts(g, []string{"a"}, map[string]bool{}); len(got) != 0 {
		t.Fatalf("empty among = %+v", got)
	}
	if got, err := s.ReceiptCounts(g, nil, nil); err != nil || len(got) != 0 {
		t.Fatalf("no ids = %+v %v", got, err)
	}
	// A row with no time at all (legacy migration) counts nowhere.
	mustExec(t, s, `INSERT INTO message_receipts (chat_jid, message_id, recipient_jid) VALUES (?, 'c', 'x@s')`, g)
	if got, _ := s.ReceiptCounts(g, []string{"c"}, nil); len(got) != 0 {
		t.Fatalf("timeless row counted: %+v", got)
	}
	// 10 000 IDs span several chunks.
	ids := make([]string, 10000)
	for i := range ids {
		ids[i] = "missing"
	}
	ids[9999] = "b"
	if got, err := s.ReceiptCounts(g, ids, nil); err != nil || got["b"].Delivered != 1 {
		t.Fatalf("chunked = %+v %v", got, err)
	}
	// Corrupt time → scan error; closed DB → error.
	mustExec(t, s, `UPDATE message_receipts SET read_at = 'bad' WHERE recipient_jid = 'x@s'`)
	if _, err := s.ReceiptCounts(g, []string{"c"}, nil); err == nil {
		t.Fatal("corrupt row accepted")
	}
	_ = s.Close()
	if _, err := s.ReceiptCounts(g, []string{"a"}, nil); err == nil {
		t.Fatal("closed DB")
	}
}

func TestOwnMessagesBelow(t *testing.T) {
	s := newTestStore(t)
	const g = "g@g.us"
	own := func(id string, ts int64, st model.MessageStatus) {
		m := msg(g, id, ts, id)
		m.FromMe, m.Status = true, st
		mustSave(t, s, m)
	}
	own("pending", 1, model.StatusPending)
	own("sent", 2, model.StatusSent)
	own("deliv", 3, model.StatusDelivered)
	own("read", 4, model.StatusRead)
	own("failed", 5, model.StatusFailed)
	own("sent2", 6, model.StatusSent)
	mustSave(t, s, msg(g, "theirs", 7, "x"))
	own("gone", 8, model.StatusSent)
	mustExec(t, s, `UPDATE messages SET deleted = 1 WHERE id = 'gone'`)

	got, err := s.OwnMessagesBelow(g, model.StatusRead, 200)
	if err != nil || !reflect.DeepEqual(got, []string{"sent2", "deliv", "sent"}) {
		t.Fatalf("below read = %v %v", got, err)
	}
	if got, _ := s.OwnMessagesBelow(g, model.StatusPlayed, 2); !reflect.DeepEqual(got, []string{"sent2", "read"}) {
		t.Fatalf("limit = %v", got)
	}
	if got, _ := s.OwnMessagesBelow(g, model.StatusRead, 0); got != nil {
		t.Fatalf("limit 0 = %v", got)
	}
	if got, _ := s.OwnMessagesBelow("other@g.us", model.StatusRead, 10); got != nil {
		t.Fatalf("other chat = %v", got)
	}
	_ = s.Close()
	if _, err := s.OwnMessagesBelow(g, model.StatusRead, 10); err == nil {
		t.Fatal("closed DB")
	}
}

func TestImportReceipts(t *testing.T) {
	s := newTestStore(t)
	const g = "g@g.us"
	mustSave(t, s, msg(g, "a", 1, "a"))
	mustSave(t, s, msg(g, "b", 1, "b"))
	t10, t20, t30 := time.Unix(10, 0), time.Unix(20, 0), time.Unix(30, 0)
	if _, err := s.UpsertReceipts(g, []string{"a"}, "r@s", model.StatusDelivered, t10); err != nil {
		t.Fatal(err)
	}
	rs := []MessageReceipt{
		{"a", Receipt{RecipientJID: "r@s", DeliveredAt: t30, ReadAt: t20}}, // delivered kept, read filled
		{"a", Receipt{RecipientJID: "q@s", PlayedAt: t30}},
		{"b", Receipt{RecipientJID: "q@s", DeliveredAt: t10, ReadAt: t20, PlayedAt: t30}},
		{"zz", Receipt{RecipientJID: "q@s", ReadAt: t20}},                  // not stored
		{"zz", Receipt{RecipientJID: "p@s", ReadAt: t20}},                  // not stored (cached lookup)
		{"", Receipt{RecipientJID: "q@s", ReadAt: t20}},                    // no ID
		{"a", Receipt{ReadAt: t20}},                                        // no recipient
		{"a", Receipt{RecipientJID: "n@s"}},                                // no time
		{"a", Receipt{RecipientJID: "n@s", ReadAt: time.Unix(0, 0)}},       // epoch is no time
		{"a", Receipt{RecipientJID: "r@s", DeliveredAt: t20, ReadAt: t30}}, // nothing new
	}
	n, err := s.ImportReceipts(g, rs)
	if err != nil || n != 3 {
		t.Fatalf("import = %d %v", n, err)
	}
	got, _ := s.Receipts(g, "a")
	want := []Receipt{{RecipientJID: "q@s", PlayedAt: t30}, {RecipientJID: "r@s", DeliveredAt: t10, ReadAt: t20}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("a receipts = %+v", got)
	}
	if n, err := s.ImportReceipts(g, rs); err != nil || n != 0 {
		t.Fatalf("re-import = %d %v", n, err)
	}
	if n, err := s.ImportReceipts(g, nil); err != nil || n != 0 {
		t.Fatalf("empty = %d %v", n, err)
	}
	if _, err := s.ImportReceipts("", rs); err == nil {
		t.Fatal("empty chat accepted")
	}
	// Huge recipient JIDs and invalid UTF-8 are stored verbatim (no panic).
	big := strings.Repeat("9", 4096) + "@s\xff"
	if n, err := s.ImportReceipts(g, []MessageReceipt{{"b", Receipt{RecipientJID: big, ReadAt: t10}}}); err != nil || n != 1 {
		t.Fatalf("big = %d %v", n, err)
	}
	_ = s.Close()
	if _, err := s.ImportReceipts(g, rs); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed = %v", err)
	}
}

// A failing statement inside ImportReceipts rolls back and reports the error.
func TestImportReceiptsExecError(t *testing.T) {
	s := newTestStore(t)
	const g = "g@g.us"
	mustSave(t, s, msg(g, "a", 1, "a"))
	mustExec(t, s, `CREATE TRIGGER no_receipts BEFORE INSERT ON message_receipts BEGIN SELECT RAISE(ABORT, 'nope'); END`)
	if _, err := s.ImportReceipts(g, []MessageReceipt{{"a", Receipt{RecipientJID: "r@s", ReadAt: time.Unix(10, 0)}}}); err == nil {
		t.Fatal("trigger error swallowed")
	}
	mustExec(t, s, `DROP TRIGGER no_receipts`)
	mustExec(t, s, `ALTER TABLE messages RENAME TO messages_x`)
	if _, err := s.ImportReceipts(g, []MessageReceipt{{"a", Receipt{RecipientJID: "r@s", ReadAt: time.Unix(10, 0)}}}); err == nil {
		t.Fatal("missing messages table accepted")
	}
}

func TestSnapshotRecipients(t *testing.T) {
	s := newTestStore(t)
	const g = "g@g.us"
	mustSave(t, s, msg(g, "a", 1, "a"))
	t10 := time.Unix(10, 0)
	// A receipt that arrived first keeps its time.
	if _, err := s.UpsertReceipts(g, []string{"a"}, "1@s", model.StatusRead, t10); err != nil {
		t.Fatal(err)
	}
	ok, err := s.SnapshotRecipients(g, "a", []string{"1@s", "2@s", "", "2@s", "me@s"})
	if err != nil || !ok {
		t.Fatalf("snapshot = %v %v", ok, err)
	}
	rs, _ := s.Receipts(g, "a")
	if len(rs) != 3 || rs[0].RecipientJID != "1@s" || !rs[0].ReadAt.Equal(t10) || !rs[1].Latest().IsZero() {
		t.Fatalf("rows = %+v", rs)
	}
	// Snapshot rows count nowhere; a later receipt fills them.
	if c, _ := s.ReceiptCounts(g, []string{"a"}, nil); c["a"] != (ReceiptCount{Delivered: 1, Read: 1}) {
		t.Fatalf("counts = %+v", c)
	}
	if got, _ := s.UpsertReceipts(g, []string{"a"}, "2@s", model.StatusDelivered, t10); len(got) != 1 {
		t.Fatalf("receipt on a snapshot row changed %v", got)
	}
	// Again: nothing changes; unknown message: false, nothing written.
	if ok, err := s.SnapshotRecipients(g, "a", []string{"1@s"}); err != nil || !ok {
		t.Fatalf("repeat = %v %v", ok, err)
	}
	if ok, err := s.SnapshotRecipients(g, "zz", []string{"1@s"}); err != nil || ok {
		t.Fatalf("unstored = %v %v", ok, err)
	}
	if n := count(t, s, `SELECT COUNT(*) FROM message_receipts WHERE message_id = 'zz'`); n != 0 {
		t.Fatalf("unstored rows %d", n)
	}
	if _, err := s.SnapshotRecipients("", "a", nil); err == nil {
		t.Fatal("empty chat accepted")
	}
	if _, err := s.SnapshotRecipients(g, "", nil); err == nil {
		t.Fatal("empty id accepted")
	}
	mustExec(t, s, `CREATE TRIGGER no_receipts BEFORE INSERT ON message_receipts BEGIN SELECT RAISE(ABORT, 'nope'); END`)
	if _, err := s.SnapshotRecipients(g, "a", []string{"9@s"}); err == nil {
		t.Fatal("insert error swallowed")
	}
	_ = s.Close()
	if _, err := s.SnapshotRecipients(g, "a", []string{"9@s"}); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed = %v", err)
	}
}

// RewriteSender (a LID learns its phone number) carries snapshot rows, the
// marker included, and merges a LID receipt into a PN snapshot row.
func TestSnapshotRewriteSender(t *testing.T) {
	s := newTestStore(t)
	const g = "g@g.us"
	mustSave(t, s, msg(g, "a", 1, "a"))
	if _, err := s.SnapshotRecipients(g, "a", []string{"5@lid", "6@s.whatsapp.net", "7@lid"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertReceipts(g, []string{"a"}, "8@lid", model.StatusRead, time.Unix(10, 0)); err != nil {
		t.Fatal(err)
	}
	if err := s.RewriteSender("7@lid", "77@s.whatsapp.net"); err != nil { // marker under our LID
		t.Fatal(err)
	}
	if err := s.RewriteSender("8@lid", "6@s.whatsapp.net"); err != nil { // receipt into a snapshot row
		t.Fatal(err)
	}
	got, err := s.ReceiptsOf(g, []string{"a", "zz"})
	if err != nil || len(got) != 1 {
		t.Fatalf("ReceiptsOf = %v %v", got, err)
	}
	var jids []string
	for _, r := range got["a"] {
		jids = append(jids, r.RecipientJID)
	}
	if strings.Join(jids, ",") != "5@lid,6@s.whatsapp.net,77@s.whatsapp.net" || !got["a"][1].ReadAt.Equal(time.Unix(10, 0)) {
		t.Fatalf("rows after rewrite = %+v", got["a"])
	}
}

func TestReceiptsOfAndCount(t *testing.T) {
	s := newTestStore(t)
	const g = "g@g.us"
	mustSave(t, s, msg(g, "a", 1, "a"))
	mustSave(t, s, msg(g, "b", 1, "b"))
	at := time.Unix(10, 0)
	_, _ = s.UpsertReceipts(g, []string{"a", "b"}, "2@s", model.StatusPlayed, at)
	_, _ = s.UpsertReceipts(g, []string{"a"}, "1@s", model.StatusDelivered, at)
	ids := make([]string, 1200)
	for i := range ids {
		ids[i] = "missing"
	}
	ids[0], ids[1199] = "a", "b"
	got, err := s.ReceiptsOf(g, ids)
	if err != nil || len(got["a"]) != 2 || got["a"][0].RecipientJID != "1@s" || len(got["b"]) != 1 {
		t.Fatalf("ReceiptsOf = %+v %v", got, err)
	}
	if c := CountReceipts(got["a"], nil); c != (ReceiptCount{Delivered: 2, Read: 1, Played: 1}) {
		t.Fatalf("count all = %+v", c)
	}
	if c := CountReceipts(got["a"], map[string]bool{"1@s": true}); c != (ReceiptCount{Delivered: 1}) {
		t.Fatalf("count among = %+v", c)
	}
	if c := CountReceipts(nil, nil); c != (ReceiptCount{}) {
		t.Fatal("empty")
	}
	if got, err := s.ReceiptsOf(g, nil); err != nil || len(got) != 0 {
		t.Fatalf("no ids = %v %v", got, err)
	}
	mustExec(t, s, `UPDATE message_receipts SET read_at = 'bad' WHERE recipient_jid = '1@s'`)
	if _, err := s.ReceiptsOf(g, []string{"a"}); err == nil {
		t.Fatal("corrupt row accepted")
	}
	_ = s.Close()
	if _, err := s.ReceiptsOf(g, []string{"a"}); err == nil {
		t.Fatal("closed DB")
	}
}
