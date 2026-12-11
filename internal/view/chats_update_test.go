package view

import (
	"reflect"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

func chatByID(t *testing.T, cs []model.Chat, id string) model.Chat {
	t.Helper()
	for _, c := range cs {
		if c.ID == id {
			return c
		}
	}
	t.Fatalf("chat %q missing from %v", id, cids(cs))
	return model.Chat{}
}

func updateFixture() []model.Chat {
	return SortChats([]model.Chat{
		{ID: "p", Name: "Pinned", Pinned: true, PinnedAt: at(1), LastAt: at(1)},
		{ID: "a", Name: "Alice", LastAt: at(5)},
		{ID: "b", Name: "Bob", LastAt: at(4)},
		{ID: "c", Name: "Carol", LastAt: at(3)},
		{ID: "x", Name: "Old archive", Archived: true, LastAt: at(2)},
	})
}

func TestApplyChatUpdate(t *testing.T) {
	in := updateFixture()
	orig := append([]model.Chat(nil), in...)

	t.Run("pin moves to top", func(t *testing.T) {
		c := chatByID(t, in, "c")
		c.Pinned, c.PinnedAt = true, at(9)
		got := ApplyChatUpdate(in, c)
		// Pinned block is ordered by last activity like the React list.
		if want := []string{"c", "p", "a", "b", "x"}; !reflect.DeepEqual(cids(got), want) {
			t.Fatalf("got %v want %v", cids(got), want)
		}
	})
	t.Run("unpin falls back by time", func(t *testing.T) {
		c := chatByID(t, in, "p")
		c.Pinned, c.PinnedAt = false, time.Time{}
		got := ApplyChatUpdate(in, c)
		if want := []string{"a", "b", "c", "x", "p"}; !reflect.DeepEqual(cids(got), want) {
			t.Fatalf("got %v want %v", cids(got), want)
		}
	})
	t.Run("archive hides from main list and shows in archived list", func(t *testing.T) {
		c := chatByID(t, in, "a")
		c.Archived = true
		got := ApplyChatUpdate(in, c)
		if want := []string{"p", "b", "c"}; !reflect.DeepEqual(cids(MainChats(got)), want) {
			t.Fatalf("main %v want %v", cids(MainChats(got)), want)
		}
		if want := []string{"a", "x"}; !reflect.DeepEqual(cids(ArchivedChats(got)), want) {
			t.Fatalf("archived %v want %v", cids(ArchivedChats(got)), want)
		}
		if n := ArchivedCount(got); n != 2 {
			t.Fatalf("archived count %d", n)
		}
	})
	t.Run("unarchive returns to main list", func(t *testing.T) {
		c := chatByID(t, in, "x")
		c.Archived = false
		got := ApplyChatUpdate(in, c)
		if ArchivedCount(got) != 0 || len(MainChats(got)) != 5 {
			t.Fatalf("got %v", cids(got))
		}
	})
	t.Run("mute flag", func(t *testing.T) {
		c := chatByID(t, in, "b")
		c.Muted, c.MutedUntil = true, at(20)
		got := chatByID(t, ApplyChatUpdate(in, c), "b")
		if !got.Muted || !got.MutedUntil.Equal(at(20)) {
			t.Fatalf("mute not applied: %+v", got)
		}
	})
	t.Run("name change", func(t *testing.T) {
		c := chatByID(t, in, "b")
		c.Name = "Robert 🎸"
		got := ApplyChatUpdate(in, c)
		if chatByID(t, got, "b").Name != "Robert 🎸" {
			t.Fatal("name not applied")
		}
		if !reflect.DeepEqual(cids(got), cids(in)) {
			t.Fatalf("order changed: %v", cids(got))
		}
	})
	t.Run("unread", func(t *testing.T) {
		c := chatByID(t, in, "c")
		c.Unread = 12
		if got := chatByID(t, ApplyChatUpdate(in, c), "c"); got.Unread != 12 {
			t.Fatalf("unread %d", got.Unread)
		}
	})
	t.Run("newer message moves chat", func(t *testing.T) {
		c := chatByID(t, in, "c")
		c.LastAt, c.LastMessage = at(10), "hi"
		got := ApplyChatUpdate(in, c)
		if want := []string{"p", "c", "a", "b", "x"}; !reflect.DeepEqual(cids(got), want) {
			t.Fatalf("got %v want %v", cids(got), want)
		}
	})
	t.Run("unknown chat is added", func(t *testing.T) {
		got := ApplyChatUpdate(in, model.Chat{ID: "n", Name: "New", LastAt: at(7)})
		if want := []string{"p", "n", "a", "b", "c", "x"}; !reflect.DeepEqual(cids(got), want) {
			t.Fatalf("got %v want %v", cids(got), want)
		}
	})
	t.Run("empty ID is ignored", func(t *testing.T) {
		got := ApplyChatUpdate(in, model.Chat{Name: "ghost"})
		if !reflect.DeepEqual(cids(got), cids(in)) {
			t.Fatalf("got %v", cids(got))
		}
	})
	t.Run("duplicates collapse to one entry", func(t *testing.T) {
		dup := append(append([]model.Chat(nil), in...), model.Chat{ID: "a", Name: "Alice again"})
		got := ApplyChatUpdate(dup, model.Chat{ID: "a", Name: "Alice 2", LastAt: at(5)})
		n := 0
		for _, c := range got {
			if c.ID == "a" {
				n++
				if c.Name != "Alice 2" {
					t.Errorf("name %q", c.Name)
				}
			}
		}
		if n != 1 {
			t.Fatalf("a appears %d times", n)
		}
	})
	t.Run("nil list", func(t *testing.T) {
		got := ApplyChatUpdate(nil, model.Chat{ID: "a"})
		if len(got) != 1 || got[0].ID != "a" {
			t.Fatalf("got %v", cids(got))
		}
		if g := ApplyChatUpdate(nil, model.Chat{}); g == nil || len(g) != 0 {
			t.Fatal("nil + empty -> empty non-nil")
		}
	})
	if !reflect.DeepEqual(in, orig) {
		t.Fatal("input mutated")
	}
}

func TestArchivedListSort(t *testing.T) {
	in := []model.Chat{
		{ID: "m1", LastAt: at(9)},
		{ID: "a-old", Archived: true, LastAt: at(1)},
		{ID: "a-new", Archived: true, LastAt: at(8)},
		{ID: "a-pin", Archived: true, Pinned: true, LastAt: at(0)},
		{ID: "a-tie1", Archived: true, LastAt: at(4)},
		{ID: "a-tie2", Archived: true, LastAt: at(4)},
		{ID: "m2", Pinned: true, LastAt: at(2)},
	}
	orig := append([]model.Chat(nil), in...)
	got := ArchivedChats(in)
	if want := []string{"a-pin", "a-new", "a-tie1", "a-tie2", "a-old"}; !reflect.DeepEqual(cids(got), want) {
		t.Fatalf("archived %v want %v", cids(got), want)
	}
	if want := []string{"m2", "m1"}; !reflect.DeepEqual(cids(MainChats(in)), want) {
		t.Fatalf("main %v want %v", cids(MainChats(in)), want)
	}
	if !reflect.DeepEqual(in, orig) {
		t.Fatal("input mutated")
	}
	if g := ArchivedChats(nil); g == nil || len(g) != 0 {
		t.Error("nil -> empty non-nil")
	}
	if g := MainChats(nil); g == nil || len(g) != 0 {
		t.Error("nil -> empty non-nil")
	}
	if ArchivedCount(nil) != 0 {
		t.Error("nil count")
	}
}

func TestApplyPinned(t *testing.T) {
	in := updateFixture()
	got := ApplyPinned(in, "b", true, at(12))
	if want := []string{"b", "p", "a", "c", "x"}; !reflect.DeepEqual(cids(got), want) {
		t.Fatalf("got %v want %v", cids(got), want)
	}
	if b := chatByID(t, got, "b"); !b.Pinned || !b.PinnedAt.Equal(at(12)) {
		t.Fatalf("pin fields %+v", b)
	}
	got = ApplyPinned(got, "b", false, at(13))
	if b := chatByID(t, got, "b"); b.Pinned || !b.PinnedAt.IsZero() {
		t.Fatalf("unpin fields %+v", b)
	}
	if !reflect.DeepEqual(cids(got), cids(in)) {
		t.Fatalf("order after unpin %v", cids(got))
	}
	if g := ApplyPinned(in, "nope", true, at(1)); !reflect.DeepEqual(cids(g), cids(in)) {
		t.Fatal("unknown chat changed order")
	}
}

func TestApplyArchived(t *testing.T) {
	in := updateFixture()
	got := ApplyArchived(in, "a", true)
	if !chatByID(t, got, "a").Archived || chatByID(t, in, "a").Archived {
		t.Fatal("archive flag / input mutated")
	}
	if ArchivedCount(got) != 2 {
		t.Fatalf("count %d", ArchivedCount(got))
	}
	got = ApplyArchived(got, "a", false)
	if chatByID(t, got, "a").Archived {
		t.Fatal("unarchive")
	}
}

func TestApplyMuteUntil(t *testing.T) {
	in := updateFixture()
	got := ApplyMuteUntil(in, "a", true, at(20))
	if a := chatByID(t, got, "a"); !a.Muted || !a.MutedUntil.Equal(at(20)) {
		t.Fatalf("%+v", a)
	}
	got = ApplyMuteUntil(got, "a", false, at(20))
	if a := chatByID(t, got, "a"); a.Muted || !a.MutedUntil.IsZero() {
		t.Fatalf("unmute must clear MutedUntil: %+v", a)
	}
	// ApplyMuted (event path) also clears a timed mute end on unmute.
	got = ApplyMuted(ApplyMuteUntil(in, "a", true, at(20)), "a", false)
	if a := chatByID(t, got, "a"); a.Muted || !a.MutedUntil.IsZero() {
		t.Fatalf("ApplyMuted unmute: %+v", a)
	}
}

func TestIsMuted(t *testing.T) {
	now := at(10)
	cases := []struct {
		name string
		c    model.Chat
		want bool
	}{
		{"not muted", model.Chat{}, false},
		{"forever", model.Chat{Muted: true}, true},
		{"until future", model.Chat{Muted: true, MutedUntil: at(11)}, true},
		{"until past", model.Chat{Muted: true, MutedUntil: at(9)}, false},
		{"until now", model.Chat{Muted: true, MutedUntil: now}, false},
		{"stale until without flag", model.Chat{MutedUntil: at(11)}, false},
	}
	for _, tc := range cases {
		if got := IsMuted(tc.c, now); got != tc.want {
			t.Errorf("%s: got %v", tc.name, got)
		}
	}
}

func TestMuteOptions(t *testing.T) {
	opts := MuteOptions()
	if len(opts) != 3 {
		t.Fatalf("options %v", opts)
	}
	want := []struct {
		label string
		d     time.Duration
		name  string
	}{
		{"8 hours", 8 * time.Hour, "mute-8h"},
		{"1 week", 7 * 24 * time.Hour, "mute-1w"},
		{"Always", 0, "mute-always"},
	}
	for i, o := range opts {
		if o.Label() != want[i].label || o.Duration() != want[i].d || o.Action() != want[i].name {
			t.Errorf("option %d = %q %v %q", i, o.Label(), o.Duration(), o.Action())
		}
	}
	if MuteOption(99).Label() != "" || MuteOption(-1).Duration() != 0 || MuteOption(99).Action() != "" {
		t.Error("unknown option must be zero")
	}
	now := at(1)
	if got := Mute8Hours.Until(now); !got.Equal(now.Add(8 * time.Hour)) {
		t.Errorf("until %v", got)
	}
	if got := MuteAlways.Until(now); !got.IsZero() {
		t.Errorf("always until %v", got)
	}
}
