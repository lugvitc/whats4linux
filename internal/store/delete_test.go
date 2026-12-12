package store

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
)

func lastID(t *testing.T, s *Store, chat string) string {
	t.Helper()
	var id *string
	if err := s.db.QueryRow(`SELECT last_message_id FROM chats WHERE jid = ?`, chat).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if id == nil {
		return ""
	}
	return *id
}

func TestDeleteMessages(t *testing.T) {
	s := newTestStore(t)
	const chat = "c@s.whatsapp.net"
	for i, id := range []string{"a", "b", "c", "d"} {
		m := msg(chat, id, int64(100+i), "text "+id)
		m.Entities = []model.Entity{{Type: textfmt.Bold, Offset: 0, Length: 4}}
		mustSave(t, s, m)
		if err := s.TouchChat(chat, id, m.At, false); err != nil {
			t.Fatal(err)
		}
		addAux(t, s, chat, id)
	}
	// Another chat with the same IDs is untouched.
	mustSave(t, s, msg("o@s.whatsapp.net", "a", 1, "other"))

	got, err := s.DeleteMessages(chat, []string{"b", "zz", "b", "", "a"})
	if err != nil || !reflect.DeepEqual(got, []string{"b", "a"}) {
		t.Fatalf("DeleteMessages = %v, %v", got, err)
	}
	for _, id := range []string{"a", "b"} {
		if ok, _ := s.HasMessage(chat, id); ok {
			t.Errorf("%s still stored", id)
		}
		for _, at := range auxTables {
			if n := childCount(t, s, at.table, at.idCol, chat, id); n != 0 {
				t.Errorf("%s rows of %s left: %d", at.table, id, n)
			}
		}
	}
	for _, at := range auxTables {
		if n := childCount(t, s, at.table, at.idCol, chat, "c"); n == 0 {
			t.Errorf("%s rows of kept message c gone", at.table)
		}
	}
	if ok, _ := s.HasMessage("o@s.whatsapp.net", "a"); !ok {
		t.Fatal("other chat's message deleted")
	}
	// The preview (d) was not deleted: unchanged.
	if id := lastID(t, s, chat); id != "d" {
		t.Fatalf("preview %q, want d", id)
	}
	before, _ := s.Chat(chat)
	// Deleting the preview moves it to the newest remaining message.
	if got, err := s.DeleteMessages(chat, []string{"d"}); err != nil || len(got) != 1 {
		t.Fatalf("delete d: %v %v", got, err)
	}
	after, _ := s.Chat(chat)
	if id := lastID(t, s, chat); id != "c" || after.LastMessage != "text c" {
		t.Fatalf("preview %q (%q), want c", id, after.LastMessage)
	}
	if !after.LastAt.Equal(before.LastAt) {
		t.Fatalf("last activity moved %v -> %v", before.LastAt, after.LastAt)
	}
	// All deleted: no preview, the row stays.
	if got, err := s.DeleteMessages(chat, []string{"c"}); err != nil || len(got) != 1 {
		t.Fatalf("delete c: %v %v", got, err)
	}
	if id := lastID(t, s, chat); id != "" {
		t.Fatalf("preview %q after deleting all", id)
	}
	if c, err := s.Chat(chat); err != nil || c.LastMessage != "" {
		t.Fatalf("chat after deleting all: %+v %v", c, err)
	}
	// Nothing to delete.
	for _, ids := range [][]string{nil, {}, {""}, {"missing"}} {
		if got, err := s.DeleteMessages(chat, ids); err != nil || len(got) != 0 {
			t.Errorf("DeleteMessages(%q) = %v, %v", ids, got, err)
		}
	}
	if _, err := s.DeleteMessages("", []string{"a"}); err == nil {
		t.Fatal("empty chat JID accepted")
	}
	// Unknown chat (no chats row) is fine.
	mustSave(t, s, msg("norow@s.whatsapp.net", "x", 1, "x"))
	if got, err := s.DeleteMessages("norow@s.whatsapp.net", []string{"x"}); err != nil || len(got) != 1 {
		t.Fatalf("chat without row: %v %v", got, err)
	}
}

func TestDeleteMessagesTieOrder(t *testing.T) {
	s := newTestStore(t)
	const chat = "t@s.whatsapp.net"
	// Same second: arrival order (seq) decides the newest remaining.
	for _, id := range []string{"z", "y", "x"} {
		m := msg(chat, id, 50, id)
		mustSave(t, s, m)
		if err := s.TouchChat(chat, id, m.At, false); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.DeleteMessages(chat, []string{"x"}); err != nil {
		t.Fatal(err)
	}
	if id := lastID(t, s, chat); id != "y" {
		t.Fatalf("preview %q, want y (latest arrival)", id)
	}
}

func TestDeleteMessagesChunked(t *testing.T) {
	s := newTestStore(t)
	const chat = "big@g.us"
	const n = 1200
	ids := make([]string, 0, n+1)
	for i := range n {
		id := fmt.Sprintf("m%04d", i)
		m := msg(chat, id, int64(i+1), id)
		mustSave(t, s, m)
		if err := s.TouchChat(chat, id, m.At, false); err != nil {
			t.Fatal(err)
		}
		if i%2 == 1 || i == n-1 {
			ids = append(ids, id)
		}
	}
	ids = append(ids, "unknown")
	got, err := s.DeleteMessages(chat, ids)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != n/2 || got[0] != "m0001" || got[len(got)-1] != "m1199" {
		t.Fatalf("deleted %d (%v..)", len(got), got[:min(3, len(got))])
	}
	if c := count(t, s, `SELECT COUNT(*) FROM messages WHERE chat_jid = ?`, chat); c != n/2 {
		t.Fatalf("%d left, want %d", c, n/2)
	}
	if id := lastID(t, s, chat); id != "m1198" {
		t.Fatalf("preview %q, want m1198", id)
	}
}

func TestDeleteMessagesClosed(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, msg("c", "a", 1, "a"))
	_ = s.Close()
	if _, err := s.DeleteMessages("c", []string{"a"}); err == nil {
		t.Fatal("closed store deleted")
	}
}
