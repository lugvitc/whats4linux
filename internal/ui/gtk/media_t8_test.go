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
