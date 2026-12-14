package gtkui

import (
	"testing"

	"github.com/lugvitc/whats4linux/internal/view"
)

func TestBusyLabel(t *testing.T) {
	for _, tc := range []struct {
		ov       view.MediaOverlay
		progress int
		want     string
	}{
		{view.OverlayProgress, 40, "Cancel download, 40 %"},
		{view.OverlaySpinner, 0, "Cancel download"},
		{view.OverlayDownload, 0, ""},
		{view.OverlayRetry, 0, ""},
		{view.OverlayExpired, 0, ""},
		{view.OverlayNone, 0, ""},
	} {
		if got := busyLabel(tc.ov, tc.progress); got != tc.want {
			t.Errorf("busyLabel(%v, %d) = %q", tc.ov, tc.progress, got)
		}
	}
}

func TestRectsIntersect(t *testing.T) {
	for _, tc := range []struct {
		a, b [4]float64
		want bool
	}{
		{[4]float64{0, 0, 10, 10}, [4]float64{5, 5, 10, 10}, true},
		{[4]float64{0, 0, 10, 10}, [4]float64{10, 0, 10, 10}, false}, // touching edge
		{[4]float64{0, -20, 10, 10}, [4]float64{0, 0, 100, 100}, false},
		{[4]float64{0, -5, 10, 10}, [4]float64{0, 0, 100, 100}, true}, // partly above
		{[4]float64{0, 95, 10, 10}, [4]float64{0, 0, 100, 100}, true}, // partly below
		{[4]float64{0, 0, 0, 10}, [4]float64{0, 0, 100, 100}, false},  // empty
		{[4]float64{0, 0, 10, 10}, [4]float64{0, 0, 100, -1}, false},
	} {
		a, b := tc.a, tc.b
		if got := rectsIntersect(a[0], a[1], a[2], a[3], b[0], b[1], b[2], b[3]); got != tc.want {
			t.Errorf("rectsIntersect(%v, %v) = %v", a, b, got)
		}
	}
}
