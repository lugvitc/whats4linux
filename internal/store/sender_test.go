package store

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestRewriteSender(t *testing.T) {
	s := newTestStore(t)
	const (
		g1    = "g1@g.us"
		g2    = "g2@g.us"
		other = "other@lid"
	)
	at := time.UnixMilli(1000)
	save := func(chat, id, sender, replySender string) {
		t.Helper()
		m := msg(chat, id, 1, "x")
		m.SenderID, m.ReplyToSender = sender, replySender
		if replySender != "" {
			m.ReplyToID = "q"
		}
		mustSave(t, s, m)
	}
	save(g1, "1", lid, "")
	save(g1, "2", pn, lid)
	save(g2, "3", lid, other)
	save(g2, "4", other, "")

	react := func(chat, id, sender, emoji string) {
		t.Helper()
		if err := s.AddReaction(chat, id, sender, emoji); err != nil {
			t.Fatal(err)
		}
	}
	react(g1, "1", lid, "👍") // only the LID reacted: rewritten
	react(g1, "2", lid, "😂") // both reacted: PN row kept, LID row dropped
	react(g1, "2", pn, "❤️")
	react(g2, "3", other, "🔥") // untouched

	vote := func(chat, id, sender, opt string) {
		t.Helper()
		if err := s.UpsertPollVote(chat, id, sender, []string{opt}, at); err != nil {
			t.Fatal(err)
		}
	}
	vote(g1, "1", lid, "lid-only")
	vote(g1, "2", lid, "lid-dup")
	vote(g1, "2", pn, "pn-dup")
	vote(g2, "3", other, "other")

	if err := s.ApplyMessagePin(g1, "1", lid, true, at, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.ApplyMessagePin(g2, "4", other, true, at, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.CallStarted("call1", lid, lid, "incoming", "ringing", at, false); err != nil {
		t.Fatal(err)
	}
	if err := s.CallStarted("call2", other, g2, "incoming", "ringing", at, false); err != nil {
		t.Fatal(err)
	}

	if err := s.RewriteSender(lid, pn); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct{ chat, id, sender, reply string }{
		{g1, "1", pn, ""}, {g1, "2", pn, pn}, {g2, "3", pn, other}, {g2, "4", other, ""},
	} {
		m, err := s.Message(tc.chat, tc.id)
		if err != nil || m.SenderID != tc.sender || m.ReplyToSender != tc.reply {
			t.Fatalf("message %s/%s = sender %q reply %q (%v); want %q %q", tc.chat, tc.id, m.SenderID, m.ReplyToSender, err, tc.sender, tc.reply)
		}
	}
	if r, _ := s.Reactions(g1, "1"); !reflect.DeepEqual(r, []Reaction{{MessageID: "1", SenderJID: pn, Emoji: "👍"}}) {
		t.Fatalf("reactions g1/1 = %+v", r)
	}
	if r, _ := s.Reactions(g1, "2"); !reflect.DeepEqual(r, []Reaction{{MessageID: "2", SenderJID: pn, Emoji: "❤️"}}) {
		t.Fatalf("reactions g1/2 = %+v", r)
	}
	if r, _ := s.Reactions(g2, "3"); len(r) != 1 || r[0].SenderJID != other {
		t.Fatalf("reactions g2/3 = %+v", r)
	}
	if v, _ := s.PollVotes(g1, "1"); len(v) != 1 || v[0].SenderJID != pn || v[0].Options[0] != "lid-only" {
		t.Fatalf("votes g1/1 = %+v", v)
	}
	if v, _ := s.PollVotes(g1, "2"); len(v) != 1 || v[0].SenderJID != pn || v[0].Options[0] != "pn-dup" {
		t.Fatalf("votes g1/2 (conflict keeps PN) = %+v", v)
	}
	if v, _ := s.PollVotes(g2, "3"); len(v) != 1 || v[0].SenderJID != other {
		t.Fatalf("votes g2/3 = %+v", v)
	}
	if p, _ := s.PinnedMessages(g1); len(p) != 1 || p[0].SenderJID != pn {
		t.Fatalf("pins g1 = %+v", p)
	}
	if p, _ := s.PinnedMessages(g2); len(p) != 1 || p[0].SenderJID != other {
		t.Fatalf("pins g2 = %+v", p)
	}
	calls, _ := s.Calls("", 10)
	for _, c := range calls {
		switch c.ID {
		case "call1":
			if c.PeerJID != pn || c.ChatJID != pn {
				t.Fatalf("call1 = %+v", c)
			}
		case "call2":
			if c.PeerJID != other || c.ChatJID != g2 {
				t.Fatalf("call2 = %+v", c)
			}
		}
	}
	if n := count(t, s, `SELECT COUNT(*) FROM pragma_foreign_key_check`); n != 0 {
		t.Fatalf("foreign key violations: %d", n)
	}
	// Idempotent; same JID is a no-op.
	if err := s.RewriteSender(lid, pn); err != nil {
		t.Fatal(err)
	}
	if err := s.RewriteSender(pn, pn); err != nil {
		t.Fatal(err)
	}
}

func TestRewriteSenderValidationAndAtomicity(t *testing.T) {
	s := newTestStore(t)
	if err := s.RewriteSender("", pn); err == nil {
		t.Fatal("empty lid must fail")
	}
	if err := s.RewriteSender(lid, ""); err == nil {
		t.Fatal("empty pn must fail")
	}
	m := msg("g@g.us", "1", 1, "x")
	m.SenderID = lid
	mustSave(t, s, m)
	// A late statement fails: the earlier messages rewrite must roll back.
	mustExec(t, s, `DROP TABLE call_history`)
	if err := s.RewriteSender(lid, pn); err == nil {
		t.Fatal("must fail")
	}
	if got, _ := s.Message("g@g.us", "1"); got.SenderID != lid {
		t.Fatalf("not rolled back: sender = %s", got.SenderID)
	}
}

// RewriteSender and LIDParticipants filter messages by sender_jid; the
// messages_sender index keeps that from scanning the whole table.
func TestSenderIndexUsed(t *testing.T) {
	s := newTestStore(t)
	plan := func(q string) string {
		t.Helper()
		rows, err := s.db.Query(`EXPLAIN QUERY PLAN `+q, lid, pn)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out string
		for rows.Next() {
			var id, parent, unused int
			var detail string
			if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
				t.Fatal(err)
			}
			out += detail + "\n"
		}
		return out
	}
	for _, q := range []string{
		`UPDATE messages SET sender_jid = ?2 WHERE sender_jid = ?1`,
		`SELECT chat_jid, id FROM messages WHERE sender_jid = ?1 AND ?2 != ''`,
	} {
		if p := plan(q); !strings.Contains(p, "USING INDEX messages_sender") && !strings.Contains(p, "USING COVERING INDEX messages_sender") {
			t.Errorf("%s\nplan:\n%s", q, p)
		}
	}
	if n := count(t, s, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = 'messages_sender'`); n != 1 {
		t.Fatalf("messages_sender index missing (%d)", n)
	}
}

// receipt inserts a receipt row with time ts in the column of status
// (2 delivered, 3 read, 4 played).
func receipt(t *testing.T, s *Store, chat, id, recipient string, status, ts int) {
	t.Helper()
	col := map[int]string{2: "delivered_at", 3: "read_at", 4: "played_at"}[status]
	mustExec(t, s, `INSERT INTO message_receipts (chat_jid, message_id, recipient_jid, `+col+`) VALUES (?, ?, ?, ?)`,
		chat, id, recipient, ts)
}

func receiptRows(t *testing.T, s *Store, chat, id string) []string {
	t.Helper()
	rows, err := s.db.Query(`SELECT recipient_jid, COALESCE(delivered_at, 0), COALESCE(read_at, 0),
		COALESCE(played_at, 0) FROM message_receipts
		WHERE chat_jid = ? AND message_id = ? ORDER BY recipient_jid`, chat, id)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var r string
		var d, rd, p int
		if err := rows.Scan(&r, &d, &rd, &p); err != nil {
			t.Fatal(err)
		}
		out = append(out, fmt.Sprintf("%s/%d/%d/%d", r, d, rd, p))
	}
	return out
}

// I2: receipts follow the LID->PN rewrite; on a PK conflict the PN row wins
// and takes the times it lacks from the LID row. Rows are recipient/
// delivered/read/played.
func TestRewriteSenderReceipts(t *testing.T) {
	s := newTestStore(t)
	const g = "g@g.us"
	const other = "other@lid"
	mustSave(t, s, msg(g, "1", 1, "a"))
	mustSave(t, s, msg(g, "2", 2, "b"))
	receipt(t, s, g, "1", lid, 3, 10)   // only LID: rewritten
	receipt(t, s, g, "2", lid, 4, 20)   // both: PN kept (gains played), LID dropped
	receipt(t, s, g, "2", pn, 2, 15)    //
	receipt(t, s, g, "2", other, 3, 30) // untouched

	parts, err := s.LIDParticipants()
	if err != nil || !reflect.DeepEqual(parts, []string{lid, other}) {
		t.Fatalf("LIDParticipants = %v %v", parts, err)
	}
	if err := s.RewriteSender(lid, pn); err != nil {
		t.Fatal(err)
	}
	if got := receiptRows(t, s, g, "1"); !reflect.DeepEqual(got, []string{pn + "/0/10/0"}) {
		t.Fatalf("receipts 1 = %v", got)
	}
	if got := receiptRows(t, s, g, "2"); !reflect.DeepEqual(got, []string{pn + "/15/0/20", other + "/0/30/0"}) {
		t.Fatalf("receipts 2 = %v", got)
	}
	if parts, _ := s.LIDParticipants(); !reflect.DeepEqual(parts, []string{other}) {
		t.Fatalf("LIDParticipants after = %v", parts)
	}
}
