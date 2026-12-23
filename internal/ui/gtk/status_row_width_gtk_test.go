package gtkui

// GTK display test (see sidebar_gtk_test.go for why it skips -race).

import (
	"strings"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// TestStatusTimeKeepsSidebarMinimum: the time under a status name never
// raises the sidebar's (and so the window's) minimum width, whichever form
// it has. "Yesterday at 11:04 pm" did, "Today at 9:04 am" did not: the
// window could be made narrower before midnight than after it.
func TestStatusTimeKeepsSidebarMinimum(t *testing.T) {
	var parts []any
	parts = append(parts, patient(stepLoaded, 3), stepTab(statusTabID), uiStep{"statuses listed", func(u *ui) bool {
		tab := statusTabIn(u)
		return tab != nil && len(tab.rings) > 0
	}})
	for _, c := range []struct {
		want string // what the times then start with
		at   func(day time.Time) time.Time
	}{
		{"Today at ", func(day time.Time) time.Time { return day.Add(12*time.Hour + 59*time.Minute) }},
		{"Yesterday at ", func(day time.Time) time.Time { return day.Add(12*time.Hour + 59*time.Minute) }},
		{"", func(day time.Time) time.Time { return day.Add(23*time.Hour + 59*time.Minute) }},
	} {
		days := map[string]int{"Today at ": 0, "Yesterday at ": -1, "": -9}[c.want]
		parts = append(parts, uiStep{"times of " + c.want, func(u *ui) bool {
			tab := statusTabIn(u)
			now := time.Date(2026, 12, 30, 23, 59, 30, 0, time.Local)
			tab.now = func() time.Time { return now }
			at := c.at(time.Date(2026, 12, 30+days, 0, 0, 0, 0, time.Local))
			for i := range tab.groups {
				tab.groups[i].LastAt = at
			}
			tab.render()
			return true
		}}, uiStep{"minimum with " + c.want, func(u *ui) bool {
			times := sbWidgets(statusTabIn(u).list, func(w *gtk.Widget) bool { return w.HasCSSClass("status-time") })
			if len(times) == 0 {
				failf("no status time in the list")
			}
			for _, w := range times {
				if l, ok := w.Cast().(*gtk.Label); !ok || !strings.HasPrefix(l.Text(), c.want) {
					failf("a status time is not a label starting with %q", c.want)
				}
			}
			if m := minOf(u.sidebar.Root, gtk.OrientationHorizontal, -1); m != sidebarMinWidth {
				failf("%q: sidebar minimum width %d, want %d:\n  %s", c.want, m, sidebarMinWidth,
					strings.Join(minChain(u.sidebar.Root, gtk.OrientationHorizontal), "\n  "))
			}
			return true
		}})
	}
	runUISteps(t, newM5(t), Options{}, steps(parts...)...)
}
