package store

import (
	"path/filepath"
	"testing"
)

func TestPendingDeleteSurvivesReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	mustSave(t, s, msg("c", "one", 1, "body"))
	if _, err := s.DeleteMessagesForMe("c", []string{"one"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	pending, err := s.PendingDeletes()
	if err != nil || len(pending) != 1 || pending[0].ID != "one" {
		t.Fatalf("pending after reopen: %+v, %v", pending, err)
	}
	if err := s.ClearPendingDelete("c", "one"); err != nil {
		t.Fatal(err)
	}
	if pending, err := s.PendingDeletes(); err != nil || len(pending) != 0 {
		t.Fatalf("pending after send: %+v, %v", pending, err)
	}
}

func TestUpgradeEarlierPendingDeleteV8(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	mustSave(t, s, msg("c", "one", 1, "body"))
	if _, err := s.DeleteMessagesForMe("c", []string{"one"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	raw := openRaw(t, path)
	if _, err := raw.Exec(`ALTER TABLE messages DROP COLUMN reply_selection; ALTER TABLE message_media DROP COLUMN album_id; ALTER TABLE call_history DROP COLUMN video; ALTER TABLE chats DROP COLUMN archive_at; ALTER TABLE chats DROP COLUMN unarchived_at`); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`INSERT INTO call_history (call_id, peer_jid, chat_jid, direction, state, started_at, ended_at)
		VALUES ('legacy', 'p@s', 'p@s', 'incoming', 'ended', 1, 2)`); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`ALTER TABLE polls DROP COLUMN hide_voter_names; ALTER TABLE polls DROP COLUMN end_time`); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`PRAGMA user_version = 8`); err != nil {
		t.Fatal(err)
	}
	raw.Close()
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if columns(t, s.db, "message_media")["album_id"] != "TEXT" {
		t.Fatal("album column not restored")
	}
	if columns(t, s.db, "call_history")["video"] != "INTEGER" {
		t.Fatal("call_history.video not restored")
	}
	if calls, err := s.Calls("", 10); err != nil || len(calls) != 1 || calls[0].Video {
		t.Fatalf("legacy call after upgrade: %+v, %v", calls, err)
	}
	if pending, err := s.PendingDeletes(); err != nil || len(pending) != 1 {
		t.Fatalf("pending delete lost: %+v, %v", pending, err)
	}
}
