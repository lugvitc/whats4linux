package memtrim

import (
	"runtime"
	"sync/atomic"
	"testing"
	"time"
)

// waitFor runs GCs until cond holds (cleanups run asynchronously).
func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met after GCs")
		}
		runtime.GC()
		time.Sleep(time.Millisecond)
	}
}

func TestAfterGC(t *testing.T) {
	var n atomic.Int32
	stop := AfterGC(func() { n.Add(1) })
	// Every cycle: the watch re-arms after each call.
	waitFor(t, func() bool { return n.Load() >= 3 })
	stop()
	// One more call may already be armed; after that, nothing.
	runtime.GC()
	time.Sleep(10 * time.Millisecond)
	runtime.GC()
	time.Sleep(10 * time.Millisecond)
	after := n.Load()
	for range 5 {
		runtime.GC()
		time.Sleep(time.Millisecond)
	}
	if got := n.Load(); got != after {
		t.Fatalf("AfterGC called %d more times after stop", got-after)
	}
}

func TestAfterGCIndependentWatches(t *testing.T) {
	var a, b atomic.Int32
	stopA := AfterGC(func() { a.Add(1) })
	stopB := AfterGC(func() { b.Add(1) })
	defer stopB()
	stopA()
	waitFor(t, func() bool { return b.Load() >= 2 })
	if a.Load() > 1 { // at most the cycle already armed
		t.Fatalf("stopped watch called %d times", a.Load())
	}
}
