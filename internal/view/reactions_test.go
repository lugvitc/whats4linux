package view

import (
	"reflect"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

func set(items ...model.Reaction) *model.ReactionSet { return &model.ReactionSet{Items: items} }

func TestGroupReactions(t *testing.T) {
	if GroupReactions(nil) != nil || GroupReactions(set()) != nil {
		t.Fatal("nil/empty")
	}
	g := GroupReactions(set(
		model.Reaction{SenderID: "a", Emoji: "👍"},
		model.Reaction{SenderID: "b", Emoji: "❤️"},
		model.Reaction{SenderID: "me", Emoji: "👍", FromMe: true},
		model.Reaction{SenderID: "x", Emoji: ""},
	))
	want := []ReactionGroup{
		{Emoji: "👍", Senders: []string{"a", "me"}, Mine: true},
		{Emoji: "❤️", Senders: []string{"b"}},
	}
	if !reflect.DeepEqual(g, want) {
		t.Fatalf("%+v", g)
	}
}

func TestPillLabel(t *testing.T) {
	got := PillLabel([]ReactionGroup{{Emoji: "👍", Senders: []string{"a"}}, {Emoji: "❤️", Senders: []string{"a", "b", "c"}}})
	if !reflect.DeepEqual(got, []string{"👍", "❤️ 3"}) {
		t.Fatalf("%q", got)
	}
	if len(PillLabel(nil)) != 0 {
		t.Fatal("nil")
	}
}

func TestMyReaction(t *testing.T) {
	if MyReaction(nil) != "" || MyReaction(set(model.Reaction{SenderID: "a", Emoji: "x"})) != "" {
		t.Fatal("none")
	}
	if MyReaction(set(model.Reaction{SenderID: "a", Emoji: "x"}, model.Reaction{SenderID: "me", Emoji: "🔥", FromMe: true})) != "🔥" {
		t.Fatal("mine")
	}
}

func clone(s *model.ReactionSet) *model.ReactionSet {
	if s == nil {
		return nil
	}
	return &model.ReactionSet{Items: append([]model.Reaction(nil), s.Items...)}
}

func TestApplyReactionIdempotent(t *testing.T) {
	base := set(model.Reaction{SenderID: "a", Emoji: "👍"}, model.Reaction{SenderID: "b", Emoji: "❤️"})
	orig := clone(base)

	// same emoji twice -> same pointer
	if got := ApplyReaction(base, "a", "👍", false); got != base {
		t.Fatal("same emoji must return same pointer")
	}
	// replace keeps position
	r := ApplyReaction(base, "a", "🔥", false)
	if r == base || r.Items[0].Emoji != "🔥" || r.Items[0].SenderID != "a" || len(r.Items) != 2 {
		t.Fatalf("replace: %+v", r)
	}
	// add
	r = ApplyReaction(base, "c", "😂", false)
	if len(r.Items) != 3 || r.Items[2].SenderID != "c" {
		t.Fatalf("add: %+v", r)
	}
	// remove
	r = ApplyReaction(base, "a", "", false)
	if len(r.Items) != 1 || r.Items[0].SenderID != "b" {
		t.Fatalf("remove: %+v", r)
	}
	// remove absent -> same pointer
	if got := ApplyReaction(base, "zz", "", false); got != base {
		t.Fatal("absent removal")
	}
	// remove last -> empty non-nil
	one := set(model.Reaction{SenderID: "a", Emoji: "👍"})
	if r := ApplyReaction(one, "a", "", false); r == nil || len(r.Items) != 0 {
		t.Fatalf("last: %+v", r)
	}
	// nil set
	if got := ApplyReaction(nil, "a", "", false); got != nil {
		t.Fatal("nil removal")
	}
	if r := ApplyReaction(nil, "a", "👍", false); r == nil || len(r.Items) != 1 {
		t.Fatal("nil add")
	}
	// empty sender, not mine -> unchanged
	if got := ApplyReaction(base, "", "👍", false); got != base {
		t.Fatal("empty sender")
	}
	if !reflect.DeepEqual(base, orig) {
		t.Fatalf("input mutated: %+v", base)
	}
}

func TestApplyReactionOwnRaces(t *testing.T) {
	// optimistic (own JID form A) -> echo (own JID form B) -> no double entry
	s := ApplyReaction(nil, "me-pn", "👍", true)
	s2 := ApplyReaction(s, "me-lid", "👍", true)
	if len(s2.Items) != 1 || s2.Items[0].SenderID != "me-lid" {
		t.Fatalf("echo with other JID form: %+v", s2)
	}
	if got := ApplyReaction(s2, "me-lid", "👍", true); got != s2 {
		t.Fatal("echo again must be a no-op")
	}
	// remove by tapping again, using any own JID form
	s3 := ApplyReaction(s2, "me-pn", "", true)
	if len(s3.Items) != 0 {
		t.Fatalf("removal: %+v", s3)
	}
	// same reaction from our phone after optimistic set
	s4 := ApplyReaction(ApplyReaction(nil, "me", "🔥", true), "me", "🔥", true)
	if len(s4.Items) != 1 {
		t.Fatal("phone duplicate")
	}
	// rollback: restoring the previous set is the caller's job; applying the old emoji works
	s5 := ApplyReaction(ApplyReaction(s4, "me", "😂", true), "me", "🔥", true)
	if len(s5.Items) != 1 || s5.Items[0].Emoji != "🔥" {
		t.Fatalf("rollback: %+v", s5)
	}
	// fromMe with empty sender id
	s6 := ApplyReaction(nil, "", "👍", true)
	if len(s6.Items) != 1 || !s6.Items[0].FromMe {
		t.Fatalf("%+v", s6)
	}
	// someone else with a colliding sender id is not touched by a non-mine update
	other := ApplyReaction(s4, "other", "🔥", false)
	if len(other.Items) != 2 {
		t.Fatalf("%+v", other)
	}
}

func TestApplyReactionDuplicatesCollapse(t *testing.T) {
	dup := set(model.Reaction{SenderID: "a", Emoji: "👍"}, model.Reaction{SenderID: "b", Emoji: "x"}, model.Reaction{SenderID: "a", Emoji: "👍"})
	r := ApplyReaction(dup, "a", "👍", false)
	if r == dup || len(r.Items) != 2 {
		t.Fatalf("%+v", r)
	}
	r = ApplyReaction(dup, "a", "", false)
	if len(r.Items) != 1 || r.Items[0].SenderID != "b" {
		t.Fatalf("%+v", r)
	}
	// flipping FromMe on an otherwise equal entry is a change
	if got := ApplyReaction(set(model.Reaction{SenderID: "a", Emoji: "👍"}), "a", "👍", true); len(got.Items) != 1 || !got.Items[0].FromMe {
		t.Fatalf("%+v", got)
	}
}

func TestToggleReaction(t *testing.T) {
	if ToggleReaction("👍", "👍") != "" || ToggleReaction("👍", "🔥") != "🔥" || ToggleReaction("", "🔥") != "🔥" || ToggleReaction("", "") != "" {
		t.Fatal("toggle")
	}
}
