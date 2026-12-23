package gtkui

import (
	"math"
	"testing"
)

func TestClampWidth(t *testing.T) {
	for _, c := range []struct {
		name                         string
		width, limit, childMin, want int
	}{
		{"room below the limit", 500, 864, 100, 500},
		{"exactly the limit", 864, 864, 100, 864},
		{"one over the limit", 865, 864, 100, 864},
		{"a very wide window", 5000, 864, 100, 864},
		{"no limit", 5000, 0, 100, 5000},
		{"negative limit is no limit", 5000, -5, 100, 5000},
		{"never under the child's minimum", 50, 864, 100, 100},
		{"a minimum above the limit wins", 2000, 864, 900, 900},
		{"nothing to show", 0, 864, 0, 0},
		{"negative width", -1, 864, 0, 0},
		{"largest width", math.MaxInt32, 864, 0, 864},
		{"largest everything", math.MaxInt32, math.MaxInt32, math.MaxInt32, math.MaxInt32},
	} {
		if got := clampWidth(c.width, c.limit, c.childMin); got != c.want {
			t.Errorf("%s: clampWidth(%d, %d, %d) = %d, want %d", c.name, c.width, c.limit, c.childMin, got, c.want)
		}
	}
}

func TestReflowRowWidth(t *testing.T) {
	for _, c := range []struct {
		name                 string
		n, colMin, gap, want int
	}{
		{"three columns", 3, 100, 12, 3 * (100 + 24 + 1)},
		{"one column still counts its share", 1, 100, 12, 125},
		{"no gap", 3, 100, 0, 303},
		{"no columns", 0, 100, 12, 0},
		{"negative count", -2, 100, 12, 0},
		{"negative sizes count as none", 3, -5, -1, 3},
		{"saturates instead of overflowing", 8, math.MaxInt32, math.MaxInt32, math.MaxInt32},
	} {
		if got := reflowRowWidth(c.n, c.colMin, c.gap); got != c.want {
			t.Errorf("%s: reflowRowWidth(%d, %d, %d) = %d, want %d", c.name, c.n, c.colMin, c.gap, got, c.want)
		}
	}
}

func TestReflowInRow(t *testing.T) {
	for _, c := range []struct {
		name                  string
		width, n, colMin, gap int
		want                  bool
	}{
		{"exactly enough", 375, 3, 100, 12, true},
		{"one px short", 374, 3, 100, 12, false},
		{"plenty", 4000, 3, 100, 12, true},
		{"nothing", 0, 3, 100, 12, false},
		{"width not known: the natural layout", -1, 3, 100, 12, true},
		{"no columns", 4000, 0, 100, 12, false},
		{"columns too wide for any window", math.MaxInt32 - 1, 8, math.MaxInt32, 12, false},
	} {
		if got := reflowInRow(c.width, c.n, c.colMin, c.gap); got != c.want {
			t.Errorf("%s: reflowInRow(%d, %d, %d, %d) = %v", c.name, c.width, c.n, c.colMin, c.gap, got)
		}
	}
}

func TestReflowSlot(t *testing.T) {
	for _, c := range []struct {
		name             string
		width, n, i, gap int
		wantX, wantW     int
	}{
		// Thirds of 600 px; a 1 px divider starts every share but the first.
		{"first", 600, 3, 0, 12, 0, 188},
		{"middle", 600, 3, 1, 12, 213, 175},
		{"last", 600, 3, 2, 12, 413, 187},
		{"a single column takes it all", 600, 1, 0, 12, 0, 600},
		{"no gap", 600, 3, 1, 0, 201, 199},
		{"too narrow: no negative width", 10, 3, 1, 12, 16, 0},
		{"column out of range", 600, 3, 3, 12, 0, 0},
		{"negative column", 600, 3, -1, 12, 0, 0},
		{"no columns", 600, 0, 0, 12, 0, 0},
		{"widest window", math.MaxInt32, 2, 1, 0, math.MaxInt32/2 + 1, math.MaxInt32 - math.MaxInt32/2 - 1},
	} {
		if x, w := reflowSlot(c.width, c.n, c.i, c.gap); x != c.wantX || w != c.wantW {
			t.Errorf("%s: reflowSlot(%d, %d, %d, %d) = %d, %d, want %d, %d", c.name, c.width, c.n, c.i, c.gap, x, w, c.wantX, c.wantW)
		}
	}
	// The slots of a row never overlap and stay inside it.
	for _, width := range []int{375, 376, 377, 1000, 1001} {
		end := 0
		for i := range 3 {
			x, w := reflowSlot(width, 3, i, 12)
			if x < end || x+w > width {
				t.Errorf("width %d: column %d at %d..%d overlaps the one before (ends at %d) or leaves the row", width, i, x, x+w, end)
			}
			end = x + w
		}
	}
}
