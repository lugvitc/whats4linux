package gtkui

import (
	"math"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

// The bubble cap's breakpoint is in px of the unscaled UI: a window shows
// at 150% what a window two thirds as wide shows at 100%, so it switches
// to the wide fraction at 1536 px instead of 1024.
func TestBubbleFractionFollowsUIScale(t *testing.T) {
	const narrow, wide = 0.85, 0.65
	for _, tc := range []struct {
		w, percent int
		want       float64
	}{
		{1280, 100, wide}, {1023, 100, narrow}, {1024, 100, wide},
		{1280, 150, narrow}, {1535, 150, narrow}, {1536, 150, wide}, {1920, 150, wide},
		{853, 100, narrow},                                   // what 1280 px shows at 150%
		{1000, 80, wide}, {819, 80, narrow}, {820, 80, wide}, // 819.2 px is the breakpoint at 80%
		{1125, 110, narrow}, {1127, 110, wide},
		{0, 150, wide}, {-1, 150, wide}, // unknown window: wide
		{1280, 0, wide}, {1000, 0, narrow}, {1000, -50, narrow}, // unknown scale: 100%
		{1 << 30, 300, wide}, {1, 80, narrow}, {math.MaxInt32, 150, wide}, // no overflow
	} {
		if got := bubbleFractionAt(tc.w, tc.percent); got != tc.want {
			t.Errorf("bubbleFractionAt(%d, %d) = %v, want %v", tc.w, tc.percent, got, tc.want)
		}
	}
	// At every font size a window as wide as the scaled breakpoint is wide
	// and one a pixel narrower is narrow.
	for _, p := range model.FontScales {
		at := (1024*p + 99) / 100
		if bubbleFractionAt(at, p) != wide || bubbleFractionAt(at-1, p) != narrow {
			t.Errorf("%d%%: breakpoint not at %d px", p, at)
		}
	}
	if bubbleFractionAt(1024, 100) != bubbleFraction(1024) || bubbleFractionAt(1023, 100) != bubbleFraction(1023) {
		t.Error("bubbleFraction is not the 100% case")
	}
}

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
