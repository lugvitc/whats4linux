package store

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "data.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func msg(chat, id string, ts int64, text string) model.Message {
	return model.Message{
		ID: id, ChatID: chat, SenderID: "s@s.whatsapp.net",
		At: time.Unix(ts, 0), Kind: model.KindText, Text: text,
	}
}

func mustSave(t *testing.T, s *Store, m model.Message) {
	t.Helper()
	if err := s.SaveMessage(m); err != nil {
		t.Fatalf("SaveMessage(%s/%s): %v", m.ChatID, m.ID, err)
	}
}

func mustExec(t *testing.T, s *Store, q string, args ...any) {
	t.Helper()
	if _, err := s.db.Exec(q, args...); err != nil {
		t.Fatalf("exec %q: %v", q, err)
	}
}

func count(t *testing.T, s *Store, q string, args ...any) int {
	t.Helper()
	var n int
	if err := s.db.QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatalf("count %q: %v", q, err)
	}
	return n
}

func ptr[T any](v T) *T { return &v }

// addAux inserts one row in every message-scoped auxiliary table for (chat,id).
func addAux(t *testing.T, s *Store, chat, id string) {
	t.Helper()
	mustExec(t, s, `INSERT INTO message_media (chat_jid, message_id, type, file_name) VALUES (?, ?, 1, 'f.jpg')`, chat, id)
	mustExec(t, s, `INSERT INTO reactions (chat_jid, message_id, sender_id, emoji) VALUES (?, ?, 'r@s', '👍')`, chat, id)
	mustExec(t, s, `INSERT INTO polls (chat_jid, message_id, name, options_json) VALUES (?, ?, 'p', '[]')`, chat, id)
	mustExec(t, s, `INSERT INTO poll_votes (chat_jid, poll_message_id, sender_jid, options_json, updated_at) VALUES (?, ?, 'v@s', '[]', 1)`, chat, id)
	mustExec(t, s, `INSERT INTO link_previews (chat_jid, message_id, url) VALUES (?, ?, 'https://x')`, chat, id)
	mustExec(t, s, `INSERT INTO pinned_messages (chat_jid, message_id, sender_jid, pinned_at, expiry) VALUES (?, ?, 'p@s', 1, 0)`, chat, id)
	mustExec(t, s, `INSERT INTO message_receipts (chat_jid, message_id, recipient_jid, read_at) VALUES (?, ?, 'r@s', 1)`, chat, id)
	mustExec(t, s, `INSERT INTO business_cards (chat_jid, message_id, format, actions_json) VALUES (?, ?, 0, '[]')`, chat, id)
}

var auxTables = []struct{ table, idCol string }{
	{"message_entities", "message_id"},
	{"message_media", "message_id"},
	{"reactions", "message_id"},
	{"polls", "message_id"},
	{"poll_votes", "poll_message_id"},
	{"link_previews", "message_id"},
	{"pinned_messages", "message_id"},
	{"message_receipts", "message_id"},
	{"business_cards", "message_id"},
}

func childCount(t *testing.T, s *Store, table, idCol, chat, id string) int {
	t.Helper()
	return count(t, s, `SELECT COUNT(*) FROM `+table+` WHERE chat_jid = ? AND `+idCol+` = ?`, chat, id)
}
