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
	if ok, err := s.RestoreText(m.ChatID, "1", "new", "a b", m.Entities, false); err != nil || !ok {
		t.Fatalf("restore = %v, %v", ok, err)
	}
	got, err := s.Message(m.ChatID, "1")
	if err != nil || got.Text != "a b" || got.Edited || len(got.Entities) != 1 || got.Entities[0].Type != textfmt.Bold {
		t.Fatalf("restored %+v %v", got, err)
	}
	// Restoring an edited state keeps the flag.
	if ok, err := s.RestoreText(m.ChatID, "1", "a b", "x", nil, true); err != nil || !ok {
		t.Fatalf("restore edited = %v, %v", ok, err)
	}
	if got, _ := s.Message(m.ChatID, "1"); got.Text != "x" || !got.Edited || got.Entities != nil {
		t.Fatalf("restored edited %+v", got)
	}
	if _, err := s.RestoreText(m.ChatID, "nope", "x", "x", nil, false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
	if _, err := s.RestoreText("", "1", "x", "x", nil, false); err == nil {
		t.Fatal("empty chat accepted")
	}
	bad := []model.Entity{{Type: textfmt.Bold, Offset: 1, Length: 1}}
	if _, err := s.RestoreText(m.ChatID, "1", "x", "é", bad, false); err == nil {
		t.Fatal("entity splitting a rune accepted")
	}
	// A revoked message stays revoked.
	if err := s.MarkDeleted(m.ChatID, "1"); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.RestoreText(m.ChatID, "1", "", "back", nil, false); err != nil || ok {
		t.Fatalf("restore revoked = %v, %v", ok, err)
	}
	if got, _ := s.Message(m.ChatID, "1"); !got.Deleted || got.Text != "" {
		t.Fatalf("revoked restored %+v", got)
	}
}

// An edit that arrived (from the phone) after the optimistic one is not
// overwritten by the revert of the failed send.
func TestRestoreTextOnlyOverOptimisticText(t *testing.T) {
	s := newTestStore(t)
	m := msg("c@s.whatsapp.net", "1", 10, "orig")
	mustSave(t, s, m)
	if err := s.EditMessage(m.ChatID, "1", "optimistic", nil); err != nil {
		t.Fatal(err)
	}
	phone := []model.Entity{{Type: textfmt.Italic, Offset: 0, Length: 5}}
	if err := s.EditMessage(m.ChatID, "1", "phone", phone); err != nil {
		t.Fatal(err)
	}
	ok, err := s.RestoreText(m.ChatID, "1", "optimistic", "orig", nil, false)
	if err != nil || ok {
		t.Fatalf("restore over a newer edit = %v, %v", ok, err)
	}
	got, _ := s.Message(m.ChatID, "1")
	if got.Text != "phone" || !got.Edited || len(got.Entities) != 1 || got.Entities[0].Type != textfmt.Italic {
		t.Fatalf("newer edit overwritten %+v", got)
	}
	// Same text with other entities still counts as the optimistic text.
	if ok, err := s.RestoreText(m.ChatID, "1", "phone", "orig", nil, false); err != nil || !ok {
		t.Fatalf("restore = %v, %v", ok, err)
	}
	if got, _ := s.Message(m.ChatID, "1"); got.Text != "orig" || got.Edited || got.Entities != nil {
		t.Fatalf("restored %+v", got)
	}
}

func TestRestoreTextClosedStore(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, msg("c@s.whatsapp.net", "1", 10, "x"))
	_ = s.Close()
	if ok, err := s.RestoreText("c@s.whatsapp.net", "1", "x", "y", nil, false); err == nil || ok {
		t.Fatalf("closed store: %v %v", ok, err)
	}
}
