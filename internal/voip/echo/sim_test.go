package echo

import (
	"math"
	"math/rand/v2"
)

const testRate = 16000

// testVoice makes a signal that behaves like speech where it matters here:
// voiced sounds with a moving pitch and changing formants, hissing consonants,
// syllables and pauses. rms is its level while somebody speaks.
func testVoice(seed uint64, seconds, rms float64) []float64 {
	rng := rand.New(rand.NewPCG(seed, 77))
	n := int(seconds * testRate)
	out := make([]float64, n)
	vowels := [][3]float64{{730, 1090, 2440}, {270, 2290, 3010}, {300, 870, 2240}, {530, 1840, 2480}, {570, 840, 2410}, {490, 1350, 1690}}
	base := 95 + 110*rng.Float64()
	phase, pitch := 0.0, base
	var res [3]testResonator
	var lowpass, before float64
	for at := 0; at < n; {
		length := int((0.12 + 0.18*rng.Float64()) * testRate)
		hiss := rng.Float64() < 0.25
		if hiss {
			length /= 2
		}
		if rng.Float64() < 0.13 {
			at += int((0.15 + 0.35*rng.Float64()) * testRate) // breath
		}
		vowel := vowels[rng.IntN(len(vowels))]
		target := base * (0.8 + 0.5*rng.Float64())
		loud := 0.5 + 0.7*rng.Float64()
		for i := 0; i < length && at < n; i, at = i+1, at+1 {
			env := loud * math.Sin(math.Pi*float64(i)/float64(length))
			if hiss {
				v := rng.NormFloat64()
				out[at] += 0.25 * env * (v - before)
				before = v
				continue
			}
			pitch += (target - pitch) / 1200
			phase += pitch * (1 + 0.004*rng.NormFloat64()) / testRate
			pulse := 0.0
			if phase >= 1 {
				phase--
				pulse = 1
			}
			lowpass += 0.25 * (pulse + 0.01*rng.NormFloat64() - lowpass)
			v := 0.0
			for f := range res {
				v += res[f].step(lowpass, vowel[f], 60+40*float64(f)) / float64(f+1)
			}
			out[at] += 40 * env * v
		}
	}
	scale := rms / math.Sqrt(testPower(testLoud(out)))
	for i := range out {
		out[i] = math.Tanh(out[i] * scale)
	}
	return out
}

type testResonator struct{ a, b float64 }

func (r *testResonator) step(x, freq, width float64) float64 {
	p := math.Exp(-math.Pi * width / testRate)
	v := (1-p)*x + 2*p*math.Cos(2*math.Pi*freq/testRate)*r.a - p*p*r.b
	r.a, r.b = v, r.a
	return v
}

// testLoud is x without its pauses.
func testLoud(x []float64) []float64 {
	limit := testPower(x) / 100
	var out []float64
	for len(x) >= Block {
		if testPower(x[:Block]) > limit {
			out = append(out, x[:Block]...)
		}
		x = x[Block:]
	}
	return out
}

func testPower(x []float64) float64 {
	sum := 1e-30
	for _, v := range x {
		sum += v * v
	}
	return sum / float64(len(x)+1)
}

func testDB(ratio float64) float64 { return 10 * math.Log10(ratio) }

func testNoise(seed uint64, n int, rms float64) []float64 {
	rng := rand.New(rand.NewPCG(seed, 5))
	out := make([]float64, n)
	low := 0.0
	for i := range out {
		v := rng.NormFloat64()
		low += 0.3 * (v - low) // rather a fan than hiss
		out[i] = low
	}
	scale := rms / math.Sqrt(testPower(out))
	for i := range out {
		out[i] *= scale
	}
	return out
}

// testRoom is the way from what the speaker is given to the microphone.
type testRoom struct {
	delay float64 // ms: buffers of the devices, and the air
	gain  float64 // level at the microphone
	rt60  float64 // seconds until the reverberation is down by 60 dB
	drive float64 // distortion of the loudspeaker, 0: none
	ppm   float64 // how much faster the microphone's clock runs
	seed  uint64
}

// impulse is the room's answer to a click.
func (r testRoom) impulse() []float64 {
	rng := rand.New(rand.NewPCG(r.seed, 9))
	n := max(int(r.rt60*testRate), 1)
	h := make([]float64, n)
	h[0] = 1
	for range 6 { // walls, desk
		if at := int((0.001 + 0.02*rng.Float64()) * testRate); at < n {
			h[at] += (rng.Float64() - 0.5) * 1.2
		}
	}
	for i := 80; i < n; i++ {
		h[i] += 0.06 * rng.NormFloat64() * math.Pow(10, -3*float64(i)/float64(n))
	}
	sum := 0.0
	for _, v := range h {
		sum += v * v
	}
	for i := range h {
		h[i] *= r.gain / math.Sqrt(sum)
	}
	return h
}

// echo is what the microphone hears of far.
func (r testRoom) echo(far []float64) []float64 {
	driven := make([]float64, len(far))
	low, high := 0.0, 0.0
	for i, v := range far {
		if r.drive > 0 {
			v = (math.Tanh(r.drive*v+0.1*r.drive) - math.Tanh(0.1*r.drive)) / r.drive
		}
		low += 0.75 * (v - low) // small speakers have neither treble nor bass
		high += 0.06 * (low - high)
		driven[i] = low - high
	}
	wet := testConvolve(driven, r.impulse())
	out := make([]float64, len(far))
	for n := range out {
		at := float64(n)*(1+r.ppm*1e-6) - r.delay*testRate/1000
		if i := int(math.Floor(at)); i >= 1 && i+2 < len(wet) {
			out[n] = testCubic(wet[i-1], wet[i], wet[i+1], wet[i+2], at-float64(i))
		}
	}
	return out
}

// testConvolve filters x with h, a block at a time.
func testConvolve(x, h []float64) []float64 {
	f := newFFT()
	parts := make([]spectrum, (len(h)+Block-1)/Block)
	for p := range parts {
		var buf [fftSize]float64
		copy(buf[:Block], h[p*Block:])
		f.forward(&parts[p], &buf)
	}
	past := make([]spectrum, len(parts))
	out := make([]float64, len(x))
	var buf, back [fftSize]float64
	for m := 0; (m+1)*Block <= len(x); m++ {
		copy(buf[:Block], buf[Block:])
		copy(buf[Block:], x[m*Block:])
		f.forward(&past[m%len(past)], &buf)
		var sum spectrum
		for p := range min(m+1, len(parts)) {
			for k, v := range past[(m-p)%len(past)] {
				sum[k] += v * parts[p][k]
			}
		}
		f.inverse(&back, &sum)
		copy(out[m*Block:], back[Block:])
	}
	return out
}

func testCubic(a, b, c, d, t float64) float64 {
	if t == 0 {
		return b
	}
	return b + t/2*(c-a+t*(2*a-5*b+4*c-d+t*(3*(b-c)+d-a)))
}

func testAdd(parts ...[]float64) []float64 {
	out := make([]float64, len(parts[0]))
	for _, p := range parts {
		for i := range p {
			out[i] += p[i]
		}
	}
	return out
}

func testFloats(x []float64, clip float64) []float32 {
	out := make([]float32, len(x))
	for i, v := range x {
		if clip > 0 {
			v = max(-clip, min(clip, v))
		}
		out[i] = float32(v)
	}
	return out
}

// testSub is a without b.
func testSub(a, b []float64) []float64 {
	out := make([]float64, len(a))
	for i := range a {
		out[i] = a[i] - b[i]
	}
	return out
}

// testRun plays far and records mic as two devices would, in buffers of play
// and rec samples, and returns what is sent; index i belongs to mic[i].
func testRun(c *Canceller, far, mic []float64, clip float64, play, rec int) []float64 {
	f, m := testFloats(far, 0), testFloats(mic, clip)
	m = append(m, make([]float32, Delay)...) // to hear the end
	var out []float32
	played := 0
	for at := 0; at < len(m); at += rec {
		to := min(at+rec, len(m))
		for played < to && played < len(f) {
			n := min(play, len(f)-played)
			c.Played(f[played : played+n])
			played += n
		}
		out = c.Process(out, m[at:to])
	}
	res := make([]float64, len(mic))
	for i := range res {
		if j := i + Delay; j < len(out) {
			res[i] = float64(out[j])
		}
	}
	return res
}

func testPart(x []float64, from, to float64) []float64 {
	return x[int(from*testRate):min(len(x), int(to*testRate))]
}

// testSNR compares got with want.
func testSNR(want, got []float64) float64 {
	return testDB(testPower(want) / testPower(testSub(got, want)))
}
