package echo

import "math"

// The devices buffer: what the speaker is given now comes back through the
// microphone 20 to 600 ms later, and that changes when a buffer runs dry or a
// clock drifts. A lag counts blocks: the block of the speaker with the number
// now+lag, see Canceller.speaker.

// leadMeter knows the newest lag that the speaker's side delivers. Buffers of up
// to 170 ms make the raw value jump, so the largest of the last seconds counts.
type leadMeter struct {
	known     bool
	top       int64 // the newest lag
	cur, last int64 // the largest in this and in the previous second
	n         int
}

const (
	leadWindow = 100
	noLead     = math.MinInt64
)

func (l *leadMeter) forget() { *l = leadMeter{cur: noLead, last: noLead} }

func (l *leadMeter) note(lead, heard int64) {
	if heard == 0 {
		return
	}
	l.known = true
	l.cur = max(l.cur, lead)
	l.top = max(l.cur, l.last)
	if l.n++; l.n == leadWindow {
		l.n, l.last, l.cur = 0, l.cur, noLead
	}
}

const (
	searchBlocks = 64 // 640 ms
	searchLow    = 6  // bins of 50 Hz: what every speaker plays and speech has
	searchHigh   = 70
	searchBins   = searchHigh - searchLow
	searchStep   = 0.4
	searchEvery  = 5 // blocks between two looks at the result
)

// delaySearch learns a rough picture of the way from the speaker to the
// microphone, long but coarse, only to see where it begins.
type delaySearch struct {
	taps          [searchBlocks][searchBins]complex128 // by lag
	top           int64                                // the newest lag in taps
	begun         bool
	heard, missed float64 // energy of the last blocks, and of what was not predicted
	n             int
	lag           int64 // the latest finding
	same          int   // how often in a row
}

func (s *delaySearch) forget() { *s = delaySearch{} }

func slot(lag int64, n int) int { return int(((lag % int64(n)) + int64(n)) % int64(n)) }

// learn takes a block of the microphone (its transform) into account.
func (s *delaySearch) learn(c *Canceller, mic *spectrum) {
	s.moveTo(c.lead.top)
	var norm [searchBins]float64
	var miss [searchBins]complex128
	copy(miss[:], mic[searchLow:searchHigh])
	for i := range int64(searchBlocks) {
		x := c.speaker(s.top - i)
		if x == nil {
			continue
		}
		taps := &s.taps[slot(s.top-i, searchBlocks)]
		for k, v := range x[searchLow:searchHigh] {
			norm[k] += abs2(v)
			miss[k] -= v * taps[k]
		}
	}
	total := 0.0
	for k := range norm {
		total += norm[k]
	}
	if total < searchBins*searchBlocks*farSilence {
		return
	}
	s.heard, s.missed = 0, 0
	for k, v := range miss {
		s.heard += abs2(mic[searchLow+k])
		s.missed += abs2(v)
	}
	for k := range miss {
		// The error in the norm slows it down while somebody speaks here.
		miss[k] *= complex(searchStep/(norm[k]+abs2(miss[k])+total/searchBins/10), 0)
	}
	for i := range int64(searchBlocks) {
		x := c.speaker(s.top - i)
		if x == nil {
			continue
		}
		taps := &s.taps[slot(s.top-i, searchBlocks)]
		for k, v := range x[searchLow:searchHigh] {
			taps[k] += complex(real(miss[k])*real(v)+imag(miss[k])*imag(v), imag(miss[k])*real(v)-real(miss[k])*imag(v))
		}
	}
	if s.n++; s.n%searchEvery == 0 {
		s.look()
	}
}

// moveTo makes top the newest lag and forgets those that are out of reach.
func (s *delaySearch) moveTo(top int64) {
	if !s.begun || top-s.top >= searchBlocks || s.top-top >= searchBlocks {
		s.taps = [searchBlocks][searchBins]complex128{}
		s.top, s.begun = top, true
	}
	for s.top < top {
		s.top++
		s.taps[slot(s.top, searchBlocks)] = [searchBins]complex128{}
	}
	for s.top > top {
		s.taps[slot(s.top, searchBlocks)] = [searchBins]complex128{}
		s.top--
	}
}

// look finds where the echo begins.
func (s *delaySearch) look() {
	var level [searchBlocks]float64
	sum, best := 0.0, 0.0
	for i := range level {
		for _, v := range s.taps[slot(s.top-int64(i), searchBlocks)] {
			level[i] += abs2(v)
		}
		sum += level[i]
		best = max(best, level[i])
	}
	if best < 6*sum/searchBlocks || best == 0 {
		s.same = 0
		return
	}
	for i, v := range level {
		if v < best/4 {
			continue
		}
		if lag := s.top - int64(i); lag != s.lag {
			s.lag, s.same = lag, 0
		}
		s.same++
		return
	}
}

// found returns the lag at which the echo begins, once that is sure.
func (s *delaySearch) found() (lag int64, ok bool) { return s.lag, s.same >= 4 }
