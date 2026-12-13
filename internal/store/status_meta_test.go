package store

import (
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// checkV5 asserts the v5 status tables exist with their keys and indexes.
func checkV5(t *testing.T, db *sql.DB) {
	t.Helper()
	if c := columns(t, db, "status_views"); fmt.Sprint(c) != fmt.Sprint(map[string]string{"status_id": "TEXT", "viewed_at": "INTEGER"}) {
		t.Fatalf("status_views columns = %v", c)
	}
	want := map[string]string{"status_id": "TEXT", "sender_raw": "TEXT", "received_at": "INTEGER"}
	if c := columns(t, db, "status_senders"); fmt.Sprint(c) != fmt.Sprint(want) {
		t.Fatalf("status_senders columns = %v", c)
	}
	for _, idx := range []string{"status_views_at", "status_senders_at"} {
		var n int
		if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = ?`, idx).Scan(&n); err != nil || n != 1 {
			t.Fatalf("index %s: %d %v", idx, n, err)
		}
	}
}

// v4Fixture builds a version 4 database at path (v3 fixture plus step 4)
// with a timed chat.
func v4Fixture(t *testing.T, path string) {
	t.Helper()
	v3Fixture(t, path)
	raw := openRaw(t, path)
	if _, err := raw.Exec(migrations[2]); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`UPDATE chats SET ephemeral_timer = 604800, ephemeral_since = 9 WHERE jid = 'g@g.us';
INSERT INTO messages (chat_jid, id, sender_jid, ts, from_me, kind, text) VALUES ('status@broadcast', 'st1', 'p@s.whatsapp.net', 7, 0, 0, 'status');
PRAGMA user_version = 4;`); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestMigrateFromV4(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db")
	v4Fixture(t, path)
	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open v4: %v", err)
	}
	checkV3(t, s.db)
	if timer, since, err := s.ChatEphemeral("g@g.us"); err != nil || timer != 604800 || since != 9 {
		t.Fatalf("timer after upgrade %d %d %v", timer, since, err)
	}
	if m, err := s.Message("status@broadcast", "st1"); err != nil || m.Text != "status" {
		t.Fatalf("status after upgrade %+v %v", m, err)
	}
	if v, err := s.StatusViewed([]string{"st1"}); err != nil || len(v) != 0 {
		t.Fatalf("fresh status_views %v %v", v, err)
	}
	if err := s.MarkStatusViewed("st1", time.Unix(100, 0)); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	// Reopening is a no-op and keeps the rows (idempotent).
	for range 2 {
		s2, err := Open(path)
		if err != nil {
			t.Fatalf("reopen v5: %v", err)
		}
		checkV3(t, s2.db)
		if v, err := s2.StatusViewed([]string{"st1"}); err != nil || !v["st1"] {
			t.Fatalf("view lost on reopen %v %v", v, err)
		}
		if err := s2.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMigrateV5FailureRollsBack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db")
	v4Fixture(t, path)
	raw := openRaw(t, path)
	// A stray table of the name the step creates (a corrupt or foreign
	// file) makes the step fail; nothing of it may remain.
	if _, err := raw.Exec(`CREATE TABLE status_senders (x TEXT)`); err != nil {
		t.Fatal(err)
	}
	_ = raw.Close()
	if _, err := Open(path); err == nil || !strings.Contains(err.Error(), "migrate to version 5") {
		t.Fatalf("Open = %v, want a v5 migration error", err)
	}
	raw = openRaw(t, path)
	defer raw.Close()
	if v := userVersion(t, raw); v != 4 {
		t.Fatalf("user_version after failed migration = %d, want 4", v)
	}
	var n int
	if err := raw.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name IN ('status_views', 'status_views_at', 'status_senders_at')`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("partial migration left %d objects (%v)", n, err)
	}
	if c := columns(t, raw, "chats"); c["ephemeral_timer"] != "INTEGER" {
		t.Fatalf("v4 data damaged: %v", c)
	}
}

func TestMigrateRefusesNewerFromV4(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db")
	v4Fixture(t, path)
	raw := openRaw(t, path)
	if _, err := raw.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, schemaVersion+1)); err != nil {
		t.Fatal(err)
	}
	_ = raw.Close()
	if _, err := Open(path); err == nil || !strings.Contains(err.Error(), "newer") {
		t.Fatalf("Open = %v, want a newer-schema error", err)
	}
}

func TestStatusViews(t *testing.T) {
	s := newTestStore(t)
	if v, err := s.StatusViewed(nil); err != nil || v != nil {
		t.Fatalf("empty query %v %v", v, err)
	}
	if v, err := s.StatusViewed([]string{"", ""}); err != nil || v != nil {
		t.Fatalf("blank ids %v %v", v, err)
	}
	for _, id := range []string{"a", "b", "ünï🙂", "\xff\xfe"} {
		if err := s.MarkStatusViewed(id, time.Unix(50, 0)); err != nil {
			t.Fatalf("mark %q: %v", id, err)
		}
	}
	// A second view keeps the first time.
	if err := s.MarkStatusViewed("a", time.Unix(500, 0)); err != nil {
		t.Fatal(err)
	}
	if n := count(t, s, `SELECT viewed_at FROM status_views WHERE status_id = 'a'`); n != 50 {
		t.Fatalf("first view time replaced: %d", n)
	}
	v, err := s.StatusViewed([]string{"a", "zz", "ünï🙂", "\xff\xfe", "", "a"})
	if err != nil || len(v) != 3 || !v["a"] || !v["ünï🙂"] || !v["\xff\xfe"] || v["zz"] {
		t.Fatalf("viewed = %v %v", v, err)
	}
	for _, bad := range []string{"", strings.Repeat("x", maxStatusKey+1)} {
		if err := s.MarkStatusViewed(bad, time.Unix(1, 0)); !errors.Is(err, errStatusKey) {
			t.Fatalf("mark %d bytes = %v", len(bad), err)
		}
	}
	if err := s.MarkStatusViewed(strings.Repeat("x", maxStatusKey), time.Unix(1, 0)); err != nil {
		t.Fatalf("mark at the limit: %v", err)
	}
}

func TestStatusViewedManyIDs(t *testing.T) {
	s := newTestStore(t)
	ids := make([]string, 0, 3*statusViewedChunk+7)
	for i := range cap(ids) {
		ids = append(ids, fmt.Sprintf("id-%05d", i))
	}
	for i, id := range ids {
		if i%3 == 0 {
			if err := s.MarkStatusViewed(id, time.Unix(int64(i), 0)); err != nil {
				t.Fatal(err)
			}
		}
	}
	v, err := s.StatusViewed(ids)
	if err != nil {
		t.Fatal(err)
	}
	if want := (len(ids) + 2) / 3; len(v) != want {
		t.Fatalf("viewed %d of %d, want %d", len(v), len(ids), want)
	}
	if !v[ids[0]] || v[ids[1]] || !v[ids[len(ids)-1-((len(ids)-1)%3)]] {
		t.Fatal("wrong members across chunks")
	}
}

func TestStatusSenders(t *testing.T) {
	s := newTestStore(t)
	if raw, err := s.StatusSender(""); err != nil || raw != "" {
		t.Fatalf("empty id %q %v", raw, err)
	}
	if raw, err := s.StatusSender("missing"); err != nil || raw != "" {
		t.Fatalf("unknown id %q %v", raw, err)
	}
	if err := s.SetStatusSender("s1", "111@lid", time.Unix(10, 0)); err != nil {
		t.Fatal(err)
	}
	if raw, err := s.StatusSender("s1"); err != nil || raw != "111@lid" {
		t.Fatalf("sender %q %v", raw, err)
	}
	// A later record replaces it.
	if err := s.SetStatusSender("s1", "999@s.whatsapp.net", time.Unix(20, 0)); err != nil {
		t.Fatal(err)
	}
	if raw, err := s.StatusSender("s1"); err != nil || raw != "999@s.whatsapp.net" {
		t.Fatalf("replaced sender %q %v", raw, err)
	}
	if n := count(t, s, `SELECT received_at FROM status_senders WHERE status_id = 's1'`); n != 20 {
		t.Fatalf("received_at %d", n)
	}
	long := strings.Repeat("9", maxStatusKey+1)
	for _, c := range []struct{ id, raw string }{{"", "1@lid"}, {"s2", ""}, {long, "1@lid"}, {"s2", long}} {
		if err := s.SetStatusSender(c.id, c.raw, time.Unix(1, 0)); !errors.Is(err, errStatusKey) {
			t.Fatalf("SetStatusSender(%d, %d bytes) = %v", len(c.id), len(c.raw), err)
		}
	}
}

func TestPruneStatusMeta(t *testing.T) {
	s := newTestStore(t)
	for i, id := range []string{"old", "edge", "new"} {
		at := time.Unix(int64(100*(i+1)), 0) // 100, 200, 300
		if err := s.MarkStatusViewed(id, at); err != nil {
			t.Fatal(err)
		}
		if err := s.SetStatusSender(id, id+"@lid", at); err != nil {
			t.Fatal(err)
		}
	}
	n, err := s.PruneStatusMeta(time.Unix(200, 0)) // strictly older goes
	if err != nil || n != 2 {
		t.Fatalf("pruned %d %v, want 2", n, err)
	}
	v, err := s.StatusViewed([]string{"old", "edge", "new"})
	if err != nil || v["old"] || !v["edge"] || !v["new"] {
		t.Fatalf("after prune %v %v", v, err)
	}
	if raw, _ := s.StatusSender("old"); raw != "" {
		t.Fatalf("old sender kept: %q", raw)
	}
	if raw, _ := s.StatusSender("edge"); raw != "edge@lid" {
		t.Fatalf("edge sender lost: %q", raw)
	}
	if n, err := s.PruneStatusMeta(time.Unix(200, 0)); err != nil || n != 0 {
		t.Fatalf("second prune %d %v", n, err)
	}
}

func TestStatusMetaClosedAndConcurrent(t *testing.T) {
	s := newTestStore(t)
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() {
			id := fmt.Sprintf("c%d", i%4)
			_ = s.MarkStatusViewed(id, time.Unix(int64(i), 0))
			_ = s.SetStatusSender(id, fmt.Sprintf("%d@lid", i), time.Unix(int64(i), 0))
			_, _ = s.StatusViewed([]string{id})
			_, _ = s.StatusSender(id)
		})
	}
	wg.Wait()
	if n := count(t, s, `SELECT COUNT(*) FROM status_views`); n != 4 {
		t.Fatalf("views %d", n)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkStatusViewed("x", time.Unix(1, 0)); !errors.Is(err, ErrClosed) {
		t.Fatalf("mark after close = %v", err)
	}
	if err := s.SetStatusSender("x", "1@lid", time.Unix(1, 0)); !errors.Is(err, ErrClosed) {
		t.Fatalf("sender after close = %v", err)
	}
	if _, err := s.PruneStatusMeta(time.Unix(1, 0)); !errors.Is(err, ErrClosed) {
		t.Fatalf("prune after close = %v", err)
	}
	if _, err := s.StatusViewed([]string{"x"}); err == nil {
		t.Fatal("read after close succeeded")
	}
	if _, err := s.StatusSender("x"); err == nil {
		t.Fatal("sender read after close succeeded")
	}
}

// A corrupt row (a NULL key or a non-text one written by a foreign tool)
// does not break the reads.
func TestStatusMetaOddRows(t *testing.T) {
	s := newTestStore(t)
	mustExec(t, s, `INSERT INTO status_views (status_id, viewed_at) VALUES (X'41', 'not a time')`)
	mustExec(t, s, `INSERT INTO status_senders (status_id, sender_raw, received_at) VALUES ('b', X'31406C6964', 'x')`)
	if v, err := s.StatusViewed([]string{"A"}); err != nil {
		t.Fatalf("blob key read: %v %v", v, err)
	}
	if raw, err := s.StatusSender("b"); err != nil || raw != "1@lid" {
		t.Fatalf("blob sender %q %v", raw, err)
	}
	// Text times compare above every integer in SQLite: never pruned by
	// time, which is harmless (a stray row only greys an unknown ID).
	if _, err := s.PruneStatusMeta(time.Unix(1<<40, 0)); err != nil {
		t.Fatal(err)
	}
}

// A damaged database (a status table dropped behind the store's back)
// surfaces errors instead of wrong answers.
func TestStatusMetaMissingTables(t *testing.T) {
	s := newTestStore(t)
	mustExec(t, s, `DROP TABLE status_senders`)
	if _, err := s.PruneStatusMeta(time.Unix(1, 0)); err == nil {
		t.Fatal("prune without status_senders succeeded")
	}
	if _, err := s.StatusSender("x"); err == nil {
		t.Fatal("sender read without its table succeeded")
	}
	mustExec(t, s, `DROP TABLE status_views`)
	if _, err := s.StatusViewed([]string{"x"}); err == nil {
		t.Fatal("viewed read without its table succeeded")
	}
	if err := s.MarkStatusViewed("x", time.Unix(1, 0)); err == nil {
		t.Fatal("mark without its table succeeded")
	}
}
