package backend

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

type testKeyA struct{}
type testKeyB struct{}

type counter struct {
	mu sync.Mutex
	n  int
}

func TestSessionValue(t *testing.T) {
	s := &session{}
	inits := 0
	mk := func() *counter { inits++; return &counter{} }
	a := sessionValue(s, testKeyA{}, mk)
	if again := sessionValue(s, testKeyA{}, mk); again != a || inits != 1 {
		t.Fatalf("same key: %p %p inits %d", a, again, inits)
	}
	if b := sessionValue(s, testKeyB{}, mk); b == a || inits != 2 {
		t.Fatal("distinct keys share a value")
	}
	// Plain values and string keys work too.
	if v := sessionValue(s, "m6.x", func() int { return 7 }); v != 7 {
		t.Fatalf("int value %d", v)
	}
	if v := sessionValue(s, "m6.x", func() int { return 8 }); v != 7 {
		t.Fatalf("int value replaced: %d", v)
	}
	// An interface T whose init returns nil.
	if v := sessionValue(s, "nil-iface", func() fmt.Stringer { return nil }); v != nil {
		t.Fatalf("nil interface = %v", v)
	}
	if v := sessionValue(s, "nil-iface", func() fmt.Stringer { panic("init again") }); v != nil {
		t.Fatalf("nil interface again = %v", v)
	}
	// init may use other keys (no lock held).
	nested := sessionValue(s, "outer", func() int { return sessionValue(s, "inner", func() int { return 3 }) + 1 })
	if nested != 4 {
		t.Fatalf("nested = %d", nested)
	}
	// Separate sessions keep separate state.
	if other := sessionValue(&session{}, testKeyA{}, mk); other == a {
		t.Fatal("sessions share state")
	}
	// close clears: later calls get fresh values that are not kept.
	if err := s.close(); err != nil {
		t.Fatal(err)
	}
	f1 := sessionValue(s, testKeyA{}, mk)
	f2 := sessionValue(s, testKeyA{}, mk)
	if f1 == a || f1 == f2 {
		t.Fatal("values kept after close")
	}
}

func TestSessionValuePanics(t *testing.T) {
	s := &session{}
	sessionValue(s, "k", func() int { return 1 })
	for name, f := range map[string]func(){
		"wrong type":  func() { sessionValue(s, "k", func() string { return "" }) },
		"nil session": func() { sessionValue[int](nil, "k", func() int { return 1 }) },
		"nil init":    func() { sessionValue[int](s, "k2", nil) },
		"bad key":     func() { sessionValue(s, []int{1}, func() int { return 1 }) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: no panic", name)
				}
			}()
			f()
		}()
	}
	defer func() {
		r := recover()
		if r == nil || !strings.Contains(fmt.Sprint(r), "holds int, not string") {
			t.Fatalf("wrong-type panic = %v", r)
		}
	}()
	sessionValue(s, "k", func() string { return "" })
}

func TestSessionValueConcurrent(t *testing.T) {
	s := &session{}
	var inits atomic.Int32
	const n = 64
	got := make([]*counter, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			c := sessionValue(s, testKeyA{}, func() *counter { inits.Add(1); return &counter{} })
			c.mu.Lock()
			c.n++
			c.mu.Unlock()
			got[i] = c
			if i%8 == 0 {
				_ = sessionValue(s, i, func() int { return i })
			}
		}()
	}
	close(start)
	wg.Wait()
	for i := range got {
		if got[i] != got[0] {
			t.Fatalf("goroutine %d got a different value", i)
		}
	}
	if got[0].n != n || inits.Load() < 1 {
		t.Fatalf("n %d inits %d", got[0].n, inits.Load())
	}
	// Clearing while others read is safe.
	var wg2 sync.WaitGroup
	for i := range 16 {
		wg2.Add(1)
		go func() {
			defer wg2.Done()
			if i == 7 {
				s.values.clear()
			}
			_ = sessionValue(s, testKeyB{}, func() int { return i })
		}()
	}
	wg2.Wait()
}

// Logout ends the account: the next session starts without the old values.
func TestSessionValueResetOnLogout(t *testing.T) {
	b, _ := newPairedFake(t)
	b.newSession = func() (*session, error) { return b.openTestSession(newFakeWA()) }
	old := b.cur()
	v := sessionValue(old, testKeyA{}, func() *counter { return &counter{n: 1} })
	if err := b.Logout(context.Background()); err != nil {
		t.Fatal(err)
	}
	if b.cur() == old {
		t.Fatal("session not replaced")
	}
	if nv := sessionValue(b.cur(), testKeyA{}, func() *counter { return &counter{n: 2} }); nv == v || nv.n != 2 {
		t.Fatal("new session sees the old value")
	}
	if ov := sessionValue(old, testKeyA{}, func() *counter { return &counter{n: 3} }); ov == v {
		t.Fatal("old session kept its value after close")
	}
}

// A non-comparable key panics without leaving the session's lock held.
func TestSessionValueBadKeyKeepsLockUsable(t *testing.T) {
	s := &session{}
	func() {
		defer func() { _ = recover() }()
		sessionValue(s, []int{1}, func() int { return 1 })
	}()
	if v := sessionValue(s, "ok", func() int { return 5 }); v != 5 {
		t.Fatalf("value %d", v)
	}
}

// The placeholder session before the first account never keeps values.
func TestSessionValueNoSession(t *testing.T) {
	n := 0
	mk := func() int { n++; return n }
	if a, b := sessionValue(noSession, testKeyA{}, mk), sessionValue(noSession, testKeyA{}, mk); a != 1 || b != 2 {
		t.Fatalf("noSession kept a value: %d %d", a, b)
	}
	if v, _, _ := noSession.values.lookup(testKeyA{}); v != nil {
		t.Fatal("noSession stored a value")
	}
}
