// Package view holds pure formatting and derivation logic for the native UI.
package view

import "time"

const dateLayout = "2/1/2006" // D/M/YYYY, unpadded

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

// ChatTimeLabel formats a chat-list timestamp: "15:04" for today,
// "Yesterday", otherwise "2/1/2006". The zero time yields "".
func ChatTimeLabel(t, now time.Time) string {
	if t.IsZero() {
		return ""
	}
	switch daysAgo(t, now) {
	case 0:
		return t.Format("15:04")
	case 1:
		return "Yesterday"
	}
	return t.Format(dateLayout)
}

// MessageTime formats a message timestamp as "3:04 pm".
func MessageTime(t time.Time) string { return t.Format("3:04 pm") }

// DaySeparatorLabel labels a day separator: "Today", "Yesterday", a weekday
// name when less than 7 days ago, else "2/1/2006".
func DaySeparatorLabel(day, now time.Time) string {
	switch diff := daysAgo(day, now); {
	case diff == 0:
		return "Today"
	case diff == 1:
		return "Yesterday"
	case diff > 1 && diff < 7:
		return day.Weekday().String()
	}
	return day.Format(dateLayout)
}

// SameDay reports whether a and b fall on the same calendar date in a's location.
func SameDay(a, b time.Time) bool {
	return dayIndex(a) == dayIndex(b.In(a.Location()))
}
