package gtkui

import (
	"slices"
	"sync"
	"testing"
	"time"
)

func TestLRU(t *testing.T) {
	c := newLRU[string, int](3, 100)
	if ev := c.Add("a", 1, 10); ev != nil {
		t.Fatalf("evicted %v", ev)
	}
	c.Add("b", 2, 10)
	c.Add("c", 3, 10)
	if c.Len() != 3 || c.Cost() != 30 {
		t.Fatalf("len %d cost %d", c.Len(), c.Cost())
	}
	// Get refreshes: "a" becomes newest, "b" is evicted by the entries cap.
	if v, ok := c.Get("a"); !ok || v != 1 {
		t.Fatal("get a")
	}
	if ev := c.Add("d", 4, 10); !slices.Equal(ev, []int{2}) {
		t.Fatalf("entries cap evicted %v", ev)
	}
	if _, ok := c.Get("b"); ok {
		t.Fatal("b still cached")
	}
	// Peek does not refresh: "c" stays oldest.
	if v, ok := c.Peek("c"); !ok || v != 3 {
		t.Fatal("peek c")
	}
	if _, ok := c.Peek("zz"); ok {
		t.Fatal("peek missing")
	}
	// Cost cap: adding 80 evicts the oldest until the caps hold.
	if ev := c.Add("e", 5, 80); !slices.Equal(ev, []int{3}) {
		t.Fatalf("cost cap evicted %v", ev)
	}
	if c.Len() != 3 || c.Cost() != 100 {
		t.Fatalf("after cost cap: len %d cost %d", c.Len(), c.Cost())
	}
	if ev := c.Add("f", 8, 15); !slices.Equal(ev, []int{1, 4}) || c.Cost() != 95 {
		t.Fatalf("cost cap twice: %v cost %d", ev, c.Cost())
	}
	// Oversized and negative costs are not cached and come back.
	if ev := c.Add("big", 6, 101); !slices.Equal(ev, []int{6}) {
		t.Fatalf("oversize %v", ev)
	}
	if ev := c.Add("neg", 7, -1); !slices.Equal(ev, []int{7}) {
		t.Fatalf("negative %v", ev)
	}
	if _, ok := c.Get("big"); ok || c.Len() != 2 {
		t.Fatal("oversize cached")
	}
	// Replacing a key returns the old value and fixes the cost.
	if ev := c.Add("e", 50, 20); !slices.Equal(ev, []int{5}) || c.Cost() != 35 {
		t.Fatalf("replace %v cost %d", ev, c.Cost())
	}
	// Replacing with an oversize value drops both.
	if ev := c.Add("e", 51, 1000); !slices.Equal(ev, []int{50, 51}) || c.Len() != 1 {
		t.Fatalf("replace oversize %v", ev)
	}
	c.Remove("f")
	c.Remove("missing")
	if c.Len() != 0 || c.Cost() != 0 {
		t.Fatalf("after remove: len %d cost %d", c.Len(), c.Cost())
	}
	// Single-entry cache and the head/tail bookkeeping.
	one := newLRU[int, int](0, 0) // clamped to 1 entry, cost 0
	one.Add(1, 1, 0)
	one.Add(2, 2, 0)
	if v, ok := one.Get(2); !ok || v != 2 || one.Len() != 1 {
		t.Fatal("single entry")
	}
	one.Get(2) // already head
	one.Clear()
	if one.Len() != 0 || one.head != nil || one.tail != nil {
		t.Fatal("clear")
	}
	// Removing the middle and the tail keeps the list consistent.
	m := newLRU[int, int](10, 100)
	for i := range 5 {
		m.Add(i, i, 1)
	}
	m.Remove(2)
	m.Remove(0)
	m.Get(1)
	var order []int
	for it := m.head; it != nil; it = it.next {
		order = append(order, it.val)
	}
	if !slices.Equal(order, []int{1, 4, 3}) {
		t.Fatalf("order %v", order)
	}
}

func TestTextureKeyScale(t *testing.T) {
	r := imageRequest{Path: "/p", W: 100, H: 50, Scale: 2, Fit: fitContain, Anim: true}
	if k := r.key(); k != (textureKey{Path: "/p", W: 200, H: 100, Fit: fitContain, Anim: true}) {
		t.Fatalf("key %+v", k)
	}
	r.Scale = 0
	if k := r.key(); k.W != 100 || k.H != 50 {
		t.Fatalf("scale 0: %+v", k)
	}
}

func TestStickerBudget(t *testing.T) {
	b := newAnimBudget(2)
	if !b.acquire() || !b.acquire() || b.acquire() {
		t.Fatal("budget of 2")
	}
	if b.inUse() != 2 {
		t.Fatal(b.inUse())
	}
	b.release()
	if !b.acquire() {
		t.Fatal("slot not freed")
	}
	b.release()
	b.release()
	b.release() // never below zero
	if b.inUse() != 0 {
		t.Fatal(b.inUse())
	}
	if newAnimBudget(-1).acquire() {
		t.Fatal("negative budget")
	}
	// Concurrent use stays within the cap.
	c := newAnimBudget(4)
	var wg sync.WaitGroup
	var mu sync.Mutex
	peak := 0
	for range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if c.acquire() {
				mu.Lock()
				peak = max(peak, c.inUse())
				mu.Unlock()
				c.release()
			}
		}()
	}
	wg.Wait()
	if peak > 4 || c.inUse() != 0 {
		t.Fatalf("peak %d, in use %d", peak, c.inUse())
	}
	if stickerBudget.max != stickerMaxAnimating {
		t.Fatal("shared budget size")
	}
}

func TestStickerLoops(t *testing.T) {
	for in, want := range map[int]int{0: 3, 1: 1, 2: 2, 3: 3, 10: 3, -1: 3} {
		if got := stickerLoops(in); got != want {
			t.Errorf("stickerLoops(%d) = %d", in, got)
		}
	}
}

func TestAnimPosition(t *testing.T) {
	ms := time.Millisecond
	d := []time.Duration{100 * ms, 200 * ms, 100 * ms} // loop 400 ms
	cases := []struct {
		at    time.Duration
		loops int
		frame int
		done  bool
	}{
		{-ms, 3, 0, false},
		{0, 3, 0, false},
		{99 * ms, 3, 0, false},
		{100 * ms, 3, 1, false},
		{299 * ms, 3, 1, false},
		{300 * ms, 3, 2, false},
		{400 * ms, 3, 0, false},
		{1150 * ms, 3, 2, false},
		{1200 * ms, 3, 0, true},
		{5 * time.Second, 3, 0, true},
		{5*time.Second + 350*ms, 0, 1, false}, // infinite
	}
	for _, c := range cases {
		if f, done := animPosition(d, c.at, c.loops); f != c.frame || done != c.done {
			t.Errorf("at %v loops %d: %d/%v, want %d/%v", c.at, c.loops, f, done, c.frame, c.done)
		}
	}
	if f, done := animPosition(nil, time.Second, 3); f != 0 || !done {
		t.Fatal("no frames")
	}
	if f, done := animPosition([]time.Duration{0, -ms}, time.Second, 3); f != 0 || !done {
		t.Fatal("zero total")
	}
	// Negative delays count as zero.
	if f, _ := animPosition([]time.Duration{-ms, 10 * ms}, 5*ms, 3); f != 1 {
		t.Fatalf("negative delay frame %d", f)
	}
}
