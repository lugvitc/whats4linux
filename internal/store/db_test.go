package store

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestOpenPragmasAndSchema(t *testing.T) {
	s := newTestStore(t)

	var mode string
	if err := s.db.QueryRow(`PRAGMA journal_mode`).Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("journal_mode = %q, %v; want wal", mode, err)
	}
	// Pragmas are per connection: check several pooled connections at once.
	conns := make([]*sql.Conn, 3)
	for i := range conns {
		c, err := s.db.Conn(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		conns[i] = c
	}
	for _, c := range conns {
		var fk, bt int
		if err := c.QueryRowContext(t.Context(), `PRAGMA foreign_keys`).Scan(&fk); err != nil || fk != 1 {
			t.Fatalf("foreign_keys = %d, %v", fk, err)
		}
		if err := c.QueryRowContext(t.Context(), `PRAGMA busy_timeout`).Scan(&bt); err != nil || bt != 5000 {
			t.Fatalf("busy_timeout = %d, %v", bt, err)
		}
		var sd int
		if err := c.QueryRowContext(t.Context(), `PRAGMA secure_delete`).Scan(&sd); err != nil || sd != 1 {
			t.Fatalf("secure_delete = %d, %v; want 1", sd, err)
		}
	}
	for _, c := range conns {
		_ = c.Close()
	}

	want := []string{
		"avatars", "business_cards", "calendar_import", "calendar_invites", "calendar_items", "calendar_responses", "call_favorites", "call_history", "chats", "image_index", "link_previews", "message_entities",
		"message_media", "message_receipts", "message_sequence", "messages", "pending_delete_for_me", "pending_edits", "pinned_messages", "poll_votes", "polls", "reactions", "starred_messages",
		"status_hidden", "status_senders", "status_styles", "status_views", "sticker_library",
	}
	rows, err := s.db.Query(`SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		got = append(got, n)
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("tables = %v, want %v", got, want)
	}
	if n := count(t, s, `SELECT COUNT(*) FROM sqlite_master WHERE name = 'read_receipts'`); n != 0 {
		t.Fatal("read_receipts must not exist")
	}
	var v int
	if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil || v != schemaVersion {
		t.Fatalf("user_version = %d, %v", v, err)
	}
}

func TestOpenTwiceIsIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	mustSave(t, s, msg("c", "1", 1, "hello"))
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s2, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer s2.Close()
	if m, err := s2.Message("c", "1"); err != nil || m.Text != "hello" {
		t.Fatalf("after reopen: %+v %v", m, err)
	}
}

func TestOpenErrors(t *testing.T) {
	if _, err := Open(""); err == nil {
		t.Fatal("empty path must fail")
	}
	if _, err := Open(filepath.Join(t.TempDir(), "missing", "dir", "data.db")); err == nil {
		t.Fatal("missing directory must fail")
	}
	dir := t.TempDir()
	bad := filepath.Join(dir, "data.db")
	if err := os.WriteFile(bad, []byte("this is not a sqlite database, definitely not, really"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(bad); err == nil {
		t.Fatal("corrupt file must fail")
	}
	// A newer schema than we understand must be refused.
	newer := filepath.Join(dir, "newer.db")
	db, err := sql.Open("sqlite3", newer)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, schemaVersion+1)); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	if _, err := Open(newer); err == nil {
		t.Fatal("newer schema must fail")
	}
}

func TestCloseIdempotentAndWritesAfterClose(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "data.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	checks := map[string]error{
		"SaveMessage": s.SaveMessage(msg("c", "1", 1, "x")),
		"EditMessage": s.EditMessage("c", "1", "y", nil),
		"MarkDeleted": s.MarkDeleted("c", "1"),
		"SetStatus":   s.SetStatus("c", []string{"1"}, model.StatusRead),
		"UpsertChat":  s.UpsertChat(ChatPatch{JID: "c"}),
		"TouchChat":   s.TouchChat("c", "1", time.Unix(1, 0), true),
		"ClearUnread": s.ClearUnread("c"),
		"MergeChat":   s.MergeChat("a", "b"),
	}
	for name, err := range checks {
		if !errors.Is(err, ErrClosed) {
			t.Errorf("%s after Close: %v, want ErrClosed", name, err)
		}
	}
	if _, err := s.Message("c", "1"); err == nil {
		t.Error("Message after Close must fail")
	}
	if _, err := s.Messages("c", 10, nil); err == nil {
		t.Error("Messages after Close must fail")
	}
	if _, err := s.Chats(); err == nil {
		t.Error("Chats after Close must fail")
	}
}

// TestWriteErrorsRollBack forces failures inside and around write transactions.
func TestWriteErrorsRollBack(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, msg("c", "1", 1, "x"))

	// Entities insert fails -> whole SaveMessage rolled back.
	mustExec(t, s, `DROP TABLE message_entities`)
	m := msg("c", "2", 2, "bold")
	m.Entities = []model.Entity{{Type: 1, Offset: 0, Length: 4}}
	if err := s.SaveMessage(m); err == nil {
		t.Fatal("SaveMessage must fail without message_entities")
	}
	if _, err := s.Message("c", "2"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("failed save must roll back, got %v", err)
	}
	if err := s.EditMessage("c", "1", "y", nil); err == nil {
		t.Fatal("EditMessage must fail without message_entities")
	}
	if err := s.MarkDeleted("c", "1"); err == nil {
		t.Fatal("MarkDeleted must fail without message_entities")
	}
	if err := s.MergeChat("c", "d"); err == nil {
		t.Fatal("MergeChat must fail without message_entities")
	}
	if _, err := s.Message("c", "1"); err == nil {
		t.Fatal("Message must fail without message_entities")
	}
	if _, err := s.Messages("c", 10, nil); err == nil {
		t.Fatal("Messages must fail without message_entities")
	}

	mustExec(t, s, `DROP TABLE chats`)
	for name, err := range map[string]error{
		"UpsertChat":  s.UpsertChat(ChatPatch{JID: "c", Name: ptr("n")}),
		"UpsertChat2": s.UpsertChat(ChatPatch{JID: "c"}),
		"TouchChat":   s.TouchChat("c", "1", time.Unix(1, 0), false),
		"ClearUnread": s.ClearUnread("c"),
	} {
		if err == nil {
			t.Errorf("%s must fail without chats", name)
		}
	}
	if _, err := s.Chats(); err == nil {
		t.Fatal("Chats must fail without chats")
	}

	mustExec(t, s, `DROP TABLE messages`)
	for name, err := range map[string]error{
		"SaveMessage": s.SaveMessage(msg("c", "3", 3, "x")),
		"EditMessage": s.EditMessage("c", "1", "y", nil),
		"MarkDeleted": s.MarkDeleted("c", "1"),
		"SetStatus":   s.SetStatus("c", []string{"1"}, model.StatusRead),
		"MergeChat":   s.MergeChat("c", "d"),
	} {
		if err == nil {
			t.Errorf("%s must fail without messages", name)
		}
	}
}

// TestBeginFailure covers the writer when the database cannot start a transaction.
func TestBeginFailure(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "data.db"))
	if err != nil {
		t.Fatal(err)
	}
	_ = s.db.Close()
	if err := s.SaveMessage(msg("c", "1", 1, "x")); err == nil || errors.Is(err, ErrClosed) {
		t.Fatalf("SaveMessage on closed db: %v", err)
	}
	// sql.DB.Close is idempotent; Close must still stop the writer cleanly.
	_ = s.Close()
}

func TestForeignKeysCascade(t *testing.T) {
	s := newTestStore(t)
	m := msg("c", "1", 1, "bold link")
	m.Entities = []model.Entity{{Type: 1, Offset: 0, Length: 4}, {Type: 9, Offset: 5, Length: 4, Data: "https://l"}}
	mustSave(t, s, m)
	mustSave(t, s, msg("c", "2", 2, "keep"))
	addAux(t, s, "c", "1")
	addAux(t, s, "c", "2")

	for _, a := range auxTables {
		if a.table == "message_entities" {
			continue
		}
		if n := childCount(t, s, a.table, a.idCol, "c", "1"); n != 1 {
			t.Fatalf("%s before delete = %d", a.table, n)
		}
	}
	mustExec(t, s, `DELETE FROM messages WHERE chat_jid = 'c' AND id = '1'`)
	for _, a := range auxTables {
		if n := childCount(t, s, a.table, a.idCol, "c", "1"); n != 0 {
			t.Errorf("%s rows left after delete: %d", a.table, n)
		}
	}
	for _, a := range auxTables {
		if a.table == "message_entities" {
			continue
		}
		if n := childCount(t, s, a.table, a.idCol, "c", "2"); n != 1 {
			t.Errorf("%s rows of other message = %d", a.table, n)
		}
	}
	// Orphan children are rejected.
	if _, err := s.db.Exec(`INSERT INTO reactions (chat_jid, message_id, sender_id, emoji) VALUES ('c', 'nope', 's', 'x')`); err == nil {
		t.Fatal("FK must reject orphan reaction")
	}
	// Non-message tables accept rows freely.
	mustExec(t, s, `INSERT INTO call_history (call_id, peer_jid, chat_jid, direction, state, started_at) VALUES ('k', 'p', 'c', 'in', 'ringing', 1)`)
	mustExec(t, s, `INSERT INTO image_index (message_id, sha256, mime, width, height, created_at) VALUES ('i', 'h', 'image/png', 1, 1, 1)`)
	mustExec(t, s, `INSERT INTO avatars (jid, path, updated_at) VALUES ('a@s', '/x.jpg', 1)`)
}

func TestConcurrentWrites(t *testing.T) {
	s := newTestStore(t)
	const workers, per = 8, 40
	var wg sync.WaitGroup
	errs := make(chan error, workers*per*4)
	for w := range workers {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			chat := fmt.Sprintf("chat%d", w%3)
			for i := range per {
				id := fmt.Sprintf("w%d-%03d", w, i)
				at := time.Unix(int64(1000+i), 0)
				m := msg(chat, id, at.Unix(), "t")
				m.Entities = []model.Entity{{Type: 1, Offset: 0, Length: 1}}
				if err := s.SaveMessage(m); err != nil {
					errs <- err
				}
				if err := s.TouchChat(chat, id, at, true); err != nil {
					errs <- err
				}
				if err := s.SetStatus(chat, []string{id}, model.StatusDelivered); err != nil {
					errs <- err
				}
				if _, err := s.Messages(chat, 20, nil); err != nil {
					errs <- err
				}
			}
		}(w)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	if n := count(t, s, `SELECT COUNT(*) FROM messages`); n != workers*per {
		t.Fatalf("messages = %d, want %d", n, workers*per)
	}
	if n := count(t, s, `SELECT COUNT(*) FROM message_entities`); n != workers*per {
		t.Fatalf("entities = %d", n)
	}
	if n := count(t, s, `SELECT SUM(unread_count) FROM chats`); n != workers*per {
		t.Fatalf("unread sum = %d", n)
	}
	if n := count(t, s, `SELECT COUNT(*) FROM messages WHERE status = ?`, int(model.StatusDelivered)); n != workers*per {
		t.Fatalf("delivered = %d", n)
	}
	chats, err := s.Chats()
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]string, len(chats))
	for i, c := range chats {
		ids[i] = c.ID
	}
	sort.Strings(ids)
	if fmt.Sprint(ids) != "[chat0 chat1 chat2]" {
		t.Fatalf("chats = %v", ids)
	}
}

// TestCloseWhileWriting closes the store while writers are busy: no panic,
// no deadlock, every write either succeeds or reports ErrClosed.
func TestCloseWhileWriting(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "data.db"))
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for w := range 8 {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := range 50 {
				err := s.SaveMessage(msg("c", fmt.Sprintf("%d-%d", w, i), int64(i), "x"))
				if err != nil && !errors.Is(err, ErrClosed) {
					t.Errorf("unexpected: %v", err)
					return
				}
			}
		}(w)
	}
	time.Sleep(5 * time.Millisecond)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
}

func TestOpenOddPath(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "we ird#dir?x=1&y%20")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "data.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	mustSave(t, s, msg("c", "1", 1, "x"))
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("database not at the requested path: %v", err)
	}
}
