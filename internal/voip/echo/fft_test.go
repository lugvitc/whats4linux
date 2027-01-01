package echo

import (
	"math"
	"math/cmplx"
	"math/rand/v2"
	"testing"
)

func TestFFTMatchesTheDefinition(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	var x, back [fftSize]float64
	for i := range x {
		x[i] = rng.NormFloat64()
	}
	f := newFFT()
	var s spectrum
	f.forward(&s, &x)
	for k := range s {
		var want complex128
		for n, v := range x {
			want += complex(v, 0) * cmplx.Rect(1, -2*math.Pi*float64(k*n%fftSize)/fftSize)
		}
		if cmplx.Abs(s[k]-want) > 1e-9 {
			t.Fatalf("bin %d: %v, want %v", k, s[k], want)
		}
	}
	f.inverse(&back, &s)
	for i := range x {
		if math.Abs(back[i]-x[i]) > 1e-12 {
			t.Fatalf("sample %d: %v, want %v", i, back[i], x[i])
		}
	}
}

func BenchmarkFFT(b *testing.B) {
	f := newFFT()
	var x [fftSize]float64
	var s spectrum
	x[3] = 1
	for b.Loop() {
		f.forward(&s, &x)
		f.inverse(&x, &s)
	}
}
