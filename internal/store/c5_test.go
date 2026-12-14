package store

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestUpsertReceipts(t *testing.T) {
	s := newTestStore(t)
	const g = "g@g.us"
	mustSave(t, s, msg(g, "a", 1, "a"))
	mustSave(t, s, msg(g, "b", 2, "b"))
	t10, t20, t5 := time.Unix(10, 0), time.Unix(20, 0), time.Unix(5, 0)

	// Unstored, empty and duplicate IDs are skipped; changed IDs come back in order.
	got, err := s.UpsertReceipts(g, []string{"b", "nope", "", "a", "b"}, "r@s", model.StatusDelivered, t10)
	if err != nil || !reflect.DeepEqual(got, []string{"b", "a"}) {
		t.Fatalf("delivered = %v %v", got, err)
	}
	// Same status again (earlier or later time): nothing changes, first time kept.
	for _, at := range []time.Time{t5, t20} {
		if got, err := s.UpsertReceipts(g, []string{"a"}, "r@s", model.StatusDelivered, at); err != nil || got != nil {
			t.Fatalf("duplicate delivered = %v %v", got, err)
		}
	}
	// Read sets only read_at; played sets only played_at.
	if got, err := s.UpsertReceipts(g, []string{"a"}, "r@s", model.StatusRead, t20); err != nil || !reflect.DeepEqual(got, []string{"a"}) {
		t.Fatalf("read = %v %v", got, err)
	}
	if got, err := s.UpsertReceipts(g, []string{"a"}, "r@s", model.StatusPlayed, t20.Add(time.Second)); err != nil || len(got) != 1 {
		t.Fatalf("played = %v %v", got, err)
	}
	// A read receipt first does not invent a delivery time.
	if _, err := s.UpsertReceipts(g, []string{"a"}, "q@s", model.StatusRead, t5); err != nil {
		t.Fatal(err)
	}
	rs, err := s.Receipts(g, "a")
	if err != nil {
		t.Fatal(err)
	}
	want := []Receipt{
		{RecipientJID: "r@s", DeliveredAt: t10, ReadAt: t20, PlayedAt: time.Unix(21, 0)},
		{RecipientJID: "q@s", ReadAt: t5},
	}
	if !reflect.DeepEqual(rs, want) {
		t.Fatalf("receipts = %+v, want %+v", rs, want)
	}
	if !rs[0].Latest().Equal(time.Unix(21, 0)) || !rs[1].Latest().Equal(t5) || !(Receipt{}).Latest().IsZero() {
		t.Fatal("Latest")
	}
	if !(Receipt{DeliveredAt: t20, ReadAt: t10}).Latest().Equal(t20) {
		t.Fatal("Latest keeps the newest")
	}
	// Ties on time sort by recipient.
	if _, err := s.UpsertReceipts(g, []string{"b"}, "a@s", model.StatusDelivered, t10); err != nil {
		t.Fatal(err)
	}
	rs, _ = s.Receipts(g, "b")
	if len(rs) != 2 || rs[0].RecipientJID != "a@s" || rs[1].RecipientJID != "r@s" {
		t.Fatalf("tie order = %+v", rs)
	}
	if rs, err := s.Receipts(g, "nope"); err != nil || rs != nil {
		t.Fatalf("unknown message receipts = %v %v", rs, err)
	}
	// Empty ID list is a no-op.
	if got, err := s.UpsertReceipts(g, nil, "r@s", model.StatusRead, t10); err != nil || got != nil {
		t.Fatalf("empty = %v %v", got, err)
	}
	// Receipts cascade with their message.
	mustExec(t, s, `DELETE FROM messages WHERE chat_jid = ? AND id = 'a'`, g)
	if rs, _ := s.Receipts(g, "a"); len(rs) != 0 {
		t.Fatalf("receipts after delete = %+v", rs)
	}
}

func TestUpsertReceiptsValidation(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, msg("g@g.us", "a", 1, "a"))
	at := time.Unix(10, 0)
	for _, st := range []model.MessageStatus{model.StatusPending, model.StatusSent, model.StatusFailed, 99, -1} {
		if _, err := s.UpsertReceipts("g@g.us", []string{"a"}, "r@s", st, at); !errors.Is(err, ErrInvalidReceipt) {
			t.Errorf("status %d: %v", st, err)
		}
	}
	if _, err := s.UpsertReceipts("g@g.us", []string{"a"}, "", model.StatusRead, at); !errors.Is(err, ErrInvalidReceipt) {
		t.Errorf("empty recipient: %v", err)
	}
	for _, bad := range []time.Time{{}, time.Unix(0, 0), time.Unix(-5, 0)} {
		if _, err := s.UpsertReceipts("g@g.us", []string{"a"}, "r@s", model.StatusRead, bad); !errors.Is(err, ErrInvalidReceipt) {
			t.Errorf("time %v: %v", bad, err)
		}
	}
	if _, err := s.UpsertReceipts("", []string{"a"}, "r@s", model.StatusRead, at); err == nil {
		t.Error("empty chat accepted")
	}
	if n := count(t, s, `SELECT COUNT(*) FROM message_receipts`); n != 0 {
		t.Fatalf("invalid receipts stored: %d", n)
	}
	// A huge batch in one transaction.
	ids := make([]string, 5000)
	for i := range ids {
		ids[i] = "missing"
	}
	ids[4999] = "a"
	if got, err := s.UpsertReceipts("g@g.us", ids, "r@s", model.StatusRead, at); err != nil || !reflect.DeepEqual(got, []string{"a"}) {
		t.Fatalf("batch = %v %v", got, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertReceipts("g@g.us", []string{"a"}, "r@s", model.StatusPlayed, at); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed: %v", err)
	}
	if _, err := s.Receipts("g@g.us", "a"); err == nil {
		t.Fatal("Receipts on a closed DB")
	}
}

// Receipt rows with corrupt columns surface the scan error.
func TestReceiptsScanError(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, msg("g@g.us", "a", 1, "a"))
	mustExec(t, s, `INSERT INTO message_receipts (chat_jid, message_id, recipient_jid, read_at) VALUES ('g@g.us', 'a', 'r@s', 'not a number')`)
	if _, err := s.Receipts("g@g.us", "a"); err == nil {
		t.Fatal("corrupt time accepted")
	}
}

// On a PK conflict in RewriteSender the PN row's own times win; only the
// times it lacks come from the LID row.
func TestRewriteSenderReceiptTimesPNWins(t *testing.T) {
	s := newTestStore(t)
	const g = "g@g.us"
	mustSave(t, s, msg(g, "1", 1, "a"))
	receipt(t, s, g, "1", lid, 2, 5)
	mustExec(t, s, `UPDATE message_receipts SET read_at = 7 WHERE recipient_jid = ?`, lid)
	receipt(t, s, g, "1", pn, 2, 15)
	if err := s.RewriteSender(lid, pn); err != nil {
		t.Fatal(err)
	}
	if got := receiptRows(t, s, g, "1"); !reflect.DeepEqual(got, []string{pn + "/15/7/0"}) {
		t.Fatalf("receipts = %v", got)
	}
}

func TestMediaMetadataColumns(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, msg("c@s", "v", 1, ""))
	in := Media{Type: 3, Mimetype: "audio/ogg", FileLength: 1 << 40, Seconds: 37, PTT: true}
	if err := s.SaveMedia("c@s", "v", in); err != nil {
		t.Fatal(err)
	}
	got, err := s.Media("c@s", "v")
	if err != nil || got.FileLength != 1<<40 || got.Seconds != 37 || !got.PTT || got.Mimetype != "audio/ogg" {
		t.Fatalf("media = %+v %v", got, err)
	}
	// Unknown (0 or negative) is stored as NULL and read back as 0; a
	// re-save replaces the metadata.
	if err := s.SaveMedia("c@s", "v", Media{Type: 3, FileLength: -1, Seconds: -2}); err != nil {
		t.Fatal(err)
	}
	if n := count(t, s, `SELECT COUNT(*) FROM message_media WHERE file_length IS NULL AND seconds IS NULL AND ptt = 0`); n != 1 {
		t.Fatalf("unknown metadata not NULL: %d", n)
	}
	got, _ = s.Media("c@s", "v")
	if got.FileLength != 0 || got.Seconds != 0 || got.PTT {
		t.Fatalf("re-saved media = %+v", got)
	}
}

func TestMarkedUnread(t *testing.T) {
	s := newTestStore(t)
	if err := s.SetMarkedUnread("a@s.whatsapp.net", true); err != nil {
		t.Fatal(err)
	}
	c, err := s.Chat("a@s.whatsapp.net")
	if err != nil || !c.MarkedUnread || c.Unread != 0 {
		t.Fatalf("marked chat = %+v %v", c, err)
	}
	// Other patches leave the mark; the unread count is independent.
	if err := s.UpsertChat(ChatPatch{JID: "a@s.whatsapp.net", Name: ptr("A")}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetUnread("a@s.whatsapp.net", 3); err != nil {
		t.Fatal(err)
	}
	if c, _ := s.Chat("a@s.whatsapp.net"); !c.MarkedUnread || c.Unread != 3 || c.Name != "A" {
		t.Fatalf("after patches = %+v", c)
	}
	if err := s.UpsertChat(ChatPatch{JID: "a@s.whatsapp.net", MarkedUnread: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	if cs, _ := s.Chats(); len(cs) != 1 || cs[0].MarkedUnread {
		t.Fatalf("cleared = %+v", cs)
	}
	if err := s.SetMarkedUnread("", true); err == nil {
		t.Fatal("empty JID accepted")
	}
}

func TestMergeChatMarkedUnread(t *testing.T) {
	for _, c := range []struct{ from, to, want bool }{
		{false, false, false}, {true, false, true}, {false, true, true}, {true, true, true},
	} {
		s := newTestStore(t)
		if err := s.SetMarkedUnread(lid, c.from); err != nil {
			t.Fatal(err)
		}
		if err := s.SetMarkedUnread(pn, c.to); err != nil {
			t.Fatal(err)
		}
		if err := s.MergeChat(lid, pn); err != nil {
			t.Fatal(err)
		}
		if got, err := s.Chat(pn); err != nil || got.MarkedUnread != c.want {
			t.Errorf("from %v to %v: %+v %v", c.from, c.to, got, err)
		}
	}
	// Without a PN row the LID row (and its mark) is renamed.
	s := newTestStore(t)
	if err := s.SetMarkedUnread(lid, true); err != nil {
		t.Fatal(err)
	}
	if err := s.MergeChat(lid, pn); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Chat(pn); !got.MarkedUnread {
		t.Fatalf("renamed chat lost the mark: %+v", got)
	}
}

func TestReplySnippet(t *testing.T) {
	s := newTestStore(t)
	const c = "c@s"
	reply := msg(c, "r", 1, "answer")
	reply.ReplyToID, reply.ReplyToSender = "gone", "x@s"
	reply.ReplyToKind, reply.ReplyToText = model.KindImage, "a caption"
	mustSave(t, s, reply)
	got, err := s.Message(c, "r")
	if err != nil || got.ReplyToKind != model.KindImage || got.ReplyToText != "a caption" {
		t.Fatalf("round trip = %+v %v", got, err)
	}
	// Paging carries it too.
	page, err := s.Messages(c, 10, nil)
	if err != nil || len(page) != 1 || page[0].ReplyToText != "a caption" {
		t.Fatalf("page = %+v %v", page, err)
	}
	// A re-save without a snippet keeps the stored one.
	plain := reply
	plain.ReplyToKind, plain.ReplyToText = model.KindText, ""
	mustSave(t, s, plain)
	if got, _ := s.Message(c, "r"); got.ReplyToKind != model.KindImage || got.ReplyToText != "a caption" {
		t.Fatalf("snippet lost on re-save: %+v", got)
	}
	// A re-save with a new snippet replaces it (an image without caption: "" text).
	noCap := reply
	noCap.ReplyToKind, noCap.ReplyToText = model.KindSticker, ""
	mustSave(t, s, noCap)
	if got, _ := s.Message(c, "r"); got.ReplyToKind != model.KindSticker || got.ReplyToText != "" {
		t.Fatalf("snippet not replaced: %+v", got)
	}
	// No longer a reply: the snippet goes.
	mustSave(t, s, msg(c, "r", 1, "answer"))
	if n := count(t, s, `SELECT COUNT(*) FROM messages WHERE id = 'r' AND reply_to_kind IS NULL AND reply_to_text IS NULL`); n != 1 {
		t.Fatal("snippet kept on a non-reply")
	}
	// A snippet on a non-reply is never stored or returned.
	stray := msg(c, "s", 2, "x")
	stray.ReplyToKind, stray.ReplyToText = model.KindVideo, "stray"
	mustSave(t, s, stray)
	if got, _ := s.Message(c, "s"); got.ReplyToKind != model.KindText || got.ReplyToText != "" {
		t.Fatalf("stray snippet = %+v", got)
	}
	mustExec(t, s, `UPDATE messages SET reply_to_kind = 2, reply_to_text = 'orphan' WHERE id = 's'`)
	if got, _ := s.Message(c, "s"); got.ReplyToText != "" {
		t.Fatalf("snippet read for a non-reply: %+v", got)
	}
}

func TestReplySnippetCut(t *testing.T) {
	s := newTestStore(t)
	long := msg("c@s", "r", 1, "x")
	long.ReplyToID = "q"
	// 1023 ASCII bytes then a 4-byte rune: the cut drops the whole rune.
	long.ReplyToText = strings.Repeat("a", model.MaxReplyText-1) + "😀" + strings.Repeat("b", 4096)
	mustSave(t, s, long)
	got, _ := s.Message("c@s", "r")
	if got.ReplyToText != strings.Repeat("a", model.MaxReplyText-1) {
		t.Fatalf("cut len %d", len(got.ReplyToText))
	}
	exact := strings.Repeat("é", model.MaxReplyText/2) // exactly the limit
	long.ReplyToText = exact
	mustSave(t, s, long)
	if got, _ := s.Message("c@s", "r"); got.ReplyToText != exact {
		t.Fatalf("exact limit cut to %d", len(got.ReplyToText))
	}
}

func TestCutUTF8(t *testing.T) {
	cases := []struct {
		in   string
		n    int
		want string
	}{
		{"", 3, ""},
		{"abc", 3, "abc"},
		{"abcd", 3, "abc"},
		{"aé", 2, "a"},
		{"aé", 3, "aé"},
		{"😀", 3, ""},
		{"\x80\x80\x80\x80", 2, "\x80\x80"}, // stray continuation bytes: one rune each
		{"a\x80é", 3, "a\x80"},
		{"a\x80é", 4, "a\x80é"},
		{"\xe2\x82", 1, "\xe2"}, // truncated sequence: invalid bytes, one each
		{"é\x80\x80", 3, "é\x80"},
		{"abc", 0, ""},
	}
	for _, c := range cases {
		if got := cutUTF8(c.in, c.n); got != c.want {
			t.Errorf("cutUTF8(%q, %d) = %q, want %q", c.in, c.n, got, c.want)
		}
	}
}
