package gtkui

import "testing"

func TestMotionScale(t *testing.T) {
	if !(motionFast < motionBase && motionBase < motionPage) {
		t.Fatalf("durations out of order: %d %d %d", motionFast, motionBase, motionPage)
	}
	cases := []struct{ in, want uint }{
		{0, 0},
		{1, 0},
		{motionFast, 90},
		{motionBase, 120},
		{motionPage, 165},
		{400, 300},
	}
	for _, c := range cases {
		if got := motionExit(c.in); got != c.want {
			t.Errorf("motionExit(%d) = %d, want %d", c.in, got, c.want)
		}
		if c.in > 0 && motionExit(c.in) > c.in {
			t.Errorf("motionExit(%d) longer than entrance", c.in)
		}
	}
}
