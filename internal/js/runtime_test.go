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
	if !goja.IsNumber(val) {
		t.Fatalf("Run returned %v, want a number", val)
	}
}
