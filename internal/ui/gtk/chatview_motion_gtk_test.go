// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"fmt"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/view"
)

// withoutAnimations turns gtk-enable-animations off for the test (reduced
// motion) and restores it afterwards.
func withoutAnimations(t *testing.T) {
	t.Helper()
	s := gtk.SettingsGetDefault()
	if s == nil {
		t.Skip("no GTK settings")
	}
	prev, _ := s.ObjectProperty("gtk-enable-animations").(bool)
	s.SetObjectProperty("gtk-enable-animations", false)
	t.Cleanup(func() { s.SetObjectProperty("gtk-enable-animations", prev) })
	if animationsEnabled() {
		t.Fatal("animations still enabled")
	}
}

// addRows appends n message rows after the newest one, as an update of
// kind upd, and returns their keys.
func addRows(v *ChatView, n int, upd rowUpdate, tag string) []string {
	last := v.rows[len(v.rows)-1]
	rows := slices.Clone(v.rows)
	keys := make([]string, 0, n)
	for i := range n {
		m := *last.Msg
		m.ID = fmt.Sprintf("arrive-%s-%d", tag, i)
		m.At = m.At.Add(time.Duration(i+1) * time.Second)
		m.Reactions = nil
		r := view.Row{Kind: view.RowMessage, Key: "m_" + m.ID, Msg: &m}
		rows = append(rows, r)
		keys = append(keys, r.Key)
	}
	v.setRows(rows, upd)
	return keys
}

// arrivalsDone waits until no row is arriving and the view settled.
func arrivalsDone(t *testing.T, v *ChatView) {
	t.Helper()
	pumpUntil(t, "arrivals done", func() bool { return len(v.arriving) == 0 && v.tickID == 0 })
	pumpFor(50 * time.Millisecond)
}

// checkArriving fails unless every key is arriving (want) or no row is (!want).
func checkArriving(t *testing.T, v *ChatView, keys []string, want bool, what string) {
	t.Helper()
	for _, k := range keys {
		if v.arriving[k] != want {
			t.Fatalf("%s: row %s arriving=%v, want %v (%d added)", what, k, v.arriving[k], want, len(keys))
		}
	}
	if !want && len(v.arriving) != 0 {
		t.Fatalf("%s: %d rows arriving", what, len(v.arriving))
	}
}

// Only a few rows landing at the end the user looks at slide in: a batch
// (a reconnect backlog, an album, a forward) or rows added while the user
// reads older history appear without motion.
func TestChatViewArrivalAnimationRule(t *testing.T) {
	v := newPinnedChatView(t)

	one := addRows(v, 1, updNew, "one")
	checkArriving(t, v, one, true, "one at the bottom")
	pumpUntil(t, "arriving row bound with the class", func() bool {
		w := v.bound[one[0]]
		return w != nil && w.row.HasCSSClass("arriving")
	})
	start := time.Now()
	arrivalsDone(t, v)
	if w := v.bound[one[0]]; w != nil && w.row.HasCSSClass("arriving") {
		t.Fatal("arriving class kept after the animation")
	}
	if d := time.Since(start); d > time.Second {
		t.Logf("arrival cleared after %v", d)
	}

	three := addRows(v, maxArrivals, updNew, "three")
	checkArriving(t, v, three, true, "exactly 3")
	arrivalsDone(t, v)

	four := addRows(v, maxArrivals+1, updNew, "four")
	checkArriving(t, v, four, false, "4 at once")
	arrivalsDone(t, v)
	for _, k := range four {
		if w := v.bound[k]; w != nil && w.row.HasCSSClass("arriving") {
			t.Fatalf("bulk row %s bound arriving", k)
		}
	}

	sent := addRows(v, 1, updSent, "sent")
	checkArriving(t, v, sent, true, "sent at the bottom")
	arrivalsDone(t, v)
	sentBulk := addRows(v, 5, updSent, "sentbulk")
	checkArriving(t, v, sentBulk, false, "5 sent at once")
	arrivalsDone(t, v)

	// Other updates never animate.
	older := addRows(v, 1, updNewer, "newer")
	checkArriving(t, v, older, false, "updNewer")
	v.returnToLatest()
	arrivalsDone(t, v)

	// A reset in between drops the arrivals; a stale timeout leaves the
	// next arrivals alone.
	two := addRows(v, 2, updNew, "two")
	checkArriving(t, v, two, true, "two")
	v.setRows(v.rows, updReset)
	checkArriving(t, v, two, false, "after reset")
	next := addRows(v, 1, updNew, "next")
	pumpFor(time.Duration(motionBase/2) * time.Millisecond)
	checkArriving(t, v, next, true, "after reset, next arrival")
	arrivalsDone(t, v)

	// Scrolled up reading history: nothing animates.
	v.adj.SetValue(math.Floor((v.adj.Upper() - v.adj.PageSize()) / 2))
	pumpFor(150 * time.Millisecond)
	if v.atBottom() || v.stick {
		t.Skip("could not scroll up")
	}
	up := addRows(v, 1, updNew, "up")
	checkArriving(t, v, up, false, "scrolled up")
}

func TestAnimateArrivals(t *testing.T) {
	for _, c := range []struct {
		upd   rowUpdate
		added int
		atEnd bool
		want  bool
	}{
		{updNew, 0, true, false},
		{updNew, 1, true, true},
		{updNew, 3, true, true},
		{updNew, 4, true, false},
		{updNew, 1, false, false},
		{updSent, 3, true, true},
		{updSent, 4, true, false},
		{updSent, 1, false, false},
		{updReset, 1, true, false},
		{updOlder, 1, true, false},
		{updNewer, 1, true, false},
		{updWindow, 1, true, false},
	} {
		if got := animateArrivals(c.upd, c.added, c.atEnd); got != c.want {
			t.Errorf("animateArrivals(%v, %d, %v) = %v", c.upd, c.added, c.atEnd, got)
		}
	}
}

func TestChatViewArrivalReducedMotion(t *testing.T) {
	v := newPinnedChatView(t)
	withoutAnimations(t)
	keys := addRows(v, 1, updNew, "still")
	checkArriving(t, v, keys, false, "reduced motion")
}
