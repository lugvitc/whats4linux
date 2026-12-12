// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"syscall"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/fake"
)

// threadCPU is the calling thread's CPU time (the GTK main thread when
// called from a step).
func threadCPU() time.Duration {
	var ru syscall.Rusage
	if err := syscall.Getrusage(1 /* RUSAGE_THREAD */, &ru); err != nil {
		return 0
	}
	return time.Duration(ru.Utime.Nano() + ru.Stime.Nano())
}

// stepSettle waits d without doing anything.
func stepSettle(name string, d time.Duration) uiStep {
	var end time.Time
	return uiStep{"settle " + name, func(*ui) bool {
		if end.IsZero() {
			end = time.Now().Add(d)
		}
		return time.Now().After(end)
	}}
}

// stepIdleCPU measures main-thread CPU over window while the UI idles
// (the step runner's 20 ms poll included) and fails when it exceeds the
// baseline *base (measured the same way before; nil = 0) by more than
// limit: earlier display tests of the same process may leave their own
// windows' work running, which is not this test's.
func stepIdleCPU(name string, window, limit time.Duration, base, got *time.Duration) uiStep {
	var start time.Time
	var cpu0 time.Duration
	return uiStep{"idle " + name, func(*ui) bool {
		if start.IsZero() {
			start, cpu0 = time.Now(), threadCPU()
			return false
		}
		if time.Since(start) < window {
			return false
		}
		*got = threadCPU() - cpu0
		b := time.Duration(0)
		if base != nil {
			b = *base
		}
		if *got-b > limit {
			failf("idle CPU %s: %v over %v (baseline %v, limit %v above it)", name, *got, window, b, limit)
		}
		return true
	}}
}

// M5 integration: the main thread idles (< 0.3 s per 5 s) with a group's
// info panel open, after closing it, and on the Status tab.
func TestM5IdleCPU(t *testing.T) {
	setupChatInfo(t)
	registerGallery()
	registerStatus()
	registerCommunities()
	registerChannels()
	fb := newM5(t)
	const window = 3 * time.Second
	const limit = 3 * 300 * time.Millisecond / 5
	const baselineLimit = window / 2
	var base, open, closed, status time.Duration
	runUISteps(t, fb, Options{}, steps(
		patient(stepLoaded, 3),
		stepSettle("loaded", 1500*time.Millisecond),
		// The baseline itself must be sane too (generous: half the window),
		// or a busy process would hide a regression in the deltas.
		stepIdleCPU("baseline", window, baselineLimit, nil, &base),
		stepInfo(fake.M5GroupID),
		stepSettle("panel", 1500*time.Millisecond),
		stepIdleCPU("info panel open", window, limit, &base, &open),
		uiStep{"close panel", func(u *ui) bool { u.c.Host().CloseSidePanel(""); return u.c.Host().SidePanelID() == "" }},
		stepSettle("closed", time.Second),
		stepIdleCPU("info panel closed", window, limit, &base, &closed),
		uiStep{"status tab", func(u *ui) bool {
			u.sidebar.ShowTab(statusTabID)
			tab := statusTabIn(u)
			return tab != nil && tab.loaded && !tab.loading
		}},
		stepSettle("status", 1500*time.Millisecond),
		stepIdleCPU("status tab", window, limit, &base, &status),
	)...)
	t.Logf("main-thread CPU over %v: baseline %v, info open %v, closed %v, status tab %v (limit %v above the baseline; baseline limit %v)",
		window, base, open, closed, status, limit, baselineLimit)
}
