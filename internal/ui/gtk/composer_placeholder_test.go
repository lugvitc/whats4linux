package gtkui

import "testing"

func TestPlaceholderSpan(t *testing.T) {
	cases := []struct {
		name               string
		caret, left, right float64
		minW, natW         int
		rtl                bool
		x, w               int
	}{
		{"fits", 48, 48, 300, 10, 61, false, 48, 61},
		{"cut at the line end", 48, 48, 100.7, 10, 61, false, 48, 52},
		{"never below the minimum", 48, 48, 50, 10, 61, false, 48, 10},
		{"caret rounded", 47.6, 47.6, 300, 10, 61, false, 48, 61},
		{"rtl: ends at the caret", 292, 48, 292, 10, 61, true, 231, 61},
		{"rtl: cut at the left end", 100, 48, 292, 10, 61, true, 48, 52},
		{"rtl: never below the minimum", 50, 48, 292, 10, 61, true, 40, 10},
		{"no room", 48, 48, 20, 0, 61, false, 48, 0},
	}
	for _, c := range cases {
		x, w := placeholderSpan(c.caret, c.left, c.right, c.minW, c.natW, c.rtl)
		if x != c.x || w != c.w {
			t.Errorf("%s: x %d w %d, want x %d w %d", c.name, x, w, c.x, c.w)
		}
	}
}
