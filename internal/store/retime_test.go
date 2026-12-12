package store

import (
	"errors"
	"testing"
	"time"
)

// RetimeMessage moves an own message to the server's timestamp and keeps
// the chat preview on the newest message.
func TestRetimeMessage(t *testing.T) {
	s := newTestStore(t)
	const chat = "c@s.whatsapp.net"
	mustSave(t, s, msg(chat, "a", 100, "a"))
	mustSave(t, s, msg(chat, "b", 200, "b"))
	for _, m := range []struct {
		id string
		ts int64
	}{{"a", 100}, {"b", 200}} {
		if err := s.TouchChat(chat, m.id, time.Unix(m.ts, 0), false); err != nil {
			t.Fatal(err)
		}
	}
	last := func() (string, int64) {
		t.Helper()
		c, err := s.Chat(chat)
		if err != nil {
			t.Fatal(err)
		}
		var id string
		if err := s.db.QueryRow(`SELECT last_message_id FROM chats WHERE jid = ?`, chat).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id, c.LastAt.Unix()
	}

	// The preview moves backwards in time: the newest message takes over.
	if err := s.RetimeMessage(chat, "b", time.Unix(50, 0)); err != nil {
		t.Fatal(err)
	}
	if m, _ := s.Message(chat, "b"); m.At.Unix() != 50 {
		t.Fatalf("ts %d, want 50", m.At.Unix())
	}
	if id, at := last(); id != "a" || at != 100 {
		t.Fatalf("preview %s@%d, want a@100", id, at)
	}
	// A non-preview message that becomes the newest takes the preview.
	if err := s.RetimeMessage(chat, "b", time.Unix(300, 0)); err != nil {
		t.Fatal(err)
	}
	if id, at := last(); id != "b" || at != 300 {
		t.Fatalf("preview %s@%d, want b@300", id, at)
	}
	// The preview moving forward stays the preview.
	if err := s.RetimeMessage(chat, "b", time.Unix(301, 0)); err != nil {
		t.Fatal(err)
	}
	if id, at := last(); id != "b" || at != 301 {
		t.Fatalf("preview %s@%d, want b@301", id, at)
	}
	// A non-preview message still older than the preview changes nothing.
	if err := s.RetimeMessage(chat, "a", time.Unix(150, 0)); err != nil {
		t.Fatal(err)
	}
	if id, at := last(); id != "b" || at != 301 {
		t.Fatalf("preview %s@%d, want b@301", id, at)
	}
	// Equal timestamps: the higher ID wins the recomputed preview.
	if err := s.RetimeMessage(chat, "b", time.Unix(150, 0)); err != nil {
		t.Fatal(err)
	}
	if id, at := last(); id != "b" || at != 150 {
		t.Fatalf("tie preview %s@%d, want b@150", id, at)
	}

	// A message without a chat row is retimed alone.
	mustSave(t, s, msg("lone@s.whatsapp.net", "x", 10, "x"))
	if err := s.RetimeMessage("lone@s.whatsapp.net", "x", time.Unix(20, 0)); err != nil {
		t.Fatal(err)
	}
	if m, _ := s.Message("lone@s.whatsapp.net", "x"); m.At.Unix() != 20 {
		t.Fatalf("lone ts %d", m.At.Unix())
	}

	if err := s.RetimeMessage(chat, "missing", time.Unix(1, 0)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing message: %v", err)
	}
	if err := s.RetimeMessage("", "a", time.Unix(1, 0)); err == nil {
		t.Fatal("empty chat accepted")
	}
	if err := s.RetimeMessage(chat, "", time.Unix(1, 0)); err == nil {
		t.Fatal("empty id accepted")
	}
	_ = s.Close()
	if err := s.RetimeMessage(chat, "a", time.Unix(1, 0)); err == nil {
		t.Fatal("retime on a closed store succeeded")
	}
}

// SetUnread seeds an absolute unread count, creating the chat row.
func TestSetUnread(t *testing.T) {
	s := newTestStore(t)
	const chat = "u@s.whatsapp.net"
	if err := s.SetUnread(chat, 7); err != nil {
		t.Fatal(err)
	}
	if c, err := s.Chat(chat); err != nil || c.Unread != 7 {
		t.Fatalf("chat %+v %v", c, err)
	}
	if err := s.TouchChat(chat, "", time.Unix(1, 0), true); err != nil {
		t.Fatal(err)
	}
	if err := s.SetUnread(chat, 2); err != nil {
		t.Fatal(err)
	}
	if c, _ := s.Chat(chat); c.Unread != 2 {
		t.Fatalf("unread %d, want 2 (absolute)", c.Unread)
	}
	if err := s.SetUnread(chat, 0); err != nil {
		t.Fatal(err)
	}
	if c, _ := s.Chat(chat); c.Unread != 0 {
		t.Fatalf("unread %d, want 0", c.Unread)
	}
	if err := s.SetUnread("", 1); err == nil {
		t.Fatal("empty chat accepted")
	}
	if err := s.SetUnread(chat, -1); err == nil {
		t.Fatal("negative count accepted")
	}
	_ = s.Close()
	if err := s.SetUnread(chat, 1); err == nil {
		t.Fatal("set on a closed store succeeded")
	}
}
