//go:build !race

package gtkui

import (
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/glib/v2"
)

// TestCallEverySecondsAligned: timers of whole seconds share GLib's
// aligned wake-up (one a second for the whole app, however many run)
// instead of each waking the process at a time of its own; the video
// poll's shorter periods stay exact.
func TestCallEverySecondsAligned(t *testing.T) {
	testUI(t)
	mc := glib.MainContextDefault()
	pump := func(d time.Duration, done func() bool) bool {
		for end := time.Now().Add(d); time.Now().Before(end); {
			for mc.Iteration(false) {
			}
			if done() {
				return true
			}
			time.Sleep(time.Millisecond)
		}
		return false
	}
	var first, second time.Time
	defer callEvery(time.Second, func() { first = time.Now() })()
	pump(400*time.Millisecond, func() bool { return false }) // the second starts at another moment
	defer callEvery(time.Second, func() { second = time.Now() })()
	if !pump(5*time.Second, func() bool {
		gap := second.Sub(first).Abs()
		return !first.IsZero() && !second.IsZero() && gap < 100*time.Millisecond
	}) {
		t.Fatalf("two timers of a second tick %v apart, want together", second.Sub(first).Abs())
	}

	n, start := 0, time.Now()
	defer callEvery(callVideoPoll, func() { n++ })()
	if !pump(2*time.Second, func() bool { return n >= 10 }) {
		t.Fatalf("%d ticks of %v in 2 s", n, callVideoPoll)
	}
	if took := time.Since(start); took < 9*callVideoPoll {
		t.Fatalf("10 ticks of %v in %v", callVideoPoll, took)
	}
}
