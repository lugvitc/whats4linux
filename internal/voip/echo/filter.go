package echo

import "math"

const (
	filterBlocks = 22 // 200 ms of echo and what is needed before its start
	filterAhead  = 1  // blocks before the start that was found
	// farSilence is the power of a bin (as transformed) below which the
	// speaker counts as silent: -70 dB of full scale.
	farSilence = 1e-7 * fftSize * fftSize / bins
	// filterMemory: what was learned becomes doubtful slowly, as rooms change.
	filterMemory = 0.998 * 0.998

	doubtAtStart = 0.1  // squared error of a tap that nothing is known about
	doubtFade    = 0.8  // the same for the next block: late echoes are weaker
	noiseFollow  = 0.2  // per block
	judgeFollow  = 0.05 // per block
	judgeBlocks  = 20   // before the first judgement
)

// echoFilter predicts the echo in the microphone from what was played: a
// partitioned block Kalman filter in the frequency domain (Enzner and Vary 2006,
// Kuech et al. 2014). doubt is the expected squared error of each tap: it sets
// the step, large at first and small once a tap is known or while something
// other than the echo is heard.
type echoFilter struct {
	taps  [filterBlocks]spectrum // by lag
	doubt [filterBlocks][bins]float64
	base  int64 // the newest lag
	ready bool

	noise [bins]float64 // power of what is no echo

	// See judge.
	own, heard, search float64
	judged             int
	worked             bool
	hope               float64 // lowers the doubt at the start, and so the steps
	lost               bool    // the echo has to be looked for again
	changed            bool    // what was usual is no longer
}

func (f *echoFilter) forget() { *f = echoFilter{hope: 1} }

// moveTo makes the filter cover an echo that begins at lag.
func (f *echoFilter) moveTo(lag int64) {
	if want := lag + filterAhead; !f.ready || want > f.base || want < f.base-3 {
		f.hope = 1
		f.shift(want)
	}
}

func (f *echoFilter) clearSlot(lag int64) {
	f.taps[slot(lag, filterBlocks)] = spectrum{}
	f.doubtSlot(lag)
}

// doubtSlot makes the tap learn as fast as a new one.
func (f *echoFilter) doubtSlot(lag int64) {
	doubt := f.hope * doubtAtStart * math.Pow(doubtFade, float64(max(0, f.base-lag)))
	at := &f.doubt[slot(lag, filterBlocks)]
	for k := range at {
		at[k] = doubt
	}
}

func (f *echoFilter) shift(base int64) {
	if !f.ready || base-f.base >= filterBlocks || f.base-base >= filterBlocks {
		f.base, f.ready = base, true
		for i := range int64(filterBlocks) {
			f.clearSlot(base - i)
		}
	}
	for f.base < base {
		f.base++
		f.clearSlot(f.base)
	}
	for f.base > base {
		f.clearSlot(f.base)
		f.base--
	}
}

// run predicts the echo in mic and learns from the difference.
func (f *echoFilter) run(c *Canceller, mic, echo *[Block]float64) {
	if !f.ready {
		f.shift(c.lead.top)
	}
	var sum spectrum
	var load [bins]float64
	far := 0.0
	for i := range int64(filterBlocks) {
		x := c.speaker(f.base - i)
		if x == nil {
			continue
		}
		at := slot(f.base-i, filterBlocks)
		taps, doubt := &f.taps[at], &f.doubt[at]
		for k, v := range x {
			p := abs2(v)
			far += p
			sum[k] += v * taps[k]
			load[k] += p * doubt[k]
		}
	}
	if far < farSilence*bins {
		return
	}
	var buf [fftSize]float64
	c.fft.inverse(&buf, &sum)
	copy(echo[:], buf[Block:])
	buf = [fftSize]float64{}
	for i, v := range mic {
		buf[Block+i] = v - echo[i]
	}
	var miss spectrum
	c.fft.forward(&miss, &buf)
	var step [bins]float64
	for k, v := range miss {
		p := abs2(v)
		f.noise[k] += noiseFollow * (p - f.noise[k])
		step[k] = 1 / (0.5*load[k] + max(p, f.noise[k]) + 1e-9)
	}
	f.update(c, &miss, &step)
	f.judge(&miss, c.search.heard, c.search.missed)
}

// update is the Kalman step.
func (f *echoFilter) update(c *Canceller, miss *spectrum, step *[bins]float64) {
	for i := range int64(filterBlocks) {
		x := c.speaker(f.base - i)
		if x == nil {
			continue
		}
		at := slot(f.base-i, filterBlocks)
		taps, doubt := &f.taps[at], &f.doubt[at]
		var change spectrum
		for k, v := range x {
			g := doubt[k] * step[k]
			change[k] = complex(g, 0) * miss[k] * complex(real(v), -imag(v))
			doubt[k] = filterMemory*(1-0.5*g*abs2(v))*doubt[k] + (1-filterMemory)*abs2(taps[k])
		}
		// Only the first half may have an answer: the rest would be the
		// wrapped end of the convolution.
		var buf [fftSize]float64
		c.fft.inverse(&buf, &change)
		clear(buf[Block:])
		c.fft.forward(&change, &buf)
		for k, v := range change {
			taps[k] += v
		}
	}
}

// judge compares the error of the last moments with what the microphone heard
// and with the error of the search, in the bins that the search looks at. The
// Kalman filter is slow to doubt what it was sure of, when somebody moves the
// laptop or the devices change their buffers; the search learns all the time.
func (f *echoFilter) judge(miss *spectrum, heard, search float64) {
	own := 0.0
	for _, v := range miss[searchLow:searchHigh] {
		own += abs2(v)
	}
	f.own += judgeFollow * (own - f.own)
	// Half of them: miss is made of one block, the others of two.
	f.heard += judgeFollow * (heard/2 - f.heard)
	f.search += judgeFollow * (search/2 - f.search)
	if f.judged++; f.judged < judgeBlocks {
		return
	}
	f.worked = f.worked || f.own < 0.5*f.heard
	switch {
	case f.own > 1.4*f.heard: // it adds an echo instead of taking one away
		f.hope *= 0.1
		if f.worked {
			f.hope = 1 // there is something to learn
		}
		f.hope = max(f.hope, 0.001)
		f.worked, f.lost = false, true
		for i := range int64(filterBlocks) {
			f.clearSlot(f.base - i)
		}
	case f.own > 1.5*f.search && f.search < 0.3*f.heard:
		for i := range int64(filterBlocks) {
			f.doubtSlot(f.base - i)
		}
	default:
		return
	}
	f.own, f.heard, f.search, f.judged, f.changed = 0, 0, 0, 0, true
}
