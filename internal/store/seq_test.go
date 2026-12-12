package store

import (
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

func ids(msgs []model.Message) []string {
	out := make([]string, len(msgs))
	for i, m := range msgs {
		out[i] = m.ID
	}
	return out
}

// Messages of one second keep their arrival order (not ID order) across
// pages, re-saves, edits and a reopen of the database.
func TestSeqArrivalOrder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	arrival := []string{"z", "b", "y", "a", "x"} // all in the same second
	for _, id := range arrival {
		mustSave(t, s, msg("c", id, 100, id))
	}
	mustSave(t, s, msg("c", "early", 99, "e"))
	all, err := s.Messages("c", 200, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := append([]string{"early"}, arrival...)
	if got := ids(all); !reflect.DeepEqual(got, want) {
		t.Fatalf("order %v, want %v", got, want)
	}
	// Re-saves and edits keep the sequence.
	seqA := all[4].Seq
	if seq, err := s.SaveMessageSeq(msg("c", "a", 100, "again")); err != nil || seq != seqA {
		t.Fatalf("re-save seq %d (want %d) %v", seq, seqA, err)
	}
	if err := s.EditMessage("c", "a", "edited", nil); err != nil {
		t.Fatal(err)
	}
	// Two-message pages with equal times.
	var paged []string
	var cur *model.Cursor
	for {
		page, err := s.Messages("c", 2, cur)
		if err != nil {
			t.Fatal(err)
		}
		if len(page) == 0 {
			break
		}
		paged = append(ids(page), paged...)
		c := model.CursorOf(page[0])
		cur = &c
	}
	if !reflect.DeepEqual(paged, want) {
		t.Fatalf("paged %v, want %v", paged, want)
	}
	// Reopen: order kept, new messages continue the sequence.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	seq, err := s.SaveMessageSeq(msg("c", "0first-by-id", 100, "late"))
	if err != nil || seq <= all[len(all)-1].Seq {
		t.Fatalf("seq after reopen %d (last %d) %v", seq, all[len(all)-1].Seq, err)
	}
	after, _ := s.Messages("c", 200, nil)
	if got := ids(after); !reflect.DeepEqual(got, append(want, "0first-by-id")) {
		t.Fatalf("after reopen %v", got)
	}
	// Sequences are global and unique.
	other, err := s.SaveMessageSeq(msg("d", "q", 1, "other chat"))
	if err != nil || other != seq+1 {
		t.Fatalf("other chat seq %d %v", other, err)
	}
}

func TestSeqCursorFallbacks(t *testing.T) {
	s := newTestStore(t)
	for _, id := range []string{"c", "a", "b"} {
		mustSave(t, s, msg("ch", id, 50, id))
	}
	// A cursor with Seq takes precedence over its ID.
	m, _ := s.Message("ch", "a")
	page, err := s.Messages("ch", 10, &model.Cursor{At: m.At, ID: "a", Seq: m.Seq})
	if err != nil || !reflect.DeepEqual(ids(page), []string{"c"}) {
		t.Fatalf("seq cursor: %v %v", ids(page), err)
	}
	// ID-only cursor: sequence looked up.
	page, _ = s.Messages("ch", 10, &model.Cursor{At: m.At, ID: "b"})
	if !reflect.DeepEqual(ids(page), []string{"c", "a"}) {
		t.Fatalf("id cursor: %v", ids(page))
	}
	// Unknown ID without Seq: compared by ID within the second.
	page, _ = s.Messages("ch", 10, &model.Cursor{At: m.At, ID: "bb"})
	if !reflect.DeepEqual(ids(page), []string{"a", "b"}) {
		t.Fatalf("unknown cursor: %v", ids(page))
	}
	// Rows without a sequence (written by hand) sort first in their second
	// and get one on their next save.
	mustExec(t, s, `INSERT INTO messages (chat_jid, id, sender_jid, ts, from_me, kind) VALUES ('ch', 'raw', 's', 50, 0, 0)`)
	all, _ := s.Messages("ch", 10, nil)
	if !reflect.DeepEqual(ids(all), []string{"raw", "c", "a", "b"}) || all[0].Seq != 0 {
		t.Fatalf("null seq order: %v", ids(all))
	}
	if seq, err := s.MessageSeq("ch", "raw"); err != nil || seq != 0 {
		t.Fatalf("null seq = %d %v", seq, err)
	}
	page, _ = s.Messages("ch", 10, &model.Cursor{At: m.At, ID: "raw"})
	if len(page) != 0 {
		t.Fatalf("before a null-seq row: %v", ids(page))
	}
	seq, err := s.SaveMessageSeq(msg("ch", "raw", 50, "now saved"))
	if err != nil || seq == 0 {
		t.Fatalf("null seq filled: %d %v", seq, err)
	}
	if _, err := s.MessageSeq("ch", "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("MessageSeq unknown: %v", err)
	}
	if _, err := s.SaveMessageSeq(model.Message{}); err == nil {
		t.Fatal("empty key accepted")
	}
	// A deleted message keeps its sequence on re-save.
	if err := s.MarkDeleted("ch", "c"); err != nil {
		t.Fatal(err)
	}
	cm, _ := s.Message("ch", "c")
	if seq, err := s.SaveMessageSeq(msg("ch", "c", 50, "back")); err != nil || seq != cm.Seq {
		t.Fatalf("deleted re-save seq %d want %d %v", seq, cm.Seq, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Messages("ch", 10, &model.Cursor{At: m.At, ID: "b"}); err == nil {
		t.Fatal("closed store paged")
	}
}

// RetimeMessage's preview fallback takes the newest by (ts, seq).
func TestRetimePreviewUsesSeq(t *testing.T) {
	s := newTestStore(t)
	for _, id := range []string{"z", "a"} {
		mustSave(t, s, msg("ch", id, 50, id))
		if err := s.TouchChat("ch", id, time.Unix(50, 0), false); err != nil {
			t.Fatal(err)
		}
	}
	mustSave(t, s, msg("ch", "own", 60, "o"))
	if err := s.TouchChat("ch", "own", time.Unix(60, 0), false); err != nil {
		t.Fatal(err)
	}
	if err := s.RetimeMessage("ch", "own", time.Unix(40, 0)); err != nil {
		t.Fatal(err)
	}
	c, _ := s.Chat("ch")
	if c.LastMessage != "a" {
		t.Fatalf("preview %q, want the later arrival", c.LastMessage)
	}
}

// The v3 migration numbers existing messages in (ts, id) order.
func TestSeqBackfill(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db")
	v2Fixture(t, path)
	raw := openRaw(t, path)
	for i, id := range []string{"m3", "m1", "m2"} {
		if _, err := raw.Exec(`INSERT INTO messages (chat_jid, id, sender_jid, ts, from_me, kind) VALUES ('g@g.us', ?, 's', ?, 0, 0)`,
			id, 5+i%2); err != nil { // m3@5, m1@6, m2@5
			t.Fatal(err)
		}
	}
	if _, err := raw.Exec(`INSERT INTO messages (chat_jid, id, sender_jid, ts, from_me, kind) VALUES ('a@s', 'x', 's', 1, 0, 0)`); err != nil {
		t.Fatal(err)
	}
	_ = raw.Close()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got := map[string]int64{}
	for _, k := range [][2]string{{"a@s", "x"}, {"g@g.us", "m2"}, {"g@g.us", "m3"}, {"g@g.us", "old"}, {"g@g.us", "m1"}} {
		seq, err := s.MessageSeq(k[0], k[1])
		if err != nil {
			t.Fatal(err)
		}
		got[k[1]] = seq
	}
	// (ts, id): x@1, m2@5, m3@5, old@5, m1@6.
	if want := map[string]int64{"x": 1, "m2": 2, "m3": 3, "old": 4, "m1": 5}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("backfill %v, want %v", got, want)
	}
	if seq, err := s.SaveMessageSeq(msg("g@g.us", "new", 1, "n")); err != nil || seq != 6 {
		t.Fatalf("next seq %d %v", seq, err)
	}
	if n := count(t, s, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = 'messages_seq'`); n != 1 {
		t.Fatal("messages_seq index missing")
	}
	var plan string
	rows, err := s.db.Query(`EXPLAIN QUERY PLAN SELECT id FROM messages WHERE chat_jid = 'g@g.us' ORDER BY ts DESC, seq DESC, id DESC LIMIT 5`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var a, b, c int
		var d string
		if err := rows.Scan(&a, &b, &c, &d); err != nil {
			t.Fatal(err)
		}
		plan += d + "\n"
	}
	if !strings.Contains(plan, "messages_seq") || strings.Contains(plan, "TEMP B-TREE") {
		t.Fatalf("paging plan does not use messages_seq:\n%s", plan)
	}
}
