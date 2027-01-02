package store

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// v1Fixture is the schema shipped with user_version 1 (testdata copy of the
// v1 schemaSQL) plus one row; upgrade tests start from it.
func v1Fixture(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "schema_v1.sql"))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw) + `
INSERT INTO chats (jid, kind, name) VALUES ('g@g.us', 1, 'Group');
INSERT INTO messages (chat_jid, id, sender_jid, ts, from_me, kind, text, reply_to_id, reply_to_sender)
  VALUES ('g@g.us', 'old', 's@s.whatsapp.net', 5, 0, 0, 'kept across upgrade', 'q', 'x@s.whatsapp.net');
PRAGMA user_version = 1;
`
}

// The base schema is what v1 shipped: changes go into migrations.
func TestBaseSchemaIsShippedV1(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "schema_v1.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != schemaSQL {
		t.Fatal("schemaSQL differs from the shipped v1 schema (testdata/schema_v1.sql); add a migration instead")
	}
}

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

func TestUpgradePollColumnsAlreadyPresent(t *testing.T) {
	for _, setup := range []string{
		"PRAGMA user_version = 11",
		"ALTER TABLE polls DROP COLUMN end_time; PRAGMA user_version = 11",
		// The released v12 has status tables, the early poll v12 has poll columns.
		"ALTER TABLE polls DROP COLUMN hide_voter_names; ALTER TABLE polls DROP COLUMN end_time; PRAGMA user_version = 12",
		"DROP TABLE status_styles; DROP TABLE status_hidden; PRAGMA user_version = 12",
	} {
		path := filepath.Join(t.TempDir(), "poll.db")
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		raw := openRaw(t, path)
		if _, err := raw.Exec("ALTER TABLE messages DROP COLUMN reply_selection; ALTER TABLE call_history DROP COLUMN video; ALTER TABLE chats DROP COLUMN archive_at; ALTER TABLE chats DROP COLUMN unarchived_at; " + setup); err != nil {
			t.Fatal(err)
		}
		if _, err := raw.Exec(`INSERT INTO call_history (call_id, peer_jid, chat_jid, direction, state, started_at, ended_at)
			VALUES ('legacy', 'p@s', 'p@s', 'incoming', 'ended', 1, 2)`); err != nil {
			t.Fatal(err)
		}
		raw.Close()
		s, err = Open(path)
		if err != nil {
			t.Fatal(err)
		}
		polls := columns(t, s.db, "polls")
		if userVersion(t, s.db) != schemaVersion || polls["end_time"] == "" || polls["hide_voter_names"] == "" ||
			columns(t, s.db, "status_styles")["status_id"] == "" || columns(t, s.db, "status_hidden")["jid"] == "" {
			t.Fatalf("incomplete migration after %s", setup)
		}
		if columns(t, s.db, "call_history")["video"] != "INTEGER" {
			t.Fatalf("call_history.video missing after %s", setup)
		}
		calls, err := s.Calls("", 10)
		if err != nil || len(calls) != 1 || calls[0].ID != "legacy" || calls[0].Video {
			t.Fatalf("legacy call after %s: %+v, %v", setup, calls, err)
		}
		s.Close()
	}
}

// checkV3 asserts the approved v2..v7 additions exist on db.
func checkV3(t *testing.T, db *sql.DB) {
	t.Helper()
	cols := columns(t, db, "messages")
	if cols["reply_to_kind"] != "INTEGER" || cols["reply_to_text"] != "TEXT" {
		t.Fatalf("messages columns = %v", cols)
	}
	if c := columns(t, db, "chats"); c["marked_unread"] != "INTEGER" {
		t.Fatalf("chats columns = %v", c)
	}
	mc := columns(t, db, "message_media")
	if mc["file_length"] != "INTEGER" || mc["seconds"] != "INTEGER" || mc["ptt"] != "INTEGER" {
		t.Fatalf("message_media columns = %v", mc)
	}
	rc := columns(t, db, "message_receipts")
	want := map[string]string{"chat_jid": "TEXT", "message_id": "TEXT", "recipient_jid": "TEXT",
		"delivered_at": "INTEGER", "read_at": "INTEGER", "played_at": "INTEGER"}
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
	for _, s := range []string{"WITHOUT ROWID", "ON DELETE CASCADE", "ON UPDATE CASCADE", "REFERENCES messages"} {
		if !strings.Contains(sqlText, s) {
			t.Fatalf("message_receipts DDL lacks %q: %s", s, sqlText)
		}
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name = 'message_receipts_v3'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("temporary receipts table left behind (%d, %v)", n, err)
	}
	if c := columns(t, db, "chats"); c["ephemeral_timer"] != "INTEGER" || c["ephemeral_since"] != "INTEGER" {
		t.Fatalf("chats lack the v4 columns: %v", c)
	}
	checkV5(t, db)
	checkV6(t, db)
	checkV7(t, db)
}

// checkReceiptsFK asserts the rebuilt receipts table rejects orphans and
// follows its message on update (LID->PN merge) and delete.
func checkReceiptsFK(t *testing.T, s *Store, chat, id string) {
	t.Helper()
	mustExec(t, s, `INSERT INTO message_receipts (chat_jid, message_id, recipient_jid, read_at) VALUES (?, ?, 'fk@s.whatsapp.net', 9)`, chat, id)
	if _, err := s.db.Exec(`INSERT INTO message_receipts (chat_jid, message_id, recipient_jid, read_at) VALUES (?, 'nope', 'r@s', 9)`, chat); err == nil {
		t.Fatal("FK must reject an orphan receipt")
	}
	mustExec(t, s, `UPDATE messages SET chat_jid = 'moved@g.us' WHERE chat_jid = ? AND id = ?`, chat, id)
	if n := count(t, s, `SELECT COUNT(*) FROM message_receipts WHERE chat_jid = 'moved@g.us' AND message_id = ?`, id); n == 0 {
		t.Fatal("receipts did not follow the message key update")
	}
	mustExec(t, s, `DELETE FROM messages WHERE chat_jid = 'moved@g.us' AND id = ?`, id)
	if n := count(t, s, `SELECT COUNT(*) FROM message_receipts WHERE message_id = ?`, id); n != 0 {
		t.Fatalf("receipts left after delete: %d", n)
	}
}

func TestMigrateFreshDB(t *testing.T) {
	s := newTestStore(t)
	checkV3(t, s.db)
	mustSave(t, s, msg("g@g.us", "m", 1, "x"))
	checkReceiptsFK(t, s, "g@g.us", "m")
}

func TestMigrateFromV1(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db")
	raw := openRaw(t, path)
	if _, err := raw.Exec(v1Fixture(t)); err != nil {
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
	checkV3(t, s.db)
	// Old rows survive; new columns are NULL (or their default) for them.
	m, err := s.Message("g@g.us", "old")
	if err != nil || m.Text != "kept across upgrade" || m.ReplyToID != "q" || m.ReplyToSender != "x@s.whatsapp.net" {
		t.Fatalf("old message after upgrade: %+v %v", m, err)
	}
	if n := count(t, s, `SELECT COUNT(*) FROM messages WHERE reply_to_kind IS NULL AND reply_to_text IS NULL`); n != 1 {
		t.Fatalf("new columns not NULL for old rows: %d", n)
	}
	if c, err := s.Chat("g@g.us"); err != nil || c.MarkedUnread || c.Name != "Group" {
		t.Fatalf("old chat after upgrade: %+v %v", c, err)
	}
	// Receipts work with FKs and cascade on update and delete.
	checkReceiptsFK(t, s, "g@g.us", "old")
	// Reopening an upgraded DB is a no-op.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s2, err := Open(path)
	if err != nil {
		t.Fatalf("reopen v3: %v", err)
	}
	defer s2.Close()
	checkV3(t, s2.db)
}

func TestMigrateFailureRollsBack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db")
	raw := openRaw(t, path)
	if _, err := raw.Exec(v1Fixture(t)); err != nil {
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

// v2Fixture builds a version 2 database at path (v1 fixture plus the
// shipped step 2) with media and receipt rows of every status.
func v2Fixture(t *testing.T, path string) {
	t.Helper()
	raw := openRaw(t, path)
	if _, err := raw.Exec(v1Fixture(t)); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(migrations[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`
UPDATE messages SET reply_to_kind = 1, reply_to_text = 'snippet' WHERE id = 'old';
INSERT INTO message_media (chat_jid, message_id, type, file_name, gif_playback) VALUES ('g@g.us', 'old', 2, 'v.mp4', 1);
INSERT INTO message_receipts (chat_jid, message_id, recipient_jid, status, ts) VALUES
  ('g@g.us', 'old', 'pending@s', 0, 10), ('g@g.us', 'old', 'sent@s', 1, 11),
  ('g@g.us', 'old', 'delivered@s', 2, 12), ('g@g.us', 'old', 'read@s', 3, 13),
  ('g@g.us', 'old', 'played@s', 4, 14), ('g@g.us', 'old', 'failed@s', 5, 15);
PRAGMA user_version = 2;`); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestMigrateFromV2(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db")
	v2Fixture(t, path)
	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open v2: %v", err)
	}
	defer s.Close()
	checkV3(t, s.db)
	m, err := s.Message("g@g.us", "old")
	if err != nil || m.Text != "kept across upgrade" || m.ReplyToKind != 1 || m.ReplyToText != "snippet" {
		t.Fatalf("old message after upgrade: %+v %v", m, err)
	}
	md, err := s.Media("g@g.us", "old")
	if err != nil || md.FileName != "v.mp4" || !md.GifPlayback || md.FileLength != 0 || md.Seconds != 0 || md.PTT {
		t.Fatalf("old media after upgrade: %+v %v", md, err)
	}
	if n := count(t, s, `SELECT COUNT(*) FROM message_media WHERE file_length IS NULL AND seconds IS NULL AND ptt = 0`); n != 1 {
		t.Fatalf("new media columns for old rows: %d", n)
	}
	if n := count(t, s, `SELECT COUNT(*) FROM chats WHERE marked_unread = 0`); n != 1 {
		t.Fatalf("marked_unread default for old chats: %d", n)
	}
	// Each old receipt's ts moved into the column of its status; rows of
	// other statuses are kept without a time.
	rs, err := s.Receipts("g@g.us", "old")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, r := range rs {
		got[r.RecipientJID] = fmt.Sprintf("%d/%d/%d", unixOr0(r.DeliveredAt), unixOr0(r.ReadAt), unixOr0(r.PlayedAt))
	}
	want := map[string]string{"pending@s": "0/0/0", "sent@s": "0/0/0", "delivered@s": "12/0/0",
		"read@s": "0/13/0", "played@s": "0/0/14", "failed@s": "0/0/0"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("migrated receipts = %v, want %v", got, want)
	}
	if rs[0].RecipientJID != "played@s" || rs[len(rs)-1].RecipientJID != "sent@s" {
		t.Fatalf("receipt order = %+v", rs)
	}
	checkReceiptsFK(t, s, "g@g.us", "old")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s2, err := Open(path)
	if err != nil {
		t.Fatalf("reopen v3: %v", err)
	}
	defer s2.Close()
	checkV3(t, s2.db)
}

func unixOr0(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}

// A failing step 3 leaves the v2 database exactly as it was.
func TestMigrateV3FailureRollsBack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db")
	v2Fixture(t, path)
	raw := openRaw(t, path)
	// A stray table with the temporary name makes the rebuild fail after
	// the ALTERs of the same step ran.
	if _, err := raw.Exec(`CREATE TABLE message_receipts_v3 (x INTEGER)`); err != nil {
		t.Fatal(err)
	}
	_ = raw.Close()
	if _, err := Open(path); err == nil || !strings.Contains(err.Error(), "migrate to version 3") {
		t.Fatalf("Open = %v, want a migration error", err)
	}
	raw = openRaw(t, path)
	if v := userVersion(t, raw); v != 2 {
		t.Fatalf("user_version after failed migration = %d, want 2", v)
	}
	if c := columns(t, raw, "chats"); c["marked_unread"] != "" {
		t.Fatalf("partial migration left marked_unread: %v", c)
	}
	if c := columns(t, raw, "message_media"); c["file_length"] != "" || c["ptt"] != "" {
		t.Fatalf("partial migration left media columns: %v", c)
	}
	if c := columns(t, raw, "message_receipts"); c["status"] != "INTEGER" || c["read_at"] != "" {
		t.Fatalf("receipts table changed: %v", c)
	}
	var n int
	if err := raw.QueryRow(`SELECT COUNT(*) FROM message_receipts`).Scan(&n); err != nil || n != 6 {
		t.Fatalf("old receipts = %d %v", n, err)
	}
}

// A database written by a newer schema is refused and left untouched.
func TestMigrateRefusesNewer(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db")
	raw := openRaw(t, path)
	if _, err := raw.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, schemaVersion+1)); err != nil {
		t.Fatal(err)
	}
	_ = raw.Close()
	if _, err := Open(path); err == nil || !strings.Contains(err.Error(), "newer") {
		t.Fatalf("Open = %v, want newer-schema error", err)
	}
}

// An orphan v2 receipt (stored while foreign keys were off) is dropped by
// the v3 copy instead of failing the migration.
func TestMigrateV3DropsOrphanReceipts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db")
	v2Fixture(t, path)
	raw, err := sql.Open("sqlite3", "file:"+path+"?_foreign_keys=0")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`INSERT INTO message_receipts (chat_jid, message_id, recipient_jid, status, ts)
		VALUES ('g@g.us', 'gone', 'r@s', 3, 20), ('x@s', 'old', 'r@s', 2, 21)`); err != nil {
		t.Fatal(err)
	}
	_ = raw.Close()
	s, err := Open(path)
	if err != nil {
		t.Fatalf("Open with orphans: %v", err)
	}
	defer s.Close()
	checkV3(t, s.db)
	if n := count(t, s, `SELECT COUNT(*) FROM message_receipts`); n != 6 {
		t.Fatalf("receipts after migration = %d, want the 6 with a parent", n)
	}
	if n := count(t, s, `SELECT COUNT(*) FROM pragma_foreign_key_check`); n != 0 {
		t.Fatalf("foreign key violations: %d", n)
	}
}

// A database of any older version gets the video column, keeps its calls as
// voice calls, and takes video calls from then on. When the last step fails
// or is interrupted, the database stays as it was and the next start repeats
// the upgrade.
func TestUpgradeCallVideoFromEveryVersion(t *testing.T) {
	const callVideoVersion = 16
	for from := 1; from < callVideoVersion; from++ {
		path := filepath.Join(t.TempDir(), "data.db")
		raw := openRaw(t, path)
		if _, err := raw.Exec(v1Fixture(t)); err != nil {
			t.Fatal(err)
		}
		tx, err := raw.Begin()
		if err != nil {
			t.Fatal(err)
		}
		if err := migrate(tx, 1, from); err != nil {
			t.Fatalf("build version %d: %v", from, err)
		}
		if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, from)); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(`INSERT INTO call_history (call_id, peer_jid, chat_jid, direction, state, started_at, ended_at)
			VALUES ('old', 'p@s', 'p@s', 'incoming', 'ended', 1, 2)`); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}

		// The process dies before the commit.
		tx, err = raw.Begin()
		if err != nil {
			t.Fatal(err)
		}
		if err := migrate(tx, from, schemaVersion); err != nil {
			t.Fatalf("migrate from %d: %v", from, err)
		}
		if err := tx.Rollback(); err != nil {
			t.Fatal(err)
		}
		if v, cols := userVersion(t, raw), columns(t, raw, "call_history"); v != from || cols["video"] != "" {
			t.Fatalf("version %d after an interruption: version %d, columns %v", from, v, cols)
		}
		// The step fails.
		if _, err := raw.Exec(`ALTER TABLE call_history ADD COLUMN video TEXT`); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(path); err == nil || !strings.Contains(err.Error(), fmt.Sprintf("migrate to version %d", callVideoVersion)) {
			t.Fatalf("version %d with a stray column: %v", from, err)
		}
		if v := userVersion(t, raw); v != from {
			t.Fatalf("version %d became %d by a failed upgrade", from, v)
		}
		if _, err := raw.Exec(`ALTER TABLE call_history DROP COLUMN video`); err != nil {
			t.Fatal(err)
		}
		_ = raw.Close()

		s, err := Open(path)
		if err != nil {
			t.Fatalf("upgrade from %d: %v", from, err)
		}
		if err := s.CallStarted("new", "p@s", "p@s", "incoming", "ringing", time.Unix(10, 0), true); err != nil {
			t.Fatal(err)
		}
		calls, err := s.Calls("", 10)
		if err != nil || len(calls) != 2 || calls[0].ID != "new" || !calls[0].Video || calls[1].ID != "old" || calls[1].Video {
			t.Fatalf("upgrade from %d: calls %+v, %v", from, calls, err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
