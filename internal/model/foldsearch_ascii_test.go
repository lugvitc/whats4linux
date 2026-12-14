package model

import (
	"math/rand/v2"
	"strings"
	"testing"
)

// The ASCII fast path of FoldSearch gives exactly the full Unicode fold
// (foldSearchSlow): every single ASCII byte, then random ASCII strings
// (control bytes, punctuation and both cases included).
func TestFoldSearchASCIIMatchesSlowPath(t *testing.T) {
	for c := 0; c < 0x80; c++ {
		s := string(rune(c))
		if got, want := FoldSearch(s), foldSearchSlow(s); got != want {
			t.Fatalf("byte %#x: fast %q, slow %q", c, got, want)
		}
	}
	rng := rand.New(rand.NewPCG(1, 2))
	for i := 0; i < 5000; i++ {
		b := make([]byte, rng.IntN(64))
		for k := range b {
			b[k] = byte(rng.IntN(0x80))
		}
		s := string(b)
		if got, want := FoldSearch(s), foldSearchSlow(s); got != want {
			t.Fatalf("%q: fast %q, slow %q", s, got, want)
		}
	}
	// Non-ASCII anywhere takes the full fold.
	for _, s := range []string{"ABCÉ", "Kelvin", "x\xff", strings.Repeat("A", 100) + "ß"} {
		if got, want := FoldSearch(s), foldSearchSlow(s); got != want {
			t.Fatalf("%q: %q, want %q", s, got, want)
		}
	}
}

// An all-ASCII lower-case input is returned without copying.
func TestFoldSearchASCIINoAlloc(t *testing.T) {
	s := "already lower case 123"
	if n := testing.AllocsPerRun(100, func() { _ = FoldSearch(s) }); n != 0 {
		t.Fatalf("%v allocations for lower-case ASCII", n)
	}
}

func BenchmarkFoldSearchASCII(b *testing.B) {
	for b.Loop() {
		_ = FoldSearch("Some Contact Name")
	}
}

func BenchmarkFoldSearchSlowASCII(b *testing.B) {
	for b.Loop() {
		_ = foldSearchSlow("Some Contact Name")
	}
}
