package store

import (
	"errors"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
)

func TestRestoreText(t *testing.T) {
	s := newTestStore(t)
	m := msg("c@s.whatsapp.net", "1", 10, "a b")
	m.Entities = []model.Entity{{Type: textfmt.Bold, Offset: 2, Length: 1}}
	mustSave(t, s, m)
	if err := s.EditMessage(m.ChatID, "1", "new", nil); err != nil {
		t.Fatal(err)
	}
	if err := s.RestoreText(m.ChatID, "1", "a b", m.Entities, false); err != nil {
		t.Fatal(err)
	}
	got, err := s.Message(m.ChatID, "1")
	if err != nil || got.Text != "a b" || got.Edited || len(got.Entities) != 1 || got.Entities[0].Type != textfmt.Bold {
		t.Fatalf("restored %+v %v", got, err)
	}
	// Restoring an edited state keeps the flag.
	if err := s.RestoreText(m.ChatID, "1", "x", nil, true); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Message(m.ChatID, "1"); got.Text != "x" || !got.Edited || got.Entities != nil {
		t.Fatalf("restored edited %+v", got)
	}
	if err := s.RestoreText(m.ChatID, "nope", "x", nil, false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
	if err := s.RestoreText("", "1", "x", nil, false); err == nil {
		t.Fatal("empty chat accepted")
	}
	bad := []model.Entity{{Type: textfmt.Bold, Offset: 1, Length: 1}}
	if err := s.RestoreText(m.ChatID, "1", "é", bad, false); err == nil {
		t.Fatal("entity splitting a rune accepted")
	}
	// A revoked message stays revoked.
	if err := s.MarkDeleted(m.ChatID, "1"); err != nil {
		t.Fatal(err)
	}
	if err := s.RestoreText(m.ChatID, "1", "back", nil, false); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Message(m.ChatID, "1"); !got.Deleted || got.Text != "" {
		t.Fatalf("revoked restored %+v", got)
	}
}
