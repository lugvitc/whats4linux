package echo

import "testing"

func TestLeadIsTheLargestOfTheLastSeconds(t *testing.T) {
	var l leadMeter
	l.forget()
	if l.note(5, 0); l.known {
		t.Fatal("known before anything was played")
	}
	for i := range int64(250) { // buffers of 17 blocks
		l.note(10-i%17, i+1)
		if l.top != 10 {
			t.Fatalf("block %d: %d, want 10", i, l.top)
		}
	}
	for i := range int64(200) { // 50 ms were lost
		l.note(5-i%17, i+1)
	}
	if l.top != 5 {
		t.Errorf("%d two seconds after a change, want 5", l.top)
	}
	if l.note(9, 1); l.top != 9 {
		t.Errorf("%d, want a larger one at once", l.top)
	}
}

func TestSlot(t *testing.T) {
	seen := map[int]bool{}
	for lag := int64(-9); lag < 13; lag++ {
		i := slot(lag, 22)
		if i < 0 || i >= 22 || seen[i] {
			t.Errorf("lag %d is slot %d", lag, i)
		}
		seen[i] = true
	}
}

// What was learned stays with its lag when newer ones come into reach.
func TestSearchMoves(t *testing.T) {
	var s delaySearch
	s.moveTo(0)
	mark := func(lag int64) *complex128 { return &s.taps[slot(lag, searchBlocks)][0] }
	*mark(-10) = 1
	s.moveTo(20)
	if *mark(-10) != 1 || *mark(20) != 0 {
		t.Error("lost after a move to newer lags")
	}
	s.moveTo(-5)
	if *mark(-10) != 1 || s.top != -5 {
		t.Error("lost after a move to older lags")
	}
	s.moveTo(-11)
	if *mark(-10) != 0 {
		t.Error("kept although out of reach")
	}
	*mark(-20) = 1
	s.moveTo(1000)
	if s.taps != [searchBlocks][searchBins]complex128{} {
		t.Error("something is left after a jump")
	}
}

func TestFilterMoves(t *testing.T) {
	var f echoFilter
	f.forget()
	mark := func(lag int64) *complex128 { return &f.taps[slot(lag, filterBlocks)][0] }
	f.moveTo(-10)
	if f.base != -10+filterAhead {
		t.Fatalf("begins at %d", f.base)
	}
	*mark(-15) = 1
	f.moveTo(-12) // near enough
	if f.base != -10+filterAhead {
		t.Errorf("moved to %d for nothing", f.base)
	}
	f.moveTo(-8)
	if f.base != -8+filterAhead || *mark(-15) != 1 {
		t.Errorf("base %d, tap %v", f.base, *mark(-15))
	}
	f.moveTo(-14)
	if f.base != -14+filterAhead || *mark(-15) != 1 {
		t.Errorf("base %d, tap %v", f.base, *mark(-15))
	}
	f.moveTo(-60)
	if f.taps != [filterBlocks]spectrum{} {
		t.Error("something is left after a jump")
	}
}
