package gtkui

import (
	"sync/atomic"
	"testing"
	"time"
)

func TestSearchDebouncerCoalescesAndDropsStale(t *testing.T) {
	testUI(t)

	var d searchDebouncer[string]
	d.delay = 25 * time.Millisecond
	t.Cleanup(d.cancel)

	var computed atomic.Int32
	var got []string
	d.schedule(
		func() func() string {
			return func() string {
				computed.Add(1)
				return "first"
			}
		},
		func(res string) { got = append(got, res) },
	)
	d.schedule(
		func() func() string {
			return func() string {
				computed.Add(1)
				return "second"
			}
		},
		func(res string) { got = append(got, res) },
	)

	pumpUntil(t, "coalesced result", func() bool { return len(got) == 1 })
	if got[0] != "second" || computed.Load() != 1 {
		t.Fatalf("got %v (computed %d), want [second] (computed 1)", got, computed.Load())
	}

	// Stale in-flight worker must not overwrite a newer result.
	releaseOld := make(chan struct{})
	oldStarted := make(chan struct{})
	d.schedule(
		func() func() string {
			return func() string {
				close(oldStarted)
				<-releaseOld
				return "stale"
			}
		},
		func(res string) { got = append(got, res) },
	)
	pumpUntil(t, "old worker started", func() bool {
		select {
		case <-oldStarted:
			return true
		default:
			return false
		}
	})

	d.schedule(
		func() func() string {
			return func() string { return "fresh" }
		},
		func(res string) { got = append(got, res) },
	)
	pumpUntil(t, "fresh result", func() bool { return len(got) == 2 })
	close(releaseOld)
	pumpFor(60 * time.Millisecond)

	if len(got) != 2 || got[1] != "fresh" {
		t.Fatalf("got %v, want [second fresh]", got)
	}
}

func TestSearchDebouncerCancel(t *testing.T) {
	testUI(t)

	var d searchDebouncer[int]
	d.delay = 25 * time.Millisecond

	called := false
	d.schedule(
		func() func() int {
			return func() int { return 1 }
		},
		func(int) { called = true },
	)
	d.cancel()
	pumpFor(60 * time.Millisecond)
	if called {
		t.Fatal("cancelled debouncer still applied a result")
	}
}
