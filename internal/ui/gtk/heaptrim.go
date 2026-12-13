package gtkui

import (
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lugvitc/whats4linux/internal/memtrim"
)

// Freed C memory goes back to the kernel (glibc only; see package
// memtrim). Measured with TestMemProfile (MALLOC_ARENA_MAX=1, so the GTK
// thread allocates from the brk heap as in the app):
//   - Pixel buffers (GdkMemoryTexture copies, decode buffers) above
//     heapMmapThreshold are mmapped and unmapped on free. glibc's default
//     raises the threshold to the size of each large block freed, after
//     which pictures are carved from the heap.
//   - Letting a chat's timeline go (switching chats) frees ~50 MB of small
//     GTK objects (rows, CSS nodes, layouts) that the heap kept resident;
//     malloc_trim(0) gives ~35 MB of it back in 2-4 ms.
//
// GObjects are freed only as the Go GC finalizes their wrappers, a level
// of the widget tree per GC cycle (a forced GC freed ~4 MB a round), so
// the trim follows the GC cycles after a drop instead of forcing them:
// within heapTrimWindow of the last drop, every drop and every GC cycle
// pushes the trim heapTrimDelay further, and trims start at most once per
// heapTrimGap, off the main thread. There is no upper bound on the wait:
// malloc_trim holds the main arena's lock (which the GTK thread allocates
// from) for up to ~10 ms, so it must not run while drops keep coming
// (scrolling, which frees little anyway).
const (
	heapMmapThreshold = 128 << 10 // glibc's default, pinned
	heapTrimDelay     = 2 * time.Second
	heapTrimGap       = 5 * time.Second
	heapTrimWindow    = time.Minute
)

var (
	heapTuneOnce  sync.Once
	heapTrimmer   atomic.Pointer[memtrim.Trimmer] // nil off glibc and before tuneHeap
	heapDropUntil atomic.Int64                    // end of the current window (heapClock)
	heapTrimNanos atomic.Int64                    // duration of the last trim (bench)
	// heapGCHook is what the process-wide GC watch calls (heapAfterGC;
	// tests swap in a no-op so it does not note on their trimmers).
	heapGCHook atomic.Pointer[func()]
)

// heapClockStart anchors heapClock.
var heapClockStart = time.Now()

// heapClock is monotonic time since process start, in nanoseconds: the
// drop window is immune to wall-clock changes.
func heapClock() int64 { return int64(time.Since(heapClockStart)) }

func init() {
	f := heapAfterGC
	heapGCHook.Store(&f)
}

// tuneHeap pins the mmap threshold (unless the user tuned malloc through
// the environment) and starts the trimmer. Idempotent; a no-op off glibc.
func tuneHeap() {
	heapTuneOnce.Do(func() {
		if !memtrim.Glibc {
			return
		}
		if !mallocTunedByEnv(os.Getenv) {
			memtrim.SetMmapThreshold(heapMmapThreshold)
		}
		heapTrimmer.Store(memtrim.NewTrimmer(memtrim.TrimmerConfig{
			Delay: heapTrimDelay, Gap: heapTrimGap, Trim: heapTrim,
		}))
		memtrim.AfterGC(func() { (*heapGCHook.Load())() }) // for the life of the process
	})
}

// heapTrim is the trimmer's job (timer goroutine).
func heapTrim() {
	t0 := time.Now()
	memtrim.Trim()
	heapTrimNanos.Store(int64(time.Since(t0)))
}

// mallocTunedByEnv reports whether the environment already sets glibc's
// mmap threshold (MALLOC_MMAP_THRESHOLD_, or the GLIBC_TUNABLES
// glibc.malloc.mmap_threshold): the user's choice is kept. An empty
// MALLOC_MMAP_THRESHOLD_ counts as unset.
func mallocTunedByEnv(getenv func(string) string) bool {
	return getenv("MALLOC_MMAP_THRESHOLD_") != "" ||
		strings.Contains(getenv("GLIBC_TUNABLES"), "glibc.malloc.mmap_threshold")
}

// noteHeapDrop marks that C memory was (or is about to be) let go:
// pictures dropped, rows released, a chat's timeline closed. Cheap; any
// thread.
func noteHeapDrop() {
	t := heapTrimmer.Load()
	if t == nil {
		return
	}
	heapDropUntil.Store(heapClock() + int64(heapTrimWindow))
	t.Note()
}

// heapAfterGC runs after GC cycles (cleanup goroutine): within the
// window, the objects the cycle finalized are freed now, so the trim waits
// for them.
func heapAfterGC() {
	if heapClock() < heapDropUntil.Load() {
		heapTrimmer.Load().Note()
	}
}
