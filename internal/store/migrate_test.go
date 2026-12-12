package store

import (
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// schemaV1 is the data.db schema as shipped with user_version 1 (before the
// receipts table and reply snippet columns). Upgrade tests start from it.
const schemaV1 = `
CREATE TABLE chats (
  jid TEXT PRIMARY KEY, kind INTEGER NOT NULL,
  name TEXT, parent_jid TEXT, is_parent INTEGER DEFAULT 0, is_default_sub INTEGER DEFAULT 0,
  pinned_at INTEGER, archived INTEGER DEFAULT 0, muted_until INTEGER DEFAULT 0,
  unread_count INTEGER DEFAULT 0, last_message_id TEXT, last_activity INTEGER DEFAULT 0
);
CREATE TABLE messages (
  chat_jid TEXT NOT NULL, id TEXT NOT NULL, sender_jid TEXT NOT NULL,
  ts INTEGER NOT NULL, from_me INTEGER NOT NULL, kind INTEGER NOT NULL,
  text TEXT NOT NULL DEFAULT '',
  reply_to_id TEXT, reply_to_sender TEXT,
  edited INTEGER DEFAULT 0, forwarded INTEGER DEFAULT 0, deleted INTEGER DEFAULT 0,
  status INTEGER DEFAULT 0,
  PRIMARY KEY (chat_jid, id)
) WITHOUT ROWID;
CREATE INDEX messages_cursor ON messages(chat_jid, ts DESC, id DESC);
INSERT INTO chats (jid, kind, name) VALUES ('g@g.us', 1, 'Group');
INSERT INTO messages (chat_jid, id, sender_jid, ts, from_me, kind, text, reply_to_id, reply_to_sender)
  VALUES ('g@g.us', 'old', 's@s.whatsapp.net', 5, 0, 0, 'kept across upgrade', 'q', 'x@s.whatsapp.net');
PRAGMA user_version = 1;
`

func openRaw(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite3", "file:"+path+"?_foreign_keys=1")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func columns(t *testing.T, db *sql.DB, table string) map[string]string {
	t.Helper()
	rows, err := db.Query(`SELECT name, type FROM pragma_table_info(?)`, table)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var n, typ string
		if err := rows.Scan(&n, &typ); err != nil {
			t.Fatal(err)
		}
		out[n] = typ
	}
	return out
}

func userVersion(t *testing.T, db *sql.DB) int {
	t.Helper()
	var v int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

// checkV2 asserts the approved v2 additions exist on db.
func checkV2(t *testing.T, db *sql.DB) {
	t.Helper()
	cols := columns(t, db, "messages")
	if cols["reply_to_kind"] != "INTEGER" || cols["reply_to_text"] != "TEXT" {
		t.Fatalf("messages columns = %v", cols)
	}
	rc := columns(t, db, "message_receipts")
	want := map[string]string{"chat_jid": "TEXT", "message_id": "TEXT", "recipient_jid": "TEXT", "status": "INTEGER", "ts": "INTEGER"}
	if fmt.Sprint(rc) != fmt.Sprint(want) {
		t.Fatalf("message_receipts columns = %v, want %v", rc, want)
	}
	var pk string
	if err := db.QueryRow(`SELECT group_concat(name, ',') FROM (SELECT name FROM pragma_table_info('message_receipts') WHERE pk > 0 ORDER BY pk)`).Scan(&pk); err != nil {
		t.Fatal(err)
	}
	if pk != "chat_jid,message_id,recipient_jid" {
		t.Fatalf("message_receipts pk = %q", pk)
	}
	var sqlText string
	if err := db.QueryRow(`SELECT sql FROM sqlite_master WHERE name = 'message_receipts'`).Scan(&sqlText); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"WITHOUT ROWID", "ON DELETE CASCADE", "ON UPDATE CASCADE"} {
		if !strings.Contains(sqlText, s) {
			t.Fatalf("message_receipts DDL lacks %q: %s", s, sqlText)
		}
	}
	if v := userVersion(t, db); v != 2 || schemaVersion != 2 {
		t.Fatalf("user_version = %d (schemaVersion %d), want 2", v, schemaVersion)
	}
}

func TestMigrateFreshDB(t *testing.T) {
	s := newTestStore(t)
	checkV2(t, s.db)
}

func TestMigrateFromV1(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db")
	raw := openRaw(t, path)
	if _, err := raw.Exec(schemaV1); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open v1: %v", err)
	}
	defer s.Close()
	checkV2(t, s.db)
	// Old rows survive; new columns are NULL for them.
	m, err := s.Message("g@g.us", "old")
	if err != nil || m.Text != "kept across upgrade" || m.ReplyToID != "q" || m.ReplyToSender != "x@s.whatsapp.net" {
		t.Fatalf("old message after upgrade: %+v %v", m, err)
	}
	if n := count(t, s, `SELECT COUNT(*) FROM messages WHERE reply_to_kind IS NULL AND reply_to_text IS NULL`); n != 1 {
		t.Fatalf("new columns not NULL for old rows: %d", n)
	}
	// Tables missing from the v1 file are created by the base schema.
	if n := count(t, s, `SELECT COUNT(*) FROM sqlite_master WHERE name IN ('reactions', 'avatars', 'message_entities')`); n != 3 {
		t.Fatalf("base tables after upgrade: %d", n)
	}
	// Receipts work with FKs and cascade on delete.
	mustExec(t, s, `INSERT INTO message_receipts (chat_jid, message_id, recipient_jid, status, ts) VALUES ('g@g.us', 'old', 'r@s.whatsapp.net', 3, 9)`)
	if _, err := s.db.Exec(`INSERT INTO message_receipts (chat_jid, message_id, recipient_jid, status, ts) VALUES ('g@g.us', 'nope', 'r@s', 3, 9)`); err == nil {
		t.Fatal("FK must reject an orphan receipt")
	}
	mustExec(t, s, `DELETE FROM messages WHERE id = 'old'`)
	if n := count(t, s, `SELECT COUNT(*) FROM message_receipts`); n != 0 {
		t.Fatalf("receipts left after delete: %d", n)
	}
	// Reopening an upgraded DB is a no-op.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s2, err := Open(path)
	if err != nil {
		t.Fatalf("reopen v2: %v", err)
	}
	defer s2.Close()
	checkV2(t, s2.db)
}

func TestMigrateFailureRollsBack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db")
	raw := openRaw(t, path)
	if _, err := raw.Exec(schemaV1); err != nil {
		t.Fatal(err)
	}
	// A stray column with the name the migration adds makes the step fail.
	if _, err := raw.Exec(`ALTER TABLE messages ADD COLUMN reply_to_text TEXT`); err != nil {
		t.Fatal(err)
	}
	_ = raw.Close()
	if _, err := Open(path); err == nil || !strings.Contains(err.Error(), "migrate to version 2") {
		t.Fatalf("Open = %v, want a migration error", err)
	}
	raw = openRaw(t, path)
	if v := userVersion(t, raw); v != 1 {
		t.Fatalf("user_version after failed migration = %d, want 1", v)
	}
	if cols := columns(t, raw, "messages"); cols["reply_to_kind"] != "" {
		t.Fatalf("partial migration left reply_to_kind: %v", cols)
	}
	if n := 0; raw.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name = 'message_receipts'`).Scan(&n) != nil || n != 0 {
		t.Fatalf("partial migration left message_receipts")
	}
}

func TestMigrationsTable(t *testing.T) {
	if len(migrations) != schemaVersion-1 {
		t.Fatalf("%d migrations for schema version %d", len(migrations), schemaVersion)
	}
	for i, m := range migrations {
		if strings.TrimSpace(m) == "" {
			t.Fatalf("migration %d is empty", i+2)
		}
	}
	if err := migrate(nil, 3, 2); !errors.Is(err, errDowngrade) {
		t.Fatalf("migrate down = %v", err)
	}
}
