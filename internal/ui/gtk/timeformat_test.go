package gtkui

import (
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/view"
)

// The calls list writes the time of day and the date like every other
// list (view.Clock, view.Date), and keeps its relative words. (The form
// of the time of day itself is pinned in the view package; here it is
// whatever view.Clock gives, so switching view.TwentyFourHourClock needs
// no change.)
func TestCallStampSharedForms(t *testing.T) {
	z := time.FixedZone("X", 3*3600)
	now := time.Date(2026, 8, 12, 18, 0, 0, 0, z) // Wednesday
	const clock = "(time of day)"
	cases := []struct {
		name string
		at   time.Time
		want string
	}{
		{"this afternoon", time.Date(2026, 8, 12, 16, 1, 0, 0, z), clock},
		{"midnight today", time.Date(2026, 8, 12, 0, 0, 0, 0, z), clock},
		{"noon today", time.Date(2026, 8, 12, 12, 0, 0, 0, z), clock},
		{"single-digit morning", time.Date(2026, 8, 12, 9, 5, 0, 0, z), clock},
		{"last minute of yesterday", time.Date(2026, 8, 11, 23, 59, 0, 0, z), "Yesterday"},
		{"first minute of yesterday", time.Date(2026, 8, 11, 0, 0, 0, 0, z), "Yesterday"},
		{"two days ago", time.Date(2026, 8, 10, 23, 59, 0, 0, z), "Monday"},
		{"six days ago", time.Date(2026, 8, 6, 0, 0, 0, 0, z), "Thursday"},
		{"seven days ago is a date, unpadded", time.Date(2026, 8, 5, 23, 59, 0, 0, z), "5/8/2026"},
		{"last year", time.Date(2025, 12, 31, 10, 0, 0, 0, z), "31/12/2025"},
		{"far past", time.Date(1970, 1, 1, 0, 0, 0, 0, z), "1/1/1970"},
		{"later today (clock skew)", time.Date(2026, 8, 12, 23, 30, 0, 0, z), clock},
	}
	for _, c := range cases {
		want := c.want
		if want == clock {
			want = view.Clock(c.at)
		}
		if got := callStamp(c.at, now); got != want || got == "" {
			t.Errorf("%s: %q, want %q", c.name, got, want)
		}
	}
	// The same call reads the same as a chat-list row of that moment.
	for _, at := range []time.Time{cases[0].at, cases[8].at, cases[9].at} {
		if a, b := callStamp(at, now), view.ChatTimeLabel(at, now); a != b {
			t.Errorf("calls %q, chat list %q", a, b)
		}
	}
	// Year boundary: 1 January, a call from 31 December is "Yesterday".
	ny := time.Date(2027, 1, 1, 0, 10, 0, 0, z)
	if got := callStamp(time.Date(2026, 12, 31, 23, 50, 0, 0, z), ny); got != "Yesterday" {
		t.Errorf("year boundary: %q", got)
	}
	// A 23-hour day (Berlin, 29 March 2026) does not move "Yesterday".
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip("no tzdata")
	}
	n := time.Date(2026, 3, 30, 0, 30, 0, 0, berlin)
	if got := callStamp(time.Date(2026, 3, 29, 0, 10, 0, 0, berlin), n); got != "Yesterday" {
		t.Errorf("dst yesterday: %q", got)
	}
	if got := callStamp(time.Date(2026, 3, 28, 23, 50, 0, 0, berlin), n); got != "Saturday" {
		t.Errorf("dst two days ago: %q", got)
	}
}

func TestPollEndSharedForms(t *testing.T) {
	now := time.Date(2026, 8, 5, 10, 0, 0, 0, time.Local)
	for _, c := range []struct {
		end  time.Time
		date string
	}{
		{time.Date(2026, 8, 5, 15, 53, 0, 0, time.Local), "5/8/2026"},
		{time.Date(2026, 8, 6, 0, 0, 0, 0, time.Local), "6/8/2026"},
		{time.Date(2026, 8, 6, 12, 0, 0, 0, time.Local), "6/8/2026"},
		{time.Date(2027, 1, 1, 9, 5, 0, 0, time.Local), "1/1/2027"},
	} {
		if got, want := pollEndStatus(c.end, now), "Ends on "+c.date+", "+view.Clock(c.end); got != want || view.Date(c.end) != c.date {
			t.Errorf("%v: %q, want %q", c.end, got, want)
		}
	}
}
