package view

import (
	"testing"
	"time"
)

func mustLoc(t *testing.T, name string) *time.Location {
	t.Helper()
	l, err := time.LoadLocation(name)
	if err != nil {
		t.Skipf("tzdata unavailable: %v", err)
	}
	return l
}

func TestChatTimeLabel(t *testing.T) {
	utc := time.FixedZone("X", 2*3600)
	berlin := mustLoc(t, "Europe/Berlin")
	cases := []struct {
		name   string
		t, now time.Time
		want   string
	}{
		{"zero", time.Time{}, time.Date(2026, 1, 5, 12, 0, 0, 0, utc), ""},
		{"same day", time.Date(2026, 1, 5, 9, 5, 0, 0, utc), time.Date(2026, 1, 5, 23, 0, 0, 0, utc), "9:05 am"},
		{"yesterday near midnight", time.Date(2026, 1, 4, 23, 59, 0, 0, utc), time.Date(2026, 1, 5, 0, 1, 0, 0, utc), "Yesterday"},
		{"dst day today", time.Date(2026, 3, 29, 3, 30, 0, 0, berlin), time.Date(2026, 3, 29, 18, 0, 0, 0, berlin), "3:30 am"},
		{"dst yesterday", time.Date(2026, 3, 28, 23, 30, 0, 0, berlin), time.Date(2026, 3, 29, 0, 10, 0, 0, berlin), "Yesterday"},
		{"day after dst yesterday", time.Date(2026, 3, 29, 12, 0, 0, 0, berlin), time.Date(2026, 3, 30, 0, 5, 0, 0, berlin), "Yesterday"},
		{"two days ago", time.Date(2026, 3, 28, 12, 0, 0, 0, berlin), time.Date(2026, 3, 30, 0, 5, 0, 0, berlin), "28/3/2026"},
		{"old", time.Date(2026, 1, 5, 10, 0, 0, 0, utc), time.Date(2026, 6, 1, 10, 0, 0, 0, utc), "5/1/2026"},
		{"year boundary yesterday", time.Date(2025, 12, 31, 20, 0, 0, 0, utc), time.Date(2026, 1, 1, 8, 0, 0, 0, utc), "Yesterday"},
		{"future day", time.Date(2026, 1, 7, 10, 0, 0, 0, utc), time.Date(2026, 1, 5, 10, 0, 0, 0, utc), "7/1/2026"},
	}
	for _, c := range cases {
		if got := ChatTimeLabel(c.t, c.now); got != c.want {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
	}
}

func TestChatTimeLabelUsesTLocation(t *testing.T) {
	// t is in UTC+9 and is "today" in its own zone; now is the same instant in UTC (previous day there).
	tokyo := time.FixedZone("JST", 9*3600)
	tm := time.Date(2026, 1, 5, 1, 0, 0, 0, tokyo)
	now := tm.UTC().Add(time.Hour)
	if got := ChatTimeLabel(tm, now); got != "1:00 am" {
		t.Fatalf("got %q", got)
	}
}

func TestMessageTime(t *testing.T) {
	if got := MessageTime(time.Date(2026, 1, 5, 7, 3, 9, 0, time.UTC)); got != "7:03 am" {
		t.Fatalf("got %q", got)
	}
}

func TestDaySeparatorLabel(t *testing.T) {
	z := time.FixedZone("X", 0)
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, z) // Friday
	cases := []struct {
		days int
		want string
	}{
		{0, "Today"}, {1, "Yesterday"}, {3, "Tuesday"}, {6, "Saturday"}, {7, "4/12/2026"}, {8, "3/12/2026"},
	}
	for _, c := range cases {
		day := now.AddDate(0, 0, -c.days)
		if got := DaySeparatorLabel(day, now); got != c.want {
			t.Errorf("%d days ago: got %q want %q", c.days, got, c.want)
		}
	}
	if got := DaySeparatorLabel(now.AddDate(0, 0, 2), now); got != "13/12/2026" {
		t.Errorf("future: %q", got)
	}
}

func TestSameDay(t *testing.T) {
	z := time.FixedZone("X", 3600)
	a := time.Date(2026, 1, 5, 0, 0, 0, 0, z)
	if !SameDay(a, a.Add(23*time.Hour+59*time.Minute)) {
		t.Error("same day expected")
	}
	if SameDay(a, a.Add(24*time.Hour)) || SameDay(a, a.Add(-time.Second)) {
		t.Error("different day expected")
	}
	// b is in a different zone: compared in a's location.
	b := a.UTC().Add(time.Hour) // 2026-01-05 00:00 UTC == 01:00 in z
	if !SameDay(a, b) {
		t.Error("zone-normalised same day expected")
	}
}

func TestSameDayBerlinDST(t *testing.T) {
	berlin := mustLoc(t, "Europe/Berlin")
	start := time.Date(2026, 3, 29, 0, 0, 0, 0, berlin) // 23-hour day
	if !SameDay(start, time.Date(2026, 3, 29, 23, 59, 0, 0, berlin)) {
		t.Error("end of 23h day should be same day")
	}
	if SameDay(start, time.Date(2026, 3, 30, 0, 0, 0, 0, berlin)) {
		t.Error("next midnight is a different day")
	}
	if SameDay(start, start.Add(-time.Minute)) {
		t.Error("previous day")
	}
	if SameDay(start, start.Add(23*time.Hour)) {
		t.Error("start+23h is already Mar 30")
	}
}

func TestDaySeparatorLabelStraddlesDST(t *testing.T) {
	berlin := mustLoc(t, "Europe/Berlin")
	now := time.Date(2026, 3, 31, 10, 0, 0, 0, berlin) // Tuesday
	if got := DaySeparatorLabel(time.Date(2026, 3, 25, 12, 0, 0, 0, berlin), now); got != "Wednesday" {
		t.Errorf("6 days ago across DST: %q", got)
	}
	if got := DaySeparatorLabel(time.Date(2026, 3, 24, 12, 0, 0, 0, berlin), now); got != "24/3/2026" {
		t.Errorf("7 days ago across DST: %q", got)
	}
}
