package gtkui

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
)

// applySplices applies sps in order, each on the result of the previous
// ones, and counts the rows they remove and add.
func applySplices(t *testing.T, cur []string, sps []listSplice) (out []string, removed, added int) {
	t.Helper()
	out = slices.Clone(cur)
	for _, sp := range sps {
		if sp.empty() {
			t.Fatalf("empty splice in %+v", sps)
		}
		if sp.pos < 0 || sp.removed < 0 || sp.pos+sp.removed > len(out) {
			t.Fatalf("invalid splice %+v on %d rows", sp, len(out))
		}
		out = applySplice(out, sp)
		removed += sp.removed
		added += len(sp.added)
	}
	return out, removed, added
}

func numbered(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("c%d", i)
	}
	return out
}

func TestSmallSplices(t *testing.T) {
	long := numbered(900)
	moved := slices.Concat([]string{"c700"}, long[:700], long[701:])
	for _, tc := range []struct {
		name           string
		old, next      []string
		splices        int
		removed, added int
	}{
		{"nothing", nil, nil, 0, 0, 0},
		{"same order", []string{"a", "b"}, []string{"a", "b"}, 0, 0, 0},
		{"fill", nil, []string{"a", "b"}, 1, 0, 2},
		{"clear", []string{"a", "b"}, nil, 1, 2, 0},
		{"one chat moves up", []string{"a", "b", "c", "d"}, []string{"d", "a", "b", "c"}, 2, 1, 1},
		{"one chat moves down", []string{"a", "b", "c", "d"}, []string{"b", "c", "d", "a"}, 2, 1, 1},
		{"neighbours swap", []string{"a", "b"}, []string{"b", "a"}, 2, 1, 1},
		{"far move in a long list", long, moved, 2, 1, 1},
		{"two move up together", []string{"a", "b", "c", "d", "e"}, []string{"e", "c", "a", "b", "d"}, 3, 2, 2},
		{"new chat", []string{"a", "b"}, []string{"n", "a", "b"}, 1, 0, 1},
		{"chat gone", []string{"a", "b", "c"}, []string{"a", "c"}, 1, 1, 0},
		{"all others", []string{"a", "b"}, []string{"x", "y", "z"}, 1, 2, 3},
		{"replaced in place", []string{"a", "b", "c"}, []string{"a", "x", "c"}, 1, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sps := smallSplices(tc.old, tc.next)
			got, removed, added := applySplices(t, tc.old, sps)
			if !sameIDs(got, tc.next) {
				t.Fatalf("result %v, want %v (%+v)", got, tc.next, sps)
			}
			if len(sps) != tc.splices || removed != tc.removed || added != tc.added {
				t.Fatalf("%d splices, -%d +%d: %+v", len(sps), removed, added, sps)
			}
		})
	}
}

// Many scattered changes are cheaper as one replacement than one by one.
func TestSmallSplicesGivesUpOnManyChanges(t *testing.T) {
	old := numbered(4 * maxRowSplices)
	var every2nd []string
	for i := 0; i < len(old); i += 2 {
		every2nd = append(every2nd, old[i])
	}
	sps := smallSplices(old, every2nd)
	if len(sps) != 1 || sps[0].removed != len(old) || !sameIDs(sps[0].added, every2nd) {
		t.Fatalf("%d splices", len(sps))
	}
	// The added IDs are the caller's no longer: the shown list may change.
	every2nd[0] = "changed"
	if sps[0].added[0] == "changed" {
		t.Fatal("splice shares the caller's slice")
	}

	// Just as many changes as allowed stay separate.
	old = numbered(2*maxRowSplices + 1)
	next := slices.Clone(old)
	for i := range maxRowSplices {
		next[2*i+1] = fmt.Sprintf("n%d", i)
	}
	if sps := smallSplices(old, next); len(sps) != maxRowSplices {
		t.Fatalf("%d splices, want %d", len(sps), maxRowSplices)
	}
}

// A repeated ID (never expected: visible drops duplicates) must not break
// the list.
func TestSmallSplicesRepeatedIDs(t *testing.T) {
	for _, tc := range [][2][]string{
		{{"a", "b", "a"}, {"a", "a", "b"}},
		{{"a"}, {"a", "a", "a"}},
		{{"a", "a", "a"}, {"a"}},
	} {
		if got, _, _ := applySplices(t, tc[0], smallSplices(tc[0], tc[1])); !sameIDs(got, tc[1]) {
			t.Fatalf("%v → %v, got %v", tc[0], tc[1], got)
		}
	}
}

func TestSmallSplicesRandom(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for range 2000 {
		pool := numbered(1 + r.IntN(30))
		pick := func() []string {
			p := slices.Clone(pool)
			r.Shuffle(len(p), func(i, j int) { p[i], p[j] = p[j], p[i] })
			return p[:r.IntN(len(p)+1)]
		}
		old, next := pick(), pick()
		if r.IntN(2) == 0 { // a few moves instead of a shuffle
			next = slices.Clone(old)
			for range r.IntN(4) {
				if len(next) > 0 {
					i := r.IntN(len(next))
					id := next[i]
					next = slices.Insert(slices.Delete(next, i, i+1), r.IntN(len(next)), id)
				}
			}
		}
		if got, _, _ := applySplices(t, old, smallSplices(old, next)); !sameIDs(got, next) {
			t.Fatalf("%v → %v, got %v", old, next, got)
		}
	}
}
