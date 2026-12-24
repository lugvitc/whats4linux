package gtkui

import (
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestFormatBusinessTime(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"", ""},
		{"0", "00:00"},
		{"540", "09:00"},
		{"600", "10:00"},
		{"1260", "21:00"},
		{"1320", "22:00"},
		{"1439", "23:59"},
		{"09:30", "09:30"},
	}
	for _, tc := range cases {
		if got := formatBusinessTime(tc.in); got != tc.want {
			t.Errorf("formatBusinessTime(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestParseClockMinutes(t *testing.T) {
	cases := []struct {
		in      string
		wantMin int
		wantOK  bool
	}{
		{"00:00", 0, true},
		{"09:00", 540, true},
		{"9:05", 545, true},
		{"21:30", 1290, true},
		{"23:59", 1439, true},
		{"24:00", 0, false},
		{"12:60", 0, false},
		{"-1:00", 0, false},
		{"09:5", 0, false},
		{"abc", 0, false},
		{"", 0, false},
	}
	for _, tc := range cases {
		got, ok := parseClockMinutes(tc.in)
		if ok != tc.wantOK || got != tc.wantMin {
			t.Errorf("parseClockMinutes(%q) = (%d, %v), want (%d, %v)", tc.in, got, ok, tc.wantMin, tc.wantOK)
		}
	}
}

func TestBusinessHourLine(t *testing.T) {
	got := businessHourLine(model.BusinessHoursConfig{
		DayOfWeek: "mon",
		Mode:      "specific_hours",
		OpenTime:  "540",
		CloseTime: "1260",
	})
	if want := "Mon: 09:00–21:00"; got != want {
		t.Errorf("businessHourLine() = %q, want %q", got, want)
	}
}
