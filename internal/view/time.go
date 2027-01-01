// Package view holds pure formatting and derivation logic for the native UI.
package view

import (
	"time"

	"github.com/lugvitc/whats4linux/internal/i18n"
)

// TwentyFourHourClock picks the form of every time of day the app shows
// (chat list, bubbles, calls, status, polls, receipts, search results):
// false is "3:53 pm", true is "15:53". Change this one line to switch.
const TwentyFourHourClock = false

const (
	clock12Layout = "3:04 pm"  // h:mm am/pm, hour unpadded
	clock24Layout = "15:04"    // HH:mm
	dateLayout    = "2/1/2006" // D/M/YYYY, unpadded
)

// Clock is the one way a time of day is written ("3:53 pm", see
// TwentyFourHourClock), in t's own location. The zero time yields "".
func Clock(t time.Time) string { return clock(t, TwentyFourHourClock) }

func clock(t time.Time, twentyFour bool) string {
	if t.IsZero() {
		return ""
	}
	if twentyFour {
		return t.Format(clock24Layout)
	}
	return t.Format(clock12Layout)
}

// Date is the one way a calendar date is written ("5/8/2026": day, month,
// year, unpadded), in t's own location. The zero time yields "".
func Date(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(dateLayout)
}

// WeekdayName is the name of d in the app's language.
func WeekdayName(d time.Weekday) string {
	return [...]string{i18n.T("Sunday"), i18n.T("Monday"), i18n.T("Tuesday"), i18n.T("Wednesday"),
		i18n.T("Thursday"), i18n.T("Friday"), i18n.T("Saturday")}[d]
}

// MonthName is the name of m in the app's language.
func MonthName(m time.Month) string {
	return [...]string{i18n.T("January"), i18n.T("February"), i18n.T("March"), i18n.T("April"),
		i18n.T("May"), i18n.T("June"), i18n.T("July"), i18n.T("August"),
		i18n.T("September"), i18n.T("October"), i18n.T("November"), i18n.T("December")}[m-1]
}

// MonthAbbr is the short name of m ("Jan") in the app's language.
func MonthAbbr(m time.Month) string {
	return [...]string{i18n.T("Jan"), i18n.T("Feb"), i18n.T("Mar"), i18n.T("Apr"),
		i18n.T("May"), i18n.T("Jun"), i18n.T("Jul"), i18n.T("Aug"),
		i18n.T("Sep"), i18n.T("Oct"), i18n.T("Nov"), i18n.T("Dec")}[m-1]
}

// dayIndex returns a day number for t's calendar date in t's own location.
// It only depends on year/month/day, so DST shifts cannot skew it.
func dayIndex(t time.Time) int {
	y, m, d := t.Date()
	return int(time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Unix() / 86400)
}

// daysAgo is how many calendar days before now t falls (negative = future),
// with both dates read in t's location.
func daysAgo(t, now time.Time) int {
	return dayIndex(now.In(t.Location())) - dayIndex(t)
}

// ChatTimeLabel formats a chat-list timestamp: the time of day (Clock) for
// today, "Yesterday", otherwise the date (Date). The zero time yields "".
func ChatTimeLabel(t, now time.Time) string {
	if t.IsZero() {
		return ""
	}
	switch daysAgo(t, now) {
	case 0:
		return Clock(t)
	case 1:
		return i18n.T("Yesterday")
	}
	return Date(t)
}

// MessageTime formats a message timestamp: its time of day (Clock).
func MessageTime(t time.Time) string { return Clock(t) }

// DaySeparatorLabel labels a day separator: "Today", "Yesterday", a weekday
// name when less than 7 days ago, else the date (Date).
func DaySeparatorLabel(day, now time.Time) string {
	switch diff := daysAgo(day, now); {
	case diff == 0:
		return i18n.T("Today")
	case diff == 1:
		return i18n.T("Yesterday")
	case diff > 1 && diff < 7:
		return WeekdayName(day.Weekday())
	}
	return Date(day)
}

// SameDay reports whether a and b fall on the same calendar date in a's location.
func SameDay(a, b time.Time) bool {
	return dayIndex(a) == dayIndex(b.In(a.Location()))
}
