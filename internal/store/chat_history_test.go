package store

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestWalkChat(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, msg("chat", "z", 1700000000, "first"))
	mustSave(t, s, msg("chat", "a", 1700000000, "second"))
	mustSave(t, s, msg("other", "a", 1700000000, "other"))
	mustSave(t, s, msg("chat", "gone", 1700000001, "removed"))
	if _, err := s.DeleteMessages("chat", []string{"gone"}); err != nil {
		t.Fatal(err)
	}
	var ids []string
	if err := s.WalkChat(context.Background(), "chat", func(m model.Message) error { ids = append(ids, m.ID); return nil }); err != nil || !slices.Equal(ids, []string{"z", "a"}) {
		t.Fatalf("%v %v", ids, err)
	}
	if err := s.WalkChat(context.Background(), "chat", func(model.Message) error { return context.Canceled }); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
