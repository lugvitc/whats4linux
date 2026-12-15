package memtrim

import (
	"sync"
	"time"
)

// Trimmer runs a trim once drops have stopped for a while: Note marks a
// drop (cheap, any thread); the trim runs Delay after the last Note, on a
// timer goroutine (never the caller's thread), and at most once per Gap.
// A steady stream of Notes (scrolling) postpones it until the stream
// stops: malloc_trim holds the main arena's lock for up to ~10 ms, which
// would stall the GTK thread mid-scroll, and scrolling leaves little free
// memory to give back anyway. A nil *Trimmer, or one made off glibc, does
// nothing.
type Trimmer struct {
	cfg   TrimmerConfig
	clock clock

	mu       sync.Mutex
	lastNote time.Time
	lastTrim time.Time // start of the last trim (zero: none yet)
	armed    bool      // a timer is pending
	running  bool      // the trim is running
	pending  bool      // a Note came since the last trim started
	stopped  bool
	runs     int
}

// TrimmerConfig configures a Trimmer. Negative durations count as zero.
type TrimmerConfig struct {
	Delay time.Duration // quiet time after the last Note
	Gap   time.Duration // shortest time between two trims' starts
	Trim  func()        // the job (nil: Trim)
}

// clock is the time source (fake in tests).
type clock interface {
	Now() time.Time
	AfterFunc(d time.Duration, f func())
}

type realClock struct{}

func (realClock) Now() time.Time                      { return time.Now() }
func (realClock) AfterFunc(d time.Duration, f func()) { time.AfterFunc(d, f) }

// NewTrimmer returns a Trimmer for cfg; nil off glibc.
func NewTrimmer(cfg TrimmerConfig) *Trimmer {
	return newTrimmer(glibc(), cfg, realClock{})
}

// glibc is Glibc, swappable in tests.
var glibc = func() bool { return Glibc }

func newTrimmer(supported bool, cfg TrimmerConfig, c clock) *Trimmer {
	if !supported {
		return nil
	}
	if cfg.Trim == nil {
		cfg.Trim = func() { Trim() }
	}
	cfg.Delay, cfg.Gap = max(cfg.Delay, 0), max(cfg.Gap, 0)
	return &Trimmer{cfg: cfg, clock: c}
}

// Note records a drop of freed memory: a trim is due Delay from now.
func (t *Trimmer) Note() { t.note(true) }

// AfterGC schedules a follow-up for objects released by finalizers. A GC
// is not evidence of UI activity: it must not move a pending deadline.
// Real drops during scrolling still restart the quiet period.
func (t *Trimmer) AfterGC() { t.note(false) }

func (t *Trimmer) note(restart bool) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.stopped || (t.pending && !restart) {
		return
	}
	now := t.clock.Now()
	t.lastNote, t.pending = now, true
	t.armLocked(max(t.waitLocked(now), 0))
}

// armLocked starts the timer unless one is pending (it re-checks when it
// fires, so a later Note needs no new timer).
func (t *Trimmer) armLocked(d time.Duration) {
	if t.armed {
		return
	}
	t.armed = true
	t.clock.AfterFunc(d, t.fire)
}

// waitLocked is how long the pending trim must still wait at now.
func (t *Trimmer) waitLocked(now time.Time) time.Duration {
	wait := t.lastNote.Add(t.cfg.Delay).Sub(now) // debounce: only once quiet
	if !t.lastTrim.IsZero() {
		wait = max(wait, t.lastTrim.Add(t.cfg.Gap).Sub(now)) // rate limit
	}
	if t.running {
		wait = max(wait, t.cfg.Delay, time.Millisecond) // never two at once: look again later
	}
	return wait
}

// fire runs on the timer goroutine.
func (t *Trimmer) fire() {
	t.mu.Lock()
	t.armed = false
	if t.stopped || !t.pending {
		t.mu.Unlock()
		return
	}
	now := t.clock.Now()
	if wait := t.waitLocked(now); wait > 0 {
		t.armLocked(wait)
		t.mu.Unlock()
		return
	}
	t.pending, t.running, t.lastTrim = false, true, now
	t.runs++
	t.mu.Unlock()

	defer func() {
		t.mu.Lock()
		t.running = false
		t.mu.Unlock()
	}()
	t.cfg.Trim()
}

// Stop cancels a pending trim; later Notes do nothing. A trim already
// running finishes.
func (t *Trimmer) Stop() {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.stopped = true
	t.mu.Unlock()
}

// Runs returns how many trims started.
func (t *Trimmer) Runs() int {
	if t == nil {
		return 0
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.runs
}
