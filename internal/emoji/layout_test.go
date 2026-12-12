package emoji

import (
	"slices"
	"testing"
)

func testGroups() []Group {
	return []Group{
		{Category: Recent, Emojis: []Emoji{mustLookupNoT("❤️"), mustLookupNoT("👍")}},
		{Category: AnimalsNature},
		{Category: SmileysPeople, Emojis: ByCategory(SmileysPeople)[:20]},
		{Category: Flags, Emojis: ByCategory(Flags)[:9]},
	}
}

func mustLookupNoT(s string) Emoji {
	e, ok := Lookup(s)
	if !ok {
		panic(s)
	}
	return e
}

func TestLayout(t *testing.T) {
	gs := testGroups()
	for _, cols := range []int{1, 9, 40} {
		rows := Layout(gs, cols, ToneNone)
		ceil := func(n int) int { return (n + cols - 1) / cols }
		want := 3 + ceil(2) + ceil(20) + ceil(9)
		if len(rows) != want {
			t.Fatalf("cols %d: %d rows, want %d", cols, len(rows), want)
		}
		total := 0
		for _, r := range rows {
			switch r.Kind {
			case RowLabel:
				if r.Emojis != nil {
					t.Fatal("label row with emojis")
				}
			case RowEmojis:
				if len(r.Emojis) == 0 || len(r.Emojis) > cols {
					t.Fatalf("cols %d: row of %d", cols, len(r.Emojis))
				}
				total += len(r.Emojis)
			}
			if r.Category == AnimalsNature {
				t.Fatal("empty group not omitted")
			}
		}
		if total != 31 {
			t.Fatalf("cols %d: %d emojis", cols, total)
		}
	}
	for _, cols := range []int{0, -5} {
		if !slices.EqualFunc(Layout(gs, cols, ToneNone), Layout(gs, 1, ToneNone), rowEq) {
			t.Fatalf("cols %d must behave like 1", cols)
		}
	}
	if Layout(nil, 9, ToneNone) == nil || len(Layout(nil, 9, ToneNone)) != 0 {
		t.Fatal("nil groups")
	}

	// Tone applies only to toneable emojis.
	rows := Layout(gs, 9, ToneMedium)
	if rows[0].Kind != RowLabel || rows[0].Category != Recent {
		t.Fatalf("first row %+v", rows[0])
	}
	if got := rows[1].Emojis; !slices.Equal(got, []string{"❤️", "👍🏽"}) {
		t.Fatalf("toned recents %q", got)
	}
}

func rowEq(a, b LayoutRow) bool {
	return a.Kind == b.Kind && a.Category == b.Category && slices.Equal(a.Emojis, b.Emojis)
}

func TestCategoryRowAt(t *testing.T) {
	rows := Layout(testGroups(), 9, ToneNone)
	// Recent label 0, 1 row; Smileys label 2, 3 rows (3..5); Flags label 6, row 7.
	for c, want := range map[Category]int{Recent: 0, SmileysPeople: 2, Flags: 6, AnimalsNature: -1, Objects: -1} {
		if got := CategoryRow(rows, c); got != want {
			t.Errorf("CategoryRow(%d) = %d, want %d", c, got, want)
		}
	}
	for row, want := range map[int]Category{-10: Recent, -1: Recent, 0: Recent, 1: Recent, 2: SmileysPeople,
		5: SmileysPeople, 6: Flags, 7: Flags, 8: Flags, 1000: Flags} {
		if got := CategoryAt(rows, row); got != want {
			t.Errorf("CategoryAt(%d) = %d, want %d", row, got, want)
		}
	}
	if CategoryAt(nil, 3) != Recent || CategoryRow(nil, Flags) != -1 {
		t.Fatal("empty rows")
	}
}

func TestGroups(t *testing.T) {
	gs := Groups(State{})
	if len(gs) != 8 || gs[0].Category != SmileysPeople || gs[7].Category != Flags {
		t.Fatalf("groups without recents: %d", len(gs))
	}
	gs = Groups(State{Recents: []string{"👍", "bogus", "❤", ""}})
	if gs[0].Category != Recent || !slices.Equal(chars(gs[0].Emojis), []string{"👍", "❤️"}) {
		t.Fatalf("recent group %v", chars(gs[0].Emojis))
	}
	if len(gs) != 9 {
		t.Fatalf("%d groups", len(gs))
	}
	for i := 1; i < len(gs); i++ {
		if gs[i].Category != Category(i) {
			t.Fatalf("group %d is %d", i, gs[i].Category)
		}
	}
	if Groups(State{Recents: []string{"x"}})[0].Category != SmileysPeople {
		t.Fatal("all-unknown recents must omit the Recent group")
	}
}

func TestSearchGroups(t *testing.T) {
	gs := SearchGroups("heart")
	if len(gs) < 2 {
		t.Fatalf("heart: %d groups", len(gs))
	}
	total := 0
	for i, g := range gs {
		if i > 0 && g.Category <= gs[i-1].Category {
			t.Fatal("groups not in category order")
		}
		for _, e := range g.Emojis {
			if e.Category != g.Category {
				t.Fatalf("%q in group %d", e.Char, g.Category)
			}
		}
		total += len(g.Emojis)
	}
	if total != len(Search("heart", 0)) {
		t.Fatal("grouped count differs from Search")
	}
	// Ranking is kept within a group.
	smileys := gs[0]
	if smileys.Category != SmileysPeople {
		t.Fatalf("first group %d", smileys.Category)
	}
	if SearchGroups("") != nil || SearchGroups("zzqqxxj") != nil || SearchGroups("\xff") != nil {
		t.Fatal("no-match queries must return nil")
	}
	if g := SearchGroups("thumbs"); g[0].Emojis[0].Char != "👍" {
		t.Fatal("ranking lost")
	}
}
