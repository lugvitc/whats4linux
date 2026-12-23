package backend

import (
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/view"
)

// An event or scheduled-call line writes its time of day like the rest of
// the app (view.Clock), in local time.
func TestEventTimeSharedClock(t *testing.T) {
	for _, c := range []struct {
		at   time.Time
		want string
	}{
		{time.Date(2026, 8, 5, 15, 53, 0, 0, time.Local), "Wed, Aug 5 · 3:53 pm"},
		{time.Date(2026, 8, 5, 0, 0, 0, 0, time.Local), "Wed, Aug 5 · 12:00 am"},
		{time.Date(2026, 8, 5, 12, 0, 0, 0, time.Local), "Wed, Aug 5 · 12:00 pm"},
		{time.Date(2027, 1, 1, 9, 5, 0, 0, time.Local), "Fri, Jan 1 · 9:05 am"},
		{time.Date(2025, 12, 31, 23, 59, 0, 0, time.Local), "Wed, Dec 31 · 11:59 pm"},
	} {
		got := eventTime(c.at)
		if got != c.want {
			t.Errorf("%v: %q, want %q", c.at, got, c.want)
		}
		if !strings.HasSuffix(got, " · "+view.Clock(c.at)) {
			t.Errorf("%q does not end in view.Clock (%q)", got, view.Clock(c.at))
		}
	}
	// A time given in another zone is shown in local time.
	utc := time.Date(2026, 8, 5, 15, 53, 0, 0, time.UTC)
	if got, want := eventTime(utc), eventTime(utc.Local()); got != want {
		t.Errorf("zone: %q, want %q", got, want)
	}
}
