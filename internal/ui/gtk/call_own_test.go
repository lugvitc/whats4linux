package gtkui

import (
	"slices"
	"strings"
	"testing"
)

func TestCallIDsWithSelf(t *testing.T) {
	split := func(s string) []string {
		var out []string
		for _, id := range strings.Split(s, "") {
			out = append(out, strings.Replace(id, "*", callSelfID, 1))
		}
		return out
	}
	for _, tc := range []struct{ prev, ids, want string }{
		{"", "", "*"},
		{"", "ab", "ab*"},
		{"ab", "ab", "ab*"},
		{"ab*", "abc", "ab*c"}, // those who stay keep their place
		{"a*b", "ab", "a*b"},
		{"a*b", "bc", "*bc"},
		{"*", "", "*"},
		{"*", "a", "*a"},
		{"abc*", "c", "c*"},
	} {
		ids := split(tc.ids)
		if got := callIDsWithSelf(split(tc.prev), ids); !slices.Equal(got, split(tc.want)) {
			t.Errorf("%q then %q: %v, want %q", tc.prev, tc.ids, got, tc.want)
		}
		if !slices.Equal(ids, split(tc.ids)) {
			t.Errorf("%q then %q: the IDs became %v", tc.prev, tc.ids, ids)
		}
	}
}

func TestCallOwnPlace(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		w, right, h, fw, fh, high int // right 0: no picture of theirs
		x, y, pw, ph              int
	}{
		{"over theirs", 300, 300, 169, 640, 480, 72, 300 - 96 - 6, 169 - 72 - 6, 96, 72},
		{"over theirs, which is narrower", 300, 280, 169, 640, 480, 72, 280 - 96 - 6, 169 - 72 - 6, 96, 72},
		{"beside theirs", 300, 198, 169, 640, 480, 72, 300 - 96 - 6, 169 - 72 - 6, 96, 72},
		{"just no room beside", 300, 199, 169, 640, 480, 72, 199 - 96 - 6, 169 - 72 - 6, 96, 72},
		{"alone", 300, 0, 72, 640, 480, 72, 204, 0, 96, 72},
		{"alone with less room", 300, 0, 40, 640, 480, 72, 300 - 53, 0, 53, 40},
		{"alone in a higher area", 300, 0, 80, 640, 480, 72, 204, 8, 96, 72},
		{"theirs is squeezed", 300, 214, 72, 640, 480, 72, 300 - 48 - 6, 72 - 36 - 6, 48, 36},
		{"at most half of theirs", 300, 300, 100, 640, 480, 72, 300 - 67 - 6, 100 - 50 - 6, 67, 50},
		{"at most a third as wide", 150, 150, 169, 640, 480, 72, 150 - 50 - 6, 169 - 38 - 6, 50, 38},
		{"portrait", 300, 300, 169, 480, 640, 72, 300 - 54 - 6, 169 - 72 - 6, 54, 72},
		{"no room", 300, 300, 20, 640, 480, 72, 0, 0, 0, 0},
		{"too narrow", 60, 60, 169, 640, 480, 72, 0, 0, 0, 0},
		{"nothing yet", 300, 300, 169, 0, 0, 72, 0, 0, 0, 0},
		{"no area", 0, 0, 0, 640, 480, 72, 0, 0, 0, 0},
	} {
		x, y, w, h := callOwnPlace(tc.w, tc.right, tc.h, tc.fw, tc.fh, tc.high, 6)
		if [4]int{x, y, w, h} != [4]int{tc.x, tc.y, tc.pw, tc.ph} {
			t.Errorf("%s: %d,%d %dx%d, want %d,%d %dx%d", tc.name, x, y, w, h, tc.x, tc.y, tc.pw, tc.ph)
		}
	}
}
