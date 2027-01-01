// Package echo cleans what the microphone records during a call: it takes out
// what the loudspeaker plays, so that the others do not hear themselves, and
// lowers steady noise.
//
// The way from the speaker to the microphone is learned as a filter for blocks
// of 10 ms in the frequency domain (filter.go; a Kalman filter, which lowers its
// own step while somebody speaks into the microphone). Where in the past of the
// loudspeaker it has to look is found by delay.go. What the filter leaves,
// because loudspeakers distort and rooms change, is lowered by suppress.go
// together with the noise.
package echo

import (
	"math"
	"sync"
	"sync/atomic"
)

const (
	// Block is the number of samples (10 ms at 16 kHz) that are cleaned at a
	// time.
	Block = 160
	// Delay is how many samples later sound comes out of Process.
	Delay = Block

	farSamples = 1 << 15 // of the speaker, not looked at yet; 2 s
	farBlocks  = 128     // kept for the filters, 1.3 s
)

// Canceller belongs to one call. The speaker's and the microphone's threads
// may use it at the same time.
type Canceller struct {
	farMu   sync.Mutex
	far     [farSamples]float32
	written int64 // samples ever played

	reset atomic.Bool

	mu   sync.Mutex // the rest
	fft  *fft
	have int              // samples in the second half of mic
	mic  [fftSize]float64 // the block before and the current one
	now  int64            // number of the current block of the microphone

	past     [farBlocks]spectrum // by number of the speaker's block
	heard    int64               // blocks of the speaker in past, ever
	farTail  [fftSize]float64
	lead     leadMeter
	search   delaySearch
	filter   echoFilter
	suppress suppressor
	limit    limiter
}

// New returns a Canceller that knows nothing yet about the room.
func New() *Canceller {
	c := &Canceller{fft: newFFT()}
	c.forget()
	return c
}

// Reset makes it learn anew: another microphone or speaker is used from now on.
func (c *Canceller) Reset() { c.reset.Store(true) }

// Played tells what the speaker is given to play, silence included.
func (c *Canceller) Played(samples []float32) {
	c.farMu.Lock()
	defer c.farMu.Unlock()
	if over := len(samples) - farSamples; over > 0 {
		c.written += int64(over)
		samples = samples[over:]
	}
	at := int(c.written % farSamples)
	n := copy(c.far[at:], samples)
	copy(c.far[:], samples[n:])
	c.written += int64(len(samples))
}

// Process appends the cleaned sound of the microphone to dst. It comes in whole
// blocks, Delay samples late; what does not fill one waits for the next call.
func (c *Canceller) Process(dst, mic []float32) []float32 {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.reset.Swap(false) {
		c.forget()
	}
	for len(mic) > 0 {
		n := min(len(mic), Block-c.have)
		for i, v := range mic[:n] {
			c.mic[Block+c.have+i] = float64(v)
		}
		mic = mic[n:]
		if c.have += n; c.have == Block {
			c.have = 0
			dst = c.block(dst)
		}
	}
	return dst
}

func (c *Canceller) forget() {
	c.have = 0
	c.mic = [fftSize]float64{}
	c.farMu.Lock()
	c.heard = c.written / Block // what the speaker before played is of no use
	c.farMu.Unlock()
	c.past = [farBlocks]spectrum{}
	c.farTail = [fftSize]float64{}
	c.lead.forget()
	c.search.forget()
	c.filter.forget()
	c.suppress.forget()
	c.limit.forget()
}

// block cleans the block in the second half of c.mic.
func (c *Canceller) block(dst []float32) []float32 {
	cur := (*[Block]float64)(c.mic[Block:])
	if p := power(cur[:]); !(p < 1e4) { // broken: not a number, or far too loud
		*cur = [Block]float64{}
	}
	c.now++
	c.hearSpeaker()
	var echo [Block]float64
	if c.lead.known {
		var seen spectrum
		c.fft.forward(&seen, &c.mic)
		c.search.learn(c, &seen)
		if lag, ok := c.search.found(); ok {
			c.filter.moveTo(lag)
		}
		c.filter.run(c, cur, &echo)
		if c.filter.lost {
			c.filter.lost = false
			c.search.forget()
		}
		if c.filter.changed {
			c.filter.changed = false
			c.suppress.relearn()
		}
	}
	out := c.suppress.run(c.fft, cur, &echo)
	c.limit.run(out)
	copy(c.mic[:Block], cur[:])
	for _, v := range out {
		dst = append(dst, float32(v))
	}
	return dst
}

// hearSpeaker transforms the blocks that the speaker played since the last time.
func (c *Canceller) hearSpeaker() {
	for {
		c.farMu.Lock()
		ready := c.written / Block
		if ready-c.heard > farBlocks { // the microphone paused
			c.heard = ready - farBlocks
		}
		if ready == c.heard {
			c.farMu.Unlock()
			break
		}
		copy(c.farTail[:Block], c.farTail[Block:])
		at := int(c.heard * Block % farSamples)
		for i := range Block {
			v := float64(c.far[(at+i)%farSamples])
			if !(math.Abs(v) < 100) {
				v = 0
			}
			c.farTail[Block+i] = v
		}
		c.farMu.Unlock()
		c.fft.forward(&c.past[c.heard%farBlocks], &c.farTail)
		c.heard++
	}
	c.lead.note(c.heard-1-c.now, c.heard)
}

// speaker returns what was played lag blocks before (below 0) or after the
// current block of the microphone, nil when that is not known.
func (c *Canceller) speaker(lag int64) *spectrum {
	at := c.now + lag
	if at < 0 || at >= c.heard || at < c.heard-farBlocks {
		return nil
	}
	return &c.past[at%farBlocks]
}

func power(x []float64) float64 {
	sum := 0.0
	for _, v := range x {
		sum += v * v
	}
	return sum / float64(len(x))
}

func abs2(v complex128) float64 { return real(v)*real(v) + imag(v)*imag(v) }

// limiter keeps the sound below full scale without clipping it.
type limiter struct{ gain float64 }

const (
	limitLevel   = 0.9
	limitRelease = 0.02 // of the way back to 1 per block: 0.5 s
)

func (l *limiter) forget() { l.gain = 1 }

func (l *limiter) run(x *[Block]float64) {
	peak := 0.0
	for _, v := range x {
		peak = max(peak, math.Abs(v))
	}
	from := l.gain
	to := from + (1-from)*limitRelease
	if to > 0.9999 {
		to = 1
	}
	if peak*to > limitLevel {
		to = limitLevel / peak
		from = min(from, to) // at once: a ramp down would come too late
	}
	l.gain = to
	if from == 1 && to == 1 {
		return
	}
	for i := range x {
		x[i] *= from + (to-from)*float64(i)/Block
	}
}
