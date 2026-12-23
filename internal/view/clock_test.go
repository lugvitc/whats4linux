package view

import (
	"regexp"
	"strings"
	"testing"
	"time"
)

// The app writes a time of day in one form and a date in one form. These
// tests pin both forms and both settings of TwentyFourHourClock. The tests
// of the labels built on them (chat list, receipts, votes, calls ...) take
// the time of day from hm, so switching the setting needs no other change.

// hm is how the time h:m of a day is written with the current setting.
func hm(h, m int) string {
	return clock(time.Date(2026, 1, 1, h, m, 0, 0, time.UTC), TwentyFourHourClock)
}

func TestClockBothForms(t *testing.T) {
	z := time.FixedZone("X", 5*3600+30*60)
	cases := []struct {
		name         string
		at           time.Time
		twelve, full string
	}{
		{"midnight", time.Date(2026, 8, 5, 0, 0, 0, 0, z), "12:00 am", "00:00"},
		{"one minute past midnight", time.Date(2026, 8, 5, 0, 1, 0, 0, z), "12:01 am", "00:01"},
		{"single-digit morning hour", time.Date(2026, 8, 5, 3, 53, 0, 0, z), "3:53 am", "03:53"},
		{"single-digit minute", time.Date(2026, 8, 5, 9, 5, 0, 0, z), "9:05 am", "09:05"},
		{"last minute of the morning", time.Date(2026, 8, 5, 11, 59, 59, 999, z), "11:59 am", "11:59"},
		{"noon", time.Date(2026, 8, 5, 12, 0, 0, 0, z), "12:00 pm", "12:00"},
		{"one minute past noon", time.Date(2026, 8, 5, 12, 1, 0, 0, z), "12:01 pm", "12:01"},
		{"single-digit afternoon hour", time.Date(2026, 8, 5, 15, 53, 0, 0, z), "3:53 pm", "15:53"},
		{"two-digit evening hour", time.Date(2026, 8, 5, 22, 10, 0, 0, z), "10:10 pm", "22:10"},
		{"last minute of the day", time.Date(2026, 8, 5, 23, 59, 59, 0, z), "11:59 pm", "23:59"},
		{"seconds are dropped, not rounded", time.Date(2026, 8, 5, 7, 3, 59, 0, z), "7:03 am", "07:03"},
		{"zero time", time.Time{}, "", ""},
		{"far past", time.Date(1, 1, 2, 4, 5, 0, 0, time.UTC), "4:05 am", "04:05"},
		{"far future", time.Date(9999, 12, 31, 23, 59, 0, 0, time.UTC), "11:59 pm", "23:59"},
		{"before the Unix epoch", time.Date(1969, 12, 31, 18, 30, 0, 0, time.UTC), "6:30 pm", "18:30"},
	}
	for _, c := range cases {
		if got := clock(c.at, false); got != c.twelve {
			t.Errorf("%s, 12-hour: %q, want %q", c.name, got, c.twelve)
		}
		if got := clock(c.at, true); got != c.full {
			t.Errorf("%s, 24-hour: %q, want %q", c.name, got, c.full)
		}
		want := c.twelve
		if TwentyFourHourClock {
			want = c.full
		}
		if got := Clock(c.at); got != want {
			t.Errorf("%s: Clock = %q, want %q (TwentyFourHourClock = %v)", c.name, got, want, TwentyFourHourClock)
		}
	}
}

// Every hour and minute of a day, in both forms: the two forms always name
// the same minute, am/pm is lower case and the 12-hour hour is never
// padded or zero.
func TestClockEveryMinute(t *testing.T) {
	twelve := regexp.MustCompile(`^(1[0-2]|[1-9]):[0-5][0-9] (am|pm)$`)
	full := regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)
	for h := range 24 {
		for m := range 60 {
			at := time.Date(2026, 2, 28, h, m, 0, 0, time.UTC)
			a, b := clock(at, false), clock(at, true)
			if !twelve.MatchString(a) || !full.MatchString(b) {
				t.Fatalf("%02d:%02d: %q / %q", h, m, a, b)
			}
			back, err := time.Parse("3:04 pm", a)
			if err != nil || back.Hour() != h || back.Minute() != m {
				t.Fatalf("%02d:%02d: 12-hour form %q reads back as %v (%v)", h, m, a, back, err)
			}
			if a != strings.ToLower(a) {
				t.Fatalf("%q is not lower case", a)
			}
		}
	}
}

// The clock is read in the time's own location, whatever the machine's
// zone is, and a daylight-saving change does not shift it: the label is
// the wall clock of that instant (no arithmetic on durations).
func TestClockLocationAndDST(t *testing.T) {
	tokyo := time.FixedZone("JST", 9*3600)
	at := time.Date(2026, 1, 5, 1, 0, 0, 0, tokyo)
	if got := clock(at, false); got != "1:00 am" {
		t.Errorf("Tokyo: %q", got)
	}
	if got := clock(at.UTC(), false); got != "4:00 pm" {
		t.Errorf("same instant in UTC: %q", got)
	}
	berlin := mustLoc(t, "Europe/Berlin")
	// 2026-03-29: 02:00 does not exist (clocks jump to 03:00).
	before := time.Date(2026, 3, 29, 1, 59, 0, 0, berlin)
	after := before.Add(time.Minute)
	if a, b := clock(before, false), clock(after, false); a != "1:59 am" || b != "3:00 am" {
		t.Errorf("spring forward: %q then %q", a, b)
	}
	if a, b := clock(before, true), clock(after, true); a != "01:59" || b != "03:00" {
		t.Errorf("spring forward, 24-hour: %q then %q", a, b)
	}
	// 2026-10-25: 02:30 happens twice; both read 2:30 am.
	first := time.Date(2026, 10, 25, 0, 30, 0, 0, time.UTC).In(berlin)
	second := first.Add(time.Hour)
	if a, b := clock(first, false), clock(second, false); a != "2:30 am" || b != "2:30 am" {
		t.Errorf("fall back: %q then %q", a, b)
	}
	if Date(first) != "25/10/2026" || Date(second) != "25/10/2026" {
		t.Errorf("fall back dates: %q, %q", Date(first), Date(second))
	}
}

func TestDateForm(t *testing.T) {
	z := time.FixedZone("X", -8*3600)
	cases := []struct {
		name string
		at   time.Time
		want string
	}{
		{"single-digit day and month are not padded", time.Date(2026, 8, 5, 15, 53, 0, 0, z), "5/8/2026"},
		{"two-digit day and month", time.Date(2026, 12, 23, 0, 0, 0, 0, z), "23/12/2026"},
		{"day comes first", time.Date(2026, 2, 1, 12, 0, 0, 0, z), "1/2/2026"},
		{"last second of a year", time.Date(2025, 12, 31, 23, 59, 59, 0, z), "31/12/2025"},
		{"first second of a year", time.Date(2026, 1, 1, 0, 0, 0, 0, z), "1/1/2026"},
		{"leap day", time.Date(2028, 2, 29, 6, 0, 0, 0, z), "29/2/2028"},
		{"zero time", time.Time{}, ""},
		{"far past", time.Date(1900, 1, 1, 0, 0, 0, 0, time.UTC), "1/1/1900"},
		{"before the Unix epoch", time.Date(1969, 12, 31, 23, 59, 0, 0, time.UTC), "31/12/1969"},
		{"year below 1000 keeps four digits", time.Date(33, 4, 3, 0, 0, 0, 0, time.UTC), "3/4/0033"},
		{"far future", time.Date(9999, 12, 31, 23, 59, 0, 0, time.UTC), "31/12/9999"},
		{"five-digit year", time.Date(12026, 7, 4, 0, 0, 0, 0, time.UTC), "4/7/12026"},
	}
	for _, c := range cases {
		if got := Date(c.at); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	// The date is read in the time's own location: one instant, two dates.
	at := time.Date(2026, 1, 1, 0, 30, 0, 0, time.FixedZone("E", 3600))
	if a, b := Date(at), Date(at.UTC()); a != "1/1/2026" || b != "31/12/2025" {
		t.Errorf("year boundary across zones: %q, %q", a, b)
	}
}

// Every label that shows a time or a date goes through Clock and Date:
// the same message reads the same in the chat list, its bubble, a
// receipt, a vote, a search result and the group-created line.
func TestLabelsShareClockAndDate(t *testing.T) {
	z := time.FixedZone("X", 2*3600)
	now := time.Date(2026, 8, 5, 18, 0, 0, 0, z)
	today := time.Date(2026, 8, 5, 15, 53, 0, 0, z)
	old := time.Date(2026, 5, 8, 9, 7, 0, 0, z) // 8 May: "8/5/2026"
	c, d := Clock(today), Date(old)
	if c != hm(15, 53) || d != "8/5/2026" {
		t.Fatalf("Clock %q, Date %q", c, d)
	}
	oc := Clock(old)
	for name, got := range map[string][2]string{
		"chat list today":   {ChatTimeLabel(today, now), c},
		"bubble":            {MessageTime(today), c},
		"vote today":        {VoteTimeLabel(today, now), "Today at " + c},
		"receipt today":     {ReceiptTime(today, now), "Today " + c},
		"chat list old":     {ChatTimeLabel(old, now), d},
		"day separator old": {DaySeparatorLabel(old, now), d},
		"vote old":          {VoteTimeLabel(old, now), d + " " + oc},
		"receipt old":       {ReceiptTime(old, now), d + " " + oc},
		"group created":     {GroupCreatedLabel("", old), "Group created on " + d + " at " + oc},
		"search date":       {CivilDate{2026, time.May, 8}.String(), d},
	} {
		if got[0] != got[1] {
			t.Errorf("%s: %q, want %q", name, got[0], got[1])
		}
	}
	// Relative words stay where they were.
	yesterday := today.AddDate(0, 0, -1)
	if got := ChatTimeLabel(yesterday, now); got != "Yesterday" {
		t.Errorf("chat list yesterday: %q", got)
	}
	if got := ReceiptTime(today.AddDate(0, 0, -3), now); got != "Sunday "+c {
		t.Errorf("receipt weekday: %q", got)
	}
	if got := DaySeparatorLabel(today.AddDate(0, 0, -3), now); got != "Sunday" {
		t.Errorf("separator weekday: %q", got)
	}
	// A search date on 1 January of year 1 is a date, not "no date".
	if got := (CivilDate{1, time.January, 1}).String(); got != "1/1/0001" {
		t.Errorf("civil date of year 1: %q", got)
	}
}
