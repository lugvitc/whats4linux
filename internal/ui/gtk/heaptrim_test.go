package gtkui

import (
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/memtrim"
)

func TestMallocTunedByEnv(t *testing.T) {
	for _, c := range []struct {
		env  map[string]string
		want bool
	}{
		{nil, false},
		{map[string]string{"MALLOC_MMAP_THRESHOLD_": "65536"}, true},
		{map[string]string{"MALLOC_MMAP_THRESHOLD_": ""}, false}, // empty = unset
		{map[string]string{"MALLOC_MMAP_THRESHOLD_": "", "GLIBC_TUNABLES": ""}, false},
		{map[string]string{"GLIBC_TUNABLES": "glibc.malloc.mmap_threshold=65536"}, true},
		{map[string]string{"GLIBC_TUNABLES": "glibc.malloc.arena_max=2:glibc.malloc.mmap_threshold=1"}, true},
		{map[string]string{"GLIBC_TUNABLES": "glibc.malloc.arena_max=2"}, false},
		{map[string]string{"MALLOC_TRIM_THRESHOLD_": "1"}, false},
	} {
		got := mallocTunedByEnv(func(k string) string { return c.env[k] })
		if got != c.want {
			t.Errorf("mallocTunedByEnv(%v) = %v, want %v", c.env, got, c.want)
		}
	}
}

// withTestTrimmer installs a trimmer counting its trims (1 ms delay, no
// gap) for the test, and a closed drop window. The process-wide GC watch
// (installed by tuneHeap in other tests) is muted meanwhile, so only the
// test's own calls note on the trimmer.
func withTestTrimmer(t *testing.T) *atomic.Int32 {
	t.Helper()
	if !memtrim.Glibc {
		t.Skip("glibc only")
	}
	muteGCHook(t)
	var n atomic.Int32
	old, oldUntil := heapTrimmer.Load(), heapDropUntil.Load()
	tr := memtrim.NewTrimmer(memtrim.TrimmerConfig{Delay: time.Millisecond, Trim: func() { n.Add(1) }})
	heapTrimmer.Store(tr)
	heapDropUntil.Store(0)
	t.Cleanup(func() {
		tr.Stop()
		heapTrimmer.Store(old)
		heapDropUntil.Store(oldUntil)
	})
	return &n
}

// muteGCHook makes the process-wide GC watch a no-op for the test.
func muteGCHook(t *testing.T) {
	t.Helper()
	noop := func() {}
	old := heapGCHook.Swap(&noop)
	t.Cleanup(func() { heapGCHook.Store(old) })
}

// eventually waits up to 5 s for cond.
func eventually(cond func() bool) bool {
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(time.Millisecond)
	}
	return true
}

func TestNoteHeapDropTrims(t *testing.T) {
	n := withTestTrimmer(t)
	before := heapClock()
	noteHeapDrop()
	if until := heapDropUntil.Load(); until < before+int64(heapTrimWindow) || until > heapClock()+int64(heapTrimWindow) {
		t.Fatalf("drop window ends at %v, want %v after the drop", time.Duration(until), heapTrimWindow)
	}
	if !eventually(func() bool { return n.Load() == 1 }) {
		t.Fatalf("trims = %d after a drop, want 1", n.Load())
	}
}

func TestHeapAfterGCWindow(t *testing.T) {
	n := withTestTrimmer(t)
	heapAfterGC() // window closed: a GC alone does not trim
	time.Sleep(20 * time.Millisecond)
	if n.Load() != 0 {
		t.Fatalf("trims = %d for a GC outside the window, want 0", n.Load())
	}
	heapDropUntil.Store(heapClock() + int64(time.Minute))
	heapAfterGC() // within the window: the cycle's frees get trimmed
	if !eventually(func() bool { return n.Load() == 1 }) {
		t.Fatalf("trims = %d for a GC inside the window, want 1", n.Load())
	}
	heapDropUntil.Store(heapClock() - int64(time.Millisecond)) // expired
	heapAfterGC()
	time.Sleep(20 * time.Millisecond)
	if n.Load() != 1 {
		t.Fatalf("trims = %d after the window expired, want 1", n.Load())
	}
}

// Before tuneHeap (or off glibc) there is no trimmer: drops and GC
// notifications are no-ops.
func TestHeapTrimNoTrimmer(t *testing.T) {
	old, oldUntil := heapTrimmer.Load(), heapDropUntil.Load()
	t.Cleanup(func() { heapTrimmer.Store(old); heapDropUntil.Store(oldUntil) })
	heapTrimmer.Store(nil)
	heapDropUntil.Store(0)
	noteHeapDrop()
	if heapDropUntil.Load() != 0 {
		t.Fatal("drop window opened without a trimmer")
	}
	heapDropUntil.Store(heapClock() + int64(time.Minute))
	heapAfterGC() // nil trimmer: must not panic
}

func TestTuneHeap(t *testing.T) {
	tuneHeap()
	tuneHeap() // idempotent
	if got := heapTrimmer.Load() != nil; got != memtrim.Glibc {
		t.Fatalf("trimmer set = %v on glibc = %v", got, memtrim.Glibc)
	}
	heapTrimNanos.Store(-1)
	heapTrim()
	if heapTrimNanos.Load() < 0 {
		t.Fatal("heapTrim did not record its duration")
	}
}

// heapClock is monotonic: it never goes back and starts near zero.
func TestHeapClock(t *testing.T) {
	a := heapClock()
	b := heapClock()
	if a < 0 || b < a {
		t.Fatalf("heapClock went %d then %d", a, b)
	}
}

// The GC watch goes through heapGCHook: a muted hook keeps it off the
// trimmer; the default hook is heapAfterGC.
func TestHeapGCHook(t *testing.T) {
	n := withTestTrimmer(t) // mutes the hook
	heapDropUntil.Store(heapClock() + int64(time.Minute))
	for range 3 {
		runtime.GC()
	}
	time.Sleep(20 * time.Millisecond)
	if n.Load() != 0 {
		t.Fatalf("trims = %d from a muted GC hook, want 0", n.Load())
	}
	// Restore the default hook: GCs inside the window now note.
	f := heapAfterGC
	heapGCHook.Store(&f)
	tuneHeap() // installs the watch if no test did yet
	if !eventually(func() bool { runtime.GC(); return n.Load() >= 1 }) {
		t.Fatal("GC hook did not note inside the window")
	}
}
