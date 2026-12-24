package gtkui

import (
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

// The picture keeps its shape, fills the card's width or the height limit,
// and never needs more than it gets.
func TestCallVideoFit(t *testing.T) {
	for _, c := range []struct {
		w, h, boxW, boxH, limit int
		wantW, wantH            int
	}{
		{1280, 720, 320, 1000, 280, 320, 180},             // landscape: the card's width
		{640, 480, 320, 1000, 280, 320, 240},              // 4:3
		{720, 1280, 320, 1000, 280, 158, 280},             // portrait: the height limit
		{720, 1280, 320, 100, 280, 56, 100},               // a low window
		{1280, 720, 320, 90, 280, 160, 90},                //
		{500, 500, 320, 1000, 280, 280, 280},              // square
		{1280, 720, 320, 1000, 0, 320, 180},               // no limit
		{160, 120, 640, 1000, 280, 373, 280},              // small frames are enlarged
		{4000, 10, 320, 1000, 280, 320, 1},                // never thinner than a pixel
		{10, 4000, 320, 1000, 280, 1, 280},                //
		{16384, 16384, 100000, 100000, 0, 100000, 100000}, // no overflow
		{0, 720, 320, 100, 280, 0, 0},
		{1280, 0, 320, 100, 280, 0, 0},
		{1280, 720, 0, 100, 280, 0, 0},
		{1280, 720, 320, 0, 280, 0, 0},
		{-1, -1, 320, 100, 280, 0, 0},
	} {
		if w, h := callVideoFit(c.w, c.h, c.boxW, c.boxH, c.limit); w != c.wantW || h != c.wantH {
			t.Errorf("%dx%d in %dx%d (limit %d): %dx%d, want %dx%d", c.w, c.h, c.boxW, c.boxH, c.limit, w, h, c.wantW, c.wantH)
		}
	}
}

func TestCallVideoReduce(t *testing.T) {
	for _, c := range []struct{ w, h, shownW, shownH, want int }{
		{1280, 720, 320, 180, 4},
		{1280, 720, 321, 181, 3}, // never enlarged again
		{1280, 720, 640, 360, 2},
		{1280, 720, 700, 394, 1},
		{160, 120, 320, 240, 1},
		{1280, 720, 0, 0, 1},
		{1280, 720, 320, -1, 1},
		{8000, 8000, 10, 10, 16}, // the most the sums hold
	} {
		if got := callVideoReduce(c.w, c.h, c.shownW, c.shownH); got != c.want {
			t.Errorf("%dx%d shown at %dx%d: %d, want %d", c.w, c.h, c.shownW, c.shownH, got, c.want)
		}
	}
}

func TestCallFrameValid(t *testing.T) {
	px := func(n int) []byte { return make([]byte, n*4) }
	for _, c := range []struct {
		name string
		f    model.VideoFrame
		want bool
	}{
		{"whole", model.VideoFrame{Data: px(6), Width: 3, Height: 2}, true},
		{"longer", model.VideoFrame{Data: px(7), Width: 3, Height: 2}, true},
		{"short", model.VideoFrame{Data: px(6)[:23], Width: 3, Height: 2}, false},
		{"empty", model.VideoFrame{}, false},
		{"no data", model.VideoFrame{Width: 3, Height: 2}, false},
		{"no width", model.VideoFrame{Data: px(6), Height: 2}, false},
		{"negative", model.VideoFrame{Data: px(6), Width: -3, Height: -2}, false},
		{"overflowing", model.VideoFrame{Data: px(6), Width: 1 << 31, Height: 1 << 31}, false},
	} {
		if got := callFrameValid(c.f); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}
