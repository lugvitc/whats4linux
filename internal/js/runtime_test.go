package js

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/dop251/goja"
)

func TestRuntimeRun(t *testing.T) {
	r := New()
	val, err := r.Run("1 + 1")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !goja.IsNumber(val) || val.ToInteger() != 2 {
		t.Fatalf("Run returned %v, want 2", val)
	}
}

func TestRuntimeGlobalStatePersists(t *testing.T) {
	r := New()
	if _, err := r.Run("var counter = 40"); err != nil {
		t.Fatal(err)
	}
	val, err := r.Run("counter + 2")
	if err != nil {
		t.Fatal(err)
	}
	if val.ToInteger() != 42 {
		t.Fatalf("got %v, want 42", val)
	}
}

func TestSetFuncCallableFromJS(t *testing.T) {
	r := New()
	if err := r.SetFunc("add", func(a, b int) int { return a + b }); err != nil {
		t.Fatalf("SetFunc: %v", err)
	}
	val, err := r.Run("add(2, 3)")
	if err != nil {
		t.Fatalf("calling Go func from JS: %v", err)
	}
	if val.ToInteger() != 5 {
		t.Fatalf("add(2,3) = %v, want 5", val)
	}
}

func TestSetFuncStringRoundTrip(t *testing.T) {
	r := New()
	if err := r.SetFunc("shout", func(s string) string { return s + "!" }); err != nil {
		t.Fatal(err)
	}
	val, err := r.Run("shout('hi')")
	if err != nil {
		t.Fatal(err)
	}
	if val.String() != "hi!" {
		t.Fatalf("shout = %q, want hi!", val.String())
	}
}

func TestRunSyntaxError(t *testing.T) {
	r := New()
	if _, err := r.Run("function ("); err == nil {
		t.Fatal("expected a syntax error")
	}
}

func TestRunContextTimeout(t *testing.T) {
	r := New()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	if _, err := r.RunContext(ctx, "while (true) {}"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got err=%v, want context.DeadlineExceeded", err)
	}
	// Runtime must remain usable after interruption.
	val, err := r.Run("2 + 2")
	if err != nil {
		t.Fatalf("Run after timeout: %v", err)
	}
	if val.ToInteger() != 4 {
		t.Fatalf("got %v, want 4", val)
	}
}

func TestRunCallStackLimit(t *testing.T) {
	r := New()
	if _, err := r.Run("function boom() { return boom(); } boom();"); err == nil {
		t.Fatal("expected stack overflow error")
	}
}

func TestSetFuncErrorPropagation(t *testing.T) {
	r := New()
	sentinel := errors.New("boom")
	if err := r.SetFunc("fail", func() error { return sentinel }); err != nil {
		t.Fatalf("SetFunc: %v", err)
	}
	if _, err := r.Run("fail()"); err == nil {
		t.Fatal("expected error from Go function returning error")
	}
}

func TestRuntimeConcurrentAccess(t *testing.T) {
	r := New()
	if err := r.SetFunc("double", func(n int) int { return n * 2 }); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := r.Run("double(21)"); err != nil {
				t.Errorf("goroutine %d Run: %v", i, err)
			}
		}(i)
	}
	wg.Wait()
}
