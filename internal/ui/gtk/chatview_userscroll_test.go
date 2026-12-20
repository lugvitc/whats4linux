package gtkui

import (
	"math"
	"testing"
	"time"
)

func TestCoastVelocity(t *testing.T) {
	t0 := time.Unix(1000, 0)
	at := func(ms int) time.Time { return t0.Add(time.Duration(ms) * time.Millisecond) }
	mv := func(ms int, value float64, coasting bool) scrollMove {
		return scrollMove{at: at(ms), value: value, coasting: coasting}
	}
	cases := []struct {
		name  string
		moves []scrollMove
		now   time.Time
		want  float64
	}{
		{"none", nil, at(0), 0},
		{"one move", []scrollMove{mv(0, 100, true)}, at(1), 0},
		{"two frames up", []scrollMove{mv(0, 500, true), mv(10, 450, true)}, at(11), -5000},
		{"two frames down", []scrollMove{mv(0, 500, true), mv(20, 520, true)}, at(21), 1000},
		// The list rounds the value a millisecond after the frame's move:
		// the run's ends give the speed, not its last two moves.
		{"rounding move", []scrollMove{mv(0, 600, true), mv(7, 546.6, true), mv(14, 493.2, true), mv(15, 493, true)}, at(16), (493.0 - 600) / 0.015},
		{"newest not coasting", []scrollMove{mv(0, 500, true), mv(10, 450, false)}, at(11), 0},
		{"older not coasting ends the run", []scrollMove{mv(0, 900, false), mv(10, 500, true), mv(20, 450, true)}, at(21), -5000},
		{"only the newest coasting", []scrollMove{mv(0, 500, false), mv(10, 450, true)}, at(11), 0},
		{"stale", []scrollMove{mv(0, 500, true), mv(10, 450, true)}, at(10 + int(coastWindow/time.Millisecond) + 1), 0},
		{"old moves left out", []scrollMove{mv(0, 5000, true), mv(100, 500, true), mv(110, 450, true)}, at(111), -5000},
		{"run too short", []scrollMove{mv(0, 500, true), mv(1, 499, true)}, at(2), 0},
		{"zero time", []scrollMove{mv(0, 500, true), mv(0, 450, true)}, at(1), 0},
		{"empty slots before the run", []scrollMove{{}, {}, mv(0, 500, true), mv(10, 450, true)}, at(11), -5000},
	}
	for _, c := range cases {
		got := coastVelocity(c.moves, c.now)
		if math.Abs(got-c.want) > 0.5 {
			t.Errorf("%s: %.1f px/s, want %.1f", c.name, got, c.want)
		}
	}
}

func TestCarryStep(t *testing.T) {
	// A fling of v px/s travels v/friction px in all, however the time
	// is cut into frames.
	for _, vel := range []float64{-8000, -500, 1200} {
		for _, dt := range []float64{1.0 / 144, 1.0 / 60, 0.1} {
			total, left := 0.0, vel
			for i := 0; i < 100000 && math.Abs(left) >= 0.001; i++ {
				var d float64
				d, left = carryStep(left, dt)
				if d*vel < 0 {
					t.Fatalf("vel %v dt %v: step %v against the fling", vel, dt, d)
				}
				total += d
			}
			if want := vel / carryFriction; math.Abs(total-want) > 0.01 {
				t.Errorf("vel %v dt %v: travelled %.2f px, want %.2f", vel, dt, total, want)
			}
		}
	}
	if d, left := carryStep(0, 0.016); d != 0 || left != 0 {
		t.Errorf("no velocity: %v %v", d, left)
	}
	if d, left := carryStep(-1000, 0); d != 0 || left != -1000 {
		t.Errorf("no time: %v %v", d, left)
	}
	// After 1/friction seconds the velocity has fallen to 1/e.
	if _, left := carryStep(1000, 1/carryFriction); math.Abs(left-1000/math.E) > 0.001 {
		t.Errorf("after 1/friction s: %v", left)
	}
}
