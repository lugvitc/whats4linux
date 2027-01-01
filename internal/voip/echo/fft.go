package echo

import (
	"math"
	"math/bits"
	"math/cmplx"
)

const (
	fftSize = 2 * Block
	bins    = fftSize/2 + 1
	half    = fftSize / 2 // points of the complex transform behind the real one
	leaves  = half / 5    // a power of two
)

// spectrum is the first half of the transform of fftSize real samples; the
// second half mirrors it.
type spectrum [bins]complex128

// fft transforms fftSize real samples. A power of two would be simpler, but
// then blocks would not fit into the frames of a call and add delay.
type fft struct {
	buf   [half]complex128
	turns [half / 2]complex128 // e^(-2πi·k/half)
	split [half/2 + 1]complex128
}

func newFFT() *fft {
	f := &fft{}
	for k := range f.turns {
		f.turns[k] = cmplx.Rect(1, -2*math.Pi*float64(k)/half)
	}
	for k := range f.split {
		f.split[k] = cmplx.Rect(0.5, -2*math.Pi*float64(k)/fftSize-math.Pi/2)
	}
	return f
}

// forward transforms x into s.
func (f *fft) forward(s *spectrum, x *[fftSize]float64) {
	for i := range leaves {
		at := int(bits.Reverse32(uint32(i)) >> (32 - uint(bits.TrailingZeros(leaves))))
		var v [5]complex128
		for j := range v {
			n := 2 * (at + j*leaves)
			v[j] = complex(x[n], x[n+1])
		}
		dft5((*[5]complex128)(f.buf[5*i:]), &v)
	}
	f.combine()
	// Two real halves were transformed as one complex signal: part them.
	z := &f.buf
	s[0] = complex(real(z[0])+imag(z[0]), 0)
	s[half] = complex(real(z[0])-imag(z[0]), 0)
	for k := 1; k <= half/2; k++ {
		a, b := z[k], cmplx.Conj(z[half-k])
		even, odd := (a+b)/2, (a-b)*f.split[k]
		s[k] = even + odd
		s[half-k] = cmplx.Conj(even - odd)
	}
}

// inverse transforms s back into x.
func (f *fft) inverse(x *[fftSize]float64, s *spectrum) {
	// Pack the real halves again; the forward transform of the conjugate is
	// the conjugate of the inverse one.
	var z [half]complex128
	z[0] = complex(real(s[0])+real(s[half]), -(real(s[0]) - real(s[half])))
	for k := 1; k <= half/2; k++ {
		a, b := s[k], cmplx.Conj(s[half-k])
		even, odd := a+b, (a-b)*2*cmplx.Conj(f.split[k])
		z[k] = cmplx.Conj(even + odd)
		z[half-k] = even - odd
	}
	for i := range leaves {
		at := int(bits.Reverse32(uint32(i)) >> (32 - uint(bits.TrailingZeros(leaves))))
		v := [5]complex128{z[at], z[at+leaves], z[at+2*leaves], z[at+3*leaves], z[at+4*leaves]}
		dft5((*[5]complex128)(f.buf[5*i:]), &v)
	}
	f.combine()
	for n, v := range f.buf {
		x[2*n], x[2*n+1] = real(v)/fftSize, -imag(v)/fftSize
	}
}

// combine joins the transforms of 5 points in buf into one of all.
func (f *fft) combine() {
	for size := 5; size < half; size *= 2 {
		step := half / (2 * size)
		for from := 0; from < half; from += 2 * size {
			lo, hi := f.buf[from:from+size], f.buf[from+size:from+2*size]
			for k := range lo {
				t := hi[k] * f.turns[k*step]
				lo[k], hi[k] = lo[k]+t, lo[k]-t
			}
		}
	}
}

var (
	cos72, sin72   = math.Cos(2 * math.Pi / 5), math.Sin(2 * math.Pi / 5)
	cos144, sin144 = math.Cos(4 * math.Pi / 5), math.Sin(4 * math.Pi / 5)
)

func dft5(out, v *[5]complex128) {
	s1, d1 := v[1]+v[4], v[1]-v[4]
	s2, d2 := v[2]+v[3], v[2]-v[3]
	a1 := complex(real(v[0])+cos72*real(s1)+cos144*real(s2), imag(v[0])+cos72*imag(s1)+cos144*imag(s2))
	a2 := complex(real(v[0])+cos144*real(s1)+cos72*real(s2), imag(v[0])+cos144*imag(s1)+cos72*imag(s2))
	b1 := complex(sin72*imag(d1)+sin144*imag(d2), -sin72*real(d1)-sin144*real(d2))
	b2 := complex(sin144*imag(d1)-sin72*imag(d2), -sin144*real(d1)+sin72*real(d2))
	out[0] = v[0] + s1 + s2
	out[1], out[4] = a1+b1, a1-b1
	out[2], out[3] = a2+b2, a2-b2
}
