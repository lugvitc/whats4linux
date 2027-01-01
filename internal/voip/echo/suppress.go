package echo

import "math"

// window is applied twice, before and after: overlapped by half, the squares add
// up to 1.
var window = func() (w [fftSize]float64) {
	for i := range w {
		w[i] = math.Sin(math.Pi * (float64(i) + 0.5) / fftSize)
	}
	return w
}()

const (
	bands = 16
	// echoFade: reverberation outlives the filter; it loses 1.2 dB per block in
	// an ordinary room.
	echoFade = 0.76
	// leakMargin: how much more than usual of the echo may be left.
	leakMargin = 4.0
	leakLow    = 1e-3
	leakUp     = 1.01 // per block
	leakDown   = 1.04
	echoFloor  = 0.01 // the echo's rest is lowered by 40 dB

	trustFollow    = 0.03 // per block
	trustFollowNow = 0.3
	trustNow       = 1.5

	noiseFloor     = 0.25 // noise is lowered by 12 dB
	noiseWindows   = 12
	noiseWindow    = 20 // blocks
	noiseSmooth    = 0.4
	noiseBias      = 2.2  // the smallest value of a noise is that much below its mean
	noiseInaudible = 5e-6 // of a bin: -75 dB of full scale altogether
	keepOld        = 0.95
)

// bandOf puts the bins into bands as wide as the ear's.
var bandOf = func() (b [bins]int) {
	for k := range b {
		hz := float64(k) * 50
		b[k] = min(bands-1, int(bands*math.Log(1+hz/600)/math.Log(1+8000.0/600)))
	}
	return b
}()

// suppressor lowers what the filter left of the echo, and steady noise. Without
// either it changes nothing.
type suppressor struct {
	mic, echo [fftSize]float64 // the block before and the current one
	tail      [Block]float64
	out       [Block]float64

	match, size       [bands]float64 // see trust
	matchNow, sizeNow [bands]float64
	hold              [bins]float64      // the echo as predicted, fading
	leak              [bands + 1]float64 // the part of it that is left; the last is for all bands
	echoKept          [bins]float64      // what passed the echo part last time
	open              float64            // the gain for all bins last time

	noise noiseMeter
	voice [bins]float64 // what passed the noise part last time
}

func (s *suppressor) forget() {
	*s = suppressor{}
	s.open = 1
	s.relearn()
	for b := range s.size {
		s.match[b], s.size[b] = 1e-3, 1e-3
	}
	s.noise.forget()
}

// relearn starts with caution again: the way of the echo changed.
func (s *suppressor) relearn() {
	for b := range s.leak {
		s.leak[b] = 1
	}
}

// run returns mic without echo and noise, one block late.
func (s *suppressor) run(f *fft, mic, echo *[Block]float64) *[Block]float64 {
	copy(s.mic[Block:], mic[:])
	copy(s.echo[Block:], echo[:])
	var clean, gone [fftSize]float64
	for i := range clean {
		gone[i] = s.echo[i] * window[i]
		clean[i] = s.mic[i] * window[i]
	}
	var e, y spectrum
	f.forward(&e, &clean)
	f.forward(&y, &gone)
	s.trust(&e, &y)
	var level, gain [bins]float64
	for k, v := range e {
		level[k] = abs2(v)
		gain[k] = 1
	}
	s.echoGain(&gain, &level, &y)
	s.noiseGain(&gain, &level)
	for k := range e {
		e[k] *= complex(gain[k], 0)
	}
	f.inverse(&clean, &e)
	for i := range s.out {
		s.out[i] = s.tail[i] + clean[i]*window[i]
		s.tail[i] = clean[Block+i] * window[Block+i]
	}
	copy(s.mic[:Block], s.mic[Block:])
	copy(s.echo[:Block], s.echo[Block:])
	return &s.out
}

// wiener is the gain for a sound of power level with unwanted in it; kept is
// what passed last time and is replaced. Leaning on it keeps single bins from
// flickering, which sounds like water.
func wiener(level, unwanted float64, kept *float64) float64 {
	if unwanted <= 0 {
		*kept = level
		return 1
	}
	ratio := keepOld**kept/unwanted + (1-keepOld)*max(level/unwanted-1, 0)
	g := ratio / (1 + ratio)
	*kept = g * g * level
	return g
}

// trust takes echo out of mic as far as the past shows that it is in there: with
// headphones the filter has nothing to learn, and predicts noise. The last
// moments count too, for when the echo is suddenly gone.
func (s *suppressor) trust(mic, echo *spectrum) {
	var match, size, part [bands]float64
	for k, v := range echo {
		b := bandOf[k]
		match[b] += real(v)*real(mic[k]) + imag(v)*imag(mic[k])
		size[b] += abs2(v)
	}
	for b := range part {
		if size[b] > noiseInaudible {
			s.match[b] += trustFollow * (match[b] - s.match[b])
			s.size[b] += trustFollow * (size[b] - s.size[b])
		}
		s.matchNow[b] += trustFollowNow * (match[b] - s.matchNow[b])
		s.sizeNow[b] += trustFollowNow * (size[b] - s.sizeNow[b])
		part[b] = min(1, s.match[b]/s.size[b], trustNow*s.matchNow[b]/(s.sizeNow[b]+1e-12))
		part[b] = max(0, part[b])
	}
	for k, v := range echo {
		v *= complex(part[bandOf[k]], 0)
		echo[k] = v
		mic[k] -= v
	}
}

// echoGain lowers the bins in which not much more is heard than what the filter
// usually leaves of the echo, and all of them if that is true for the whole.
func (s *suppressor) echoGain(gain, level *[bins]float64, echo *spectrum) {
	var left, was [bands + 1]float64
	for k, v := range echo {
		s.hold[k] = max(abs2(v), echoFade*s.hold[k])
		b := bandOf[k]
		left[b] += level[k]
		was[b] += s.hold[k]
		left[bands] += level[k]
		was[bands] += s.hold[k]
	}
	if was[bands] < noiseInaudible*bins {
		s.hold, s.echoKept, s.open = [bins]float64{}, *level, 1
		return
	}
	for b := range s.leak {
		// More often below than above: while somebody speaks here more is
		// left, but nobody speaks all the time.
		switch {
		case was[b] < noiseInaudible:
		case left[b] > s.leak[b]*was[b]:
			s.leak[b] = min(1, s.leak[b]*leakUp)
		default:
			s.leak[b] = max(leakLow, s.leak[b]/leakDown)
		}
	}
	all := left[bands] / (leakMargin * s.leak[bands] * was[bands])
	all *= all
	s.open = max(all/(1+all), 0.7*s.open)
	for k := range gain {
		g := wiener(level[k], leakMargin*s.leak[bandOf[k]]*s.hold[k], &s.echoKept[k])
		gain[k] = max(echoFloor, g*s.open)
	}
}

func (s *suppressor) noiseGain(gain, level *[bins]float64) {
	s.noise.learn(level)
	for k := range gain {
		n := s.noise.level[k]
		if n < noiseInaudible {
			n = 0
		}
		gain[k] *= max(noiseFloor, wiener(gain[k]*gain[k]*level[k], n, &s.voice[k]))
	}
}

// noiseMeter follows the steady noise: the smallest level of each bin in the
// last seconds. Between words and syllables only the noise is left.
type noiseMeter struct {
	level  [bins]float64
	smooth [bins]float64
	least  [noiseWindows][bins]float64
	at, n  int
	begun  bool
}

func (m *noiseMeter) forget() { *m = noiseMeter{} }

func (m *noiseMeter) learn(level *[bins]float64) {
	if !m.begun {
		m.begun = true
		m.smooth = *level
		for i := range m.least {
			m.least[i] = *level
		}
	}
	cur := &m.least[m.at]
	for k := range level {
		// A bin and its neighbours say it as well as many blocks would, and
		// faster: the gaps in speech are short.
		near := level[max(0, k-2):min(bins, k+3)]
		sum := 0.0
		for _, v := range near {
			sum += v
		}
		m.smooth[k] += noiseSmooth * (sum/float64(len(near)) - m.smooth[k])
		cur[k] = min(cur[k], m.smooth[k])
	}
	for k := range m.level {
		low := cur[k]
		for i := range m.least {
			low = min(low, m.least[i][k])
		}
		m.level[k] = noiseBias * low
	}
	if m.n++; m.n == noiseWindow {
		m.n, m.at = 0, (m.at+1)%noiseWindows
		m.least[m.at] = m.smooth
	}
}
