package store

import (
	"errors"
	"fmt"
	"reflect"
	"testing"
)

func TestReactions(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, msg("c", "1", 1, "x"))
	if got, err := s.Reactions("c", "1"); err != nil || len(got) != 0 {
		t.Fatalf("no reactions = %v, %v", got, err)
	}
	steps := []struct{ sender, emoji string }{
		{"a@s", "👍"}, {"b@s", "❤️"}, {"a@s", "😂"}, // a changes its reaction
		{"c@s", "👍"}, {"b@s", ""}, // b removes its reaction
		{"z@s", ""}, // removing a reaction that does not exist is fine
	}
	for _, st := range steps {
		if err := s.AddReaction("c", "1", st.sender, st.emoji); err != nil {
			t.Fatalf("AddReaction(%s,%q): %v", st.sender, st.emoji, err)
		}
	}
	got, err := s.Reactions("c", "1")
	want := []Reaction{{MessageID: "1", SenderJID: "a@s", Emoji: "😂"}, {MessageID: "1", SenderJID: "c@s", Emoji: "👍"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("Reactions = %+v, %v; want %+v", got, err, want)
	}
	// Reactions are per chat: same message ID elsewhere is separate.
	mustSave(t, s, msg("d", "1", 1, "x"))
	if got, _ := s.Reactions("d", "1"); len(got) != 0 {
		t.Fatalf("other chat reactions = %+v", got)
	}
}

func TestReactionErrors(t *testing.T) {
	s := newTestStore(t)
	if err := s.AddReaction("c", "nope", "a@s", "👍"); !errors.Is(err, ErrMessageNotFound) {
		t.Fatalf("missing message: %v", err)
	}
	// Removing from a missing message is a no-op.
	if err := s.AddReaction("c", "nope", "a@s", ""); err != nil {
		t.Fatalf("remove on missing message: %v", err)
	}
	for _, k := range [][3]string{{"", "1", "a"}, {"c", "", "a"}, {"c", "1", ""}} {
		if err := s.AddReaction(k[0], k[1], k[2], "👍"); err == nil || errors.Is(err, ErrNotFound) {
			t.Fatalf("AddReaction%v must fail validation: %v", k, err)
		}
	}
	mustSave(t, s, msg("c", "1", 1, "x"))
	mustExec(t, s, `DROP TABLE reactions`)
	if err := s.AddReaction("c", "1", "a@s", "👍"); err == nil {
		t.Fatal("AddReaction must fail")
	}
	if err := s.AddReaction("c", "1", "a@s", ""); err == nil {
		t.Fatal("remove must fail")
	}
	if _, err := s.Reactions("c", "1"); err == nil {
		t.Fatal("Reactions must fail")
	}
	if _, err := s.ReactionsFor("c", []string{"1"}); err == nil {
		t.Fatal("ReactionsFor must fail")
	}
}

func TestReactionsFor(t *testing.T) {
	s := newTestStore(t)
	ids := make([]string, 0, 1200)
	for i := range 1200 { // more than one bind chunk
		id := fmt.Sprintf("m%04d", i)
		ids = append(ids, id)
		mustSave(t, s, msg("c", id, int64(i), ""))
		if i%2 == 0 {
			if err := s.AddReaction("c", id, "a@s", "👍"); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := s.AddReaction("c", "m0000", "b@s", "🔥"); err != nil {
		t.Fatal(err)
	}
	got, err := s.ReactionsFor("c", ids)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 600 {
		t.Fatalf("messages with reactions = %d", len(got))
	}
	if r := got["m0000"]; len(r) != 2 || r[0].SenderJID != "a@s" || r[1].Emoji != "🔥" {
		t.Fatalf("m0000 = %+v", r)
	}
	if _, ok := got["m0001"]; ok {
		t.Fatal("m0001 has no reactions")
	}
	if got, err := s.ReactionsFor("c", nil); err != nil || len(got) != 0 {
		t.Fatalf("empty ids = %v, %v", got, err)
	}
}

func TestReactionsCascadeAndMerge(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, msg(lid, "1", 1, "x"))
	if err := s.AddReaction(lid, "1", "a@s", "👍"); err != nil {
		t.Fatal(err)
	}
	if err := s.MergeChat(lid, pn); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Reactions(pn, "1"); len(got) != 1 {
		t.Fatalf("reactions after merge = %+v", got)
	}
	mustExec(t, s, `DELETE FROM messages WHERE chat_jid = ?`, pn)
	if n := count(t, s, `SELECT COUNT(*) FROM reactions`); n != 0 {
		t.Fatalf("reactions after delete = %d", n)
	}
}
