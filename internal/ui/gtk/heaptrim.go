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
// pushes the trim heapTrimDelay further (at most heapTrimMaxWait), and
// trims start at most once per heapTrimGap, off the main thread.
const (
	heapMmapThreshold = 128 << 10 // glibc's default, pinned
	heapTrimDelay     = 2 * time.Second
	heapTrimMaxWait   = 10 * time.Second
	heapTrimGap       = 5 * time.Second
	heapTrimWindow    = time.Minute
)

var (
	heapTuneOnce  sync.Once
	heapTrimmer   atomic.Pointer[memtrim.Trimmer] // nil off glibc and before tuneHeap
	heapDropUntil atomic.Int64                    // end of the current window (UnixNano)
	heapTrimNanos atomic.Int64                    // duration of the last trim (bench)
)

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
			Delay: heapTrimDelay, MaxWait: heapTrimMaxWait, Gap: heapTrimGap, Trim: heapTrim,
		}))
		memtrim.AfterGC(heapAfterGC) // for the life of the process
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
// glibc.malloc.mmap_threshold): the user's choice is kept.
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
	heapDropUntil.Store(time.Now().Add(heapTrimWindow).UnixNano())
	t.Note()
}

// heapAfterGC runs after each GC cycle (cleanup goroutine): within the
// window, the objects the cycle finalized are freed now, so the trim waits
// for them.
func heapAfterGC() {
	if time.Now().UnixNano() < heapDropUntil.Load() {
		heapTrimmer.Load().Note()
	}
}
