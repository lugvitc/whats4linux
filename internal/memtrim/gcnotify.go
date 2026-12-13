package memtrim

import (
	"runtime"
	"sync/atomic"
)

// AfterGC calls f after Go GC cycles (on the runtime's cleanup goroutine;
// f must be quick and must not block) until stop is called. Not after
// every cycle: f runs once the cycle that collected the previous sentinel
// has run its cleanups and re-armed, so cycles that complete in the
// meantime (back-to-back GCs, a slow f) are not reported separately.
//
// Memory owned by GObjects is freed only once the GC finalizes their Go
// wrappers, a level of the widget tree per cycle, so drops keep freeing C
// memory over the GC cycles that follow them.
func AfterGC(f func()) (stop func()) {
	w := &gcWatch{f: f}
	w.arm()
	return func() { w.stopped.Store(true) }
}

type gcWatch struct {
	f       func()
	stopped atomic.Bool
}

// gcSentinel is dropped as soon as it is made: the next GC collects it.
// It holds a pointer so it is never batched by the tiny allocator (whose
// blocks outlive their objects).
type gcSentinel struct {
	_ *int
	_ [8]byte
}

func (w *gcWatch) arm() {
	runtime.AddCleanup(new(gcSentinel), gcFired, w)
}

func gcFired(w *gcWatch) {
	if w.stopped.Load() {
		return
	}
	w.f()
	w.arm()
}
