package gtkui

import "testing"

func TestParseSVGPathCache(t *testing.T) {
	d := "M0 0h10v10H0z"
	ops1, err := parseSVGPath(d)
	if err != nil {
		t.Fatalf("parseSVGPath: %v", err)
	}
	if len(ops1) == 0 {
		t.Fatal("expected ops")
	}
	ops2, err := parseSVGPath(d)
	if err != nil {
		t.Fatalf("parseSVGPath: %v", err)
	}
	if len(ops2) != len(ops1) {
		t.Fatalf("cached parse returned %d ops, want %d", len(ops2), len(ops1))
	}
	// The returned slice must be a copy so callers cannot mutate the cache.
	ops1[0].Op = 'X'
	ops3, err := parseSVGPath(d)
	if err != nil {
		t.Fatalf("parseSVGPath: %v", err)
	}
	if ops3[0].Op == 'X' {
		t.Fatal("cached slice was mutated by caller")
	}
}
