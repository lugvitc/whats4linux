package js

import (
	"testing"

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
