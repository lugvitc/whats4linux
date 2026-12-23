package gtkui

import (
	"math"
	"testing"
)

func TestStoryCardSize(t *testing.T) {
	for _, c := range []struct {
		name                string
		width, height, need int
		wantW, wantH        int
	}{
		// 800x600 and larger windows: the portrait card, as before.
		{"a normal window", 800, 584, 332, 370, 584},
		{"a large window", 1920, 1064, 332, 674, 1064},
		{"the controls need nothing", 800, 584, 0, 370, 584},
		// 714x400: the portrait would be 243 px wide.
		{"a short window: widened to the controls", 714, 384, 332, 332, 384},
		{"the smallest window", 701, 292, 332, 332, 292},
		{"controls wider than the window: the whole width", 300, 292, 332, 300, 292},
		// A window narrower than the portrait: its width, the ratio's height.
		{"a narrow, tall window", 274, 1000, 0, 274, 433},
		{"narrow and tall with controls that fit", 274, 1000, 200, 274, 433},
		{"narrow and tall with controls that do not", 274, 1000, 400, 274, 433},
		{"exactly the portrait", 548, 865, 0, 548, 865},
		{"no room", 0, 0, 332, 0, 0},
		{"no height", 800, 0, 332, 332, 0},
		{"no width", 0, 600, 332, 0, 0},
		{"negative sizes", -5, -5, -5, 0, 0},
		{"negative need", 800, 584, -100, 370, 584},
		{"huge window", math.MaxInt32, math.MaxInt32, 332, 1360486750, math.MaxInt32},
		{"huge need", 800, 584, math.MaxInt32, 800, 584},
	} {
		if w, h := storyCardSize(c.width, c.height, c.need); w != c.wantW || h != c.wantH {
			t.Errorf("%s: storyCardSize(%d, %d, %d) = %dx%d, want %dx%d", c.name, c.width, c.height, c.need, w, h, c.wantW, c.wantH)
		}
	}
	// The card never leaves its box.
	for width := 0; width < 900; width += 37 {
		for height := 0; height < 900; height += 41 {
			for _, need := range []int{0, 200, 332, 2000} {
				if w, h := storyCardSize(width, height, need); w < 0 || h < 0 || w > width || h > height {
					t.Fatalf("storyCardSize(%d, %d, %d) = %dx%d leaves the box", width, height, need, w, h)
				}
			}
		}
	}
}

func TestReplyEntryWidth(t *testing.T) {
	for _, c := range []struct {
		name        string
		width, tail int
		shown       bool
		want        int
	}{
		{"beside the reactions", 300, 108, true, 192},
		{"typing: the reactions' room too", 300, 108, false, 300},
		{"a field as wide as the reactions", 108, 108, true, 0},
		{"a field narrower than the reactions", 100, 108, true, 0},
		{"no reactions", 300, 0, true, 300},
		{"negative tail counts as none", 300, -8, true, 300},
		{"no room", 0, 108, true, 0},
		{"no room, typing", 0, 108, false, 0},
		{"negative width", -20, 108, false, 0},
		{"huge field", math.MaxInt32, 108, true, math.MaxInt32 - 108},
		{"huge tail", 300, math.MaxInt32, true, 0},
	} {
		if got := replyEntryWidth(c.width, c.tail, c.shown); got != c.want {
			t.Errorf("%s: replyEntryWidth(%d, %d, %v) = %d, want %d", c.name, c.width, c.tail, c.shown, got, c.want)
		}
	}
}
