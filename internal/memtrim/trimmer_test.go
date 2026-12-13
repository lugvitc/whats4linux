package memtrim

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeClock fires timers when advanced (synchronously, in due order).
type fakeClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []fakeTimer
}

type fakeTimer struct {
	at time.Time
	f  func()
}

func newFakeClock() *fakeClock { return &fakeClock{now: time.Unix(1_000_000, 0)} }

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) AfterFunc(d time.Duration, f func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.timers = append(c.timers, fakeTimer{c.now.Add(d), f})
}

func (c *fakeClock) pending() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.timers)
}

// advance moves time forward by d, running the timers due on the way.
func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	end := c.now.Add(d)
	c.mu.Unlock()
	for {
		c.mu.Lock()
		best := -1
		for i, t := range c.timers {
			if !t.at.After(end) && (best < 0 || t.at.Before(c.timers[best].at)) {
				best = i
			}
		}
		if best < 0 {
			c.now = end
			c.mu.Unlock()
			return
		}
		t := c.timers[best]
		c.timers = append(c.timers[:best], c.timers[best+1:]...)
		if t.at.After(c.now) {
			c.now = t.at
		}
		c.mu.Unlock()
		t.f()
	}
}

func newTest(t *testing.T, delay, gap time.Duration) (*Trimmer, *fakeClock, *atomic.Int32) {
	t.Helper()
	c := newFakeClock()
	var n atomic.Int32
	tr := newTrimmer(true, TrimmerConfig{Delay: delay, Gap: gap, Trim: func() { n.Add(1) }}, c)
	if tr == nil {
		t.Fatal("nil trimmer on a supported libc")
	}
	return tr, c, &n
}

func TestTrimmerDebounce(t *testing.T) {
	tr, c, n := newTest(t, 2*time.Second, 5*time.Second)
	tr.Note()
	c.advance(1900 * time.Millisecond)
	if n.Load() != 0 {
		t.Fatal("trimmed before the delay")
	}
	tr.Note() // the burst goes on: due 2 s from here
	c.advance(1900 * time.Millisecond)
	if n.Load() != 0 {
		t.Fatal("trimmed within 2 s of the last note")
	}
	c.advance(200 * time.Millisecond)
	if n.Load() != 1 {
		t.Fatalf("trims = %d after the burst, want 1", n.Load())
	}
	c.advance(time.Minute)
	if n.Load() != 1 || tr.Runs() != 1 {
		t.Fatalf("trims = %d (runs %d) with no new note, want 1", n.Load(), tr.Runs())
	}
	if c.pending() != 0 {
		t.Fatalf("%d timers left armed when idle", c.pending())
	}
}

func TestTrimmerManyNotesOneTimer(t *testing.T) {
	tr, c, n := newTest(t, 2*time.Second, 5*time.Second)
	for range 1000 {
		tr.Note()
		c.advance(time.Millisecond)
	}
	if c.pending() != 1 {
		t.Fatalf("%d timers armed by a burst, want 1", c.pending())
	}
	c.advance(2 * time.Second)
	if n.Load() != 1 {
		t.Fatalf("trims = %d, want 1", n.Load())
	}
}

func TestTrimmerRateLimit(t *testing.T) {
	tr, c, n := newTest(t, 2*time.Second, 5*time.Second)
	tr.Note()
	c.advance(2 * time.Second) // trim 1 at t=2
	tr.Note()
	c.advance(2 * time.Second) // t=4: debounce over but within the gap
	if n.Load() != 1 {
		t.Fatalf("trims = %d inside the gap, want 1", n.Load())
	}
	c.advance(2900 * time.Millisecond) // t=6.9
	if n.Load() != 1 {
		t.Fatalf("trims = %d before the gap ends, want 1", n.Load())
	}
	c.advance(100 * time.Millisecond) // t=7: gap over
	if n.Load() != 2 {
		t.Fatalf("trims = %d once the gap ends, want 2", n.Load())
	}
}

func TestTrimmerZeroDurations(t *testing.T) {
	tr, c, n := newTest(t, -time.Second, -time.Second) // clamped to 0
	if tr.cfg.Delay != 0 || tr.cfg.Gap != 0 || tr.cfg.MaxWait != 0 {
		t.Fatalf("negative durations not clamped: %+v", tr.cfg)
	}
	tr.Note()
	c.advance(0)
	tr.Note()
	c.advance(0)
	if n.Load() != 2 {
		t.Fatalf("trims = %d with no delay or gap, want 2", n.Load())
	}
}

func TestTrimmerMaxWait(t *testing.T) {
	c := newFakeClock()
	var n atomic.Int32
	tr := newTrimmer(true, TrimmerConfig{Delay: 2 * time.Second, MaxWait: 5 * time.Second, Gap: 3 * time.Second,
		Trim: func() { n.Add(1) }}, c)
	// A Note every second: the debounce alone would never fire.
	for range 4 {
		tr.Note()
		c.advance(time.Second)
	}
	if n.Load() != 0 {
		t.Fatalf("trims = %d before MaxWait, want 0", n.Load())
	}
	tr.Note()
	c.advance(time.Second) // t=5: MaxWait after the first Note
	if n.Load() != 1 {
		t.Fatalf("trims = %d at MaxWait, want 1", n.Load())
	}
	// The stream goes on: the next trim waits for the gap, then MaxWait
	// again counts from the first Note after the trim.
	for range 5 {
		tr.Note()
		c.advance(time.Second)
	}
	if n.Load() != 2 {
		t.Fatalf("trims = %d during a steady stream, want 2", n.Load())
	}
	c.advance(time.Minute)
	if n.Load() != 2 {
		t.Fatalf("trims = %d once quiet (nothing new), want 2", n.Load())
	}
}

// MaxWait shorter than Delay: MaxWait wins.
func TestTrimmerMaxWaitBelowDelay(t *testing.T) {
	c := newFakeClock()
	var n atomic.Int32
	tr := newTrimmer(true, TrimmerConfig{Delay: 10 * time.Second, MaxWait: time.Second, Trim: func() { n.Add(1) }}, c)
	tr.Note()
	c.advance(999 * time.Millisecond)
	if n.Load() != 0 {
		t.Fatal("trimmed before MaxWait")
	}
	c.advance(time.Millisecond)
	if n.Load() != 1 {
		t.Fatalf("trims = %d at MaxWait, want 1", n.Load())
	}
}

func TestTrimmerStop(t *testing.T) {
	tr, c, n := newTest(t, 2*time.Second, 5*time.Second)
	tr.Note()
	tr.Stop()
	c.advance(time.Minute)
	tr.Note()
	c.advance(time.Minute)
	if n.Load() != 0 {
		t.Fatalf("trims = %d after Stop, want 0", n.Load())
	}
}

func TestTrimmerFireWithoutPending(t *testing.T) {
	tr, _, n := newTest(t, time.Second, time.Second)
	tr.fire() // a stray timer: nothing noted
	if n.Load() != 0 || tr.armed {
		t.Fatalf("trims = %d armed %v for a stray fire", n.Load(), tr.armed)
	}
}

// A note during a running trim gets its own trim, never a concurrent one.
func TestTrimmerNoOverlap(t *testing.T) {
	c := newFakeClock()
	var tr *Trimmer
	var active, most, runs atomic.Int32
	inTrim := make(chan struct{})
	release := make(chan struct{})
	tr = newTrimmer(true, TrimmerConfig{Delay: time.Second, Trim: func() {
		if a := active.Add(1); a > most.Load() {
			most.Store(a)
		}
		if runs.Add(1) == 1 {
			close(inTrim)
			<-release
		}
		active.Add(-1)
	}}, c)
	tr.Note()
	done := make(chan struct{})
	go func() {
		c.advance(time.Second) // runs the first trim, which blocks
		close(done)
	}()
	<-inTrim
	tr.Note() // arms a timer while the first trim runs
	tr.mu.Lock()
	running := tr.running
	tr.mu.Unlock()
	if !running {
		t.Fatal("trim not marked running")
	}
	// The second timer fires while the first trim still runs: it must wait.
	tr.mu.Lock()
	tr.lastNote = tr.lastNote.Add(-time.Hour)
	tr.mu.Unlock()
	tr.fire()
	if runs.Load() != 1 {
		t.Fatalf("a second trim started during the first (runs %d)", runs.Load())
	}
	close(release)
	<-done
	c.advance(10 * time.Second)
	if runs.Load() != 2 || most.Load() != 1 {
		t.Fatalf("runs %d, most concurrent %d; want 2 and 1", runs.Load(), most.Load())
	}
}

func TestTrimmerConcurrentNotes(t *testing.T) {
	var n atomic.Int32
	tr := newTrimmer(true, TrimmerConfig{Delay: 10 * time.Millisecond, Trim: func() { n.Add(1) }}, realClock{})
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 200 {
				tr.Note()
			}
		})
	}
	wg.Wait()
	deadline := time.Now().Add(5 * time.Second)
	for n.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if n.Load() == 0 {
		t.Fatal("no trim after concurrent notes")
	}
	tr.Stop()
}

func TestTrimmerUnsupported(t *testing.T) {
	if tr := newTrimmer(false, TrimmerConfig{Delay: time.Second, Trim: func() { t.Error("trim off glibc") }}, newFakeClock()); tr != nil {
		t.Fatal("trimmer made off glibc")
	}
	var tr *Trimmer // what NewTrimmer returns off glibc
	tr.Note()
	tr.Stop()
	if tr.Runs() != 0 {
		t.Fatal("nil trimmer ran")
	}
}

func TestNewTrimmer(t *testing.T) {
	old := glibc
	t.Cleanup(func() { glibc = old })
	glibc = func() bool { return false }
	if NewTrimmer(TrimmerConfig{Delay: time.Second}) != nil {
		t.Fatal("NewTrimmer off glibc is not nil")
	}
	glibc = func() bool { return true }
	tr := NewTrimmer(TrimmerConfig{Delay: time.Millisecond}) // default trim: malloc_trim
	if tr == nil {
		t.Fatal("NewTrimmer on glibc is nil")
	}
	tr.Note()
	deadline := time.Now().Add(5 * time.Second)
	for tr.Runs() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if tr.Runs() != 1 {
		t.Fatalf("runs = %d, want 1", tr.Runs())
	}
	tr.Stop()
}

func TestRealClock(t *testing.T) {
	var c realClock
	if time.Since(c.Now()) > time.Second {
		t.Fatal("realClock.Now is not now")
	}
	ch := make(chan struct{})
	c.AfterFunc(time.Millisecond, func() { close(ch) })
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal("AfterFunc never fired")
	}
}
