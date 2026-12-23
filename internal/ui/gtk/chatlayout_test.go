package gtkui

import (
	"math"
	"testing"
)

// rowFit: content that fits its row is drawn as it is; wider content is
// scaled by exactly the factor that makes it the row's width.
func TestRowFit(t *testing.T) {
	for _, tc := range []struct {
		cw, width int
		want      float64
	}{
		{300, 400, 1}, {400, 400, 1}, {0, 400, 1}, {-5, 400, 1}, {0, 0, 1},
		{420, 400, 400.0 / 420}, {416, 400, 400.0 / 416}, {612, 496, 496.0 / 612},
		{800, 400, 0.5},
		{400, 0, 1.0 / 400}, {400, -10, 1.0 / 400}, // a row without width yet: never zero
		{math.MaxInt32, 1, 1.0 / math.MaxInt32},
	} {
		got := rowFit(tc.cw, tc.width)
		if math.Abs(got-tc.want) > 1e-12 || got <= 0 || got > 1 {
			t.Errorf("rowFit(%d, %d) = %v, want %v", tc.cw, tc.width, got, tc.want)
		}
	}
}
