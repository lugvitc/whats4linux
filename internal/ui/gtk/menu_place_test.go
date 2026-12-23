package gtkui

import (
	"image"
	"strings"
	"testing"
)

func TestClampInto(t *testing.T) {
	for _, c := range []struct {
		name                    string
		pos, size, lo, hi, want int
	}{
		{"inside", 10, 20, 0, 100, 10},
		{"past the end", 90, 20, 0, 100, 80},
		{"before the start", -5, 20, 0, 100, 0},
		{"exact fit at the end", 80, 20, 0, 100, 80},
		{"longer than the range starts at lo", 30, 150, 0, 100, 0},
		{"empty range", 30, 10, 50, 50, 50},
		{"negative range", -200, 20, -100, -40, -100},
	} {
		if got := clampInto(c.pos, c.size, c.lo, c.hi); got != c.want {
			t.Errorf("%s: clampInto(%d, %d, %d, %d) = %d, want %d", c.name, c.pos, c.size, c.lo, c.hi, got, c.want)
		}
	}
}

// inside reports whether a menu of size at p lies in area with the edge
// room kept.
func menuInside(p, size image.Point, area image.Rectangle) bool {
	return image.Rectangle{Min: p, Max: p.Add(size)}.In(area.Inset(menuEdge))
}

func TestMenuAtPointer(t *testing.T) {
	area := image.Rect(300, 0, 1280, 800) // the chat pane beside a 300 px sidebar
	size := image.Pt(226, 296)
	for _, c := range []struct {
		name    string
		p, want image.Point
	}{
		{"room on all sides: starts at the pointer", image.Pt(520, 200), image.Pt(520, 200)},
		{"near the left edge: still starts at the pointer, not centred on it", image.Pt(312, 200), image.Pt(312, 200)},
		{"near the right edge: ends at the pointer", image.Pt(1200, 200), image.Pt(1200-226, 200)},
		{"near the bottom: grows upwards", image.Pt(520, 700), image.Pt(520, 700-296)},
		{"bottom right corner: both", image.Pt(1250, 780), image.Pt(1250-226, 780-296)},
		{"on the left edge itself: moved inside", image.Pt(300, 200), image.Pt(308, 200)},
		{"above the area (row scrolled under the header): moved inside", image.Pt(520, -40), image.Pt(520, 8)},
	} {
		got := menuAtPointer(c.p, size, area)
		if got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
		if !menuInside(got, size, area) {
			t.Errorf("%s: menu at %v leaves the area", c.name, got)
		}
	}
	// A menu taller than the area cannot fit: it starts at the top edge.
	if got := menuAtPointer(image.Pt(520, 100), image.Pt(226, 900), area); got != image.Pt(520, 8) {
		t.Errorf("too tall: %v", got)
	}
	// Neither side of the pointer has room: kept inside, not flipped out.
	narrow := image.Rect(0, 0, 300, 800)
	if got := menuAtPointer(image.Pt(150, 100), size, narrow); got != image.Pt(300-8-226, 100) {
		t.Errorf("narrow area: %v", got)
	}
}

func TestMenuByChevron(t *testing.T) {
	area := image.Rect(300, 0, 1280, 800)
	size := image.Pt(226, 296)
	chevronOf := func(b image.Rectangle) image.Rectangle {
		return image.Rect(b.Max.X-28, b.Min.Y, b.Max.X, b.Min.Y+28)
	}
	for _, c := range []struct {
		name   string
		bubble image.Rectangle
		want   image.Point
	}{
		{"received bubble: to its right, level with the chevron", image.Rect(360, 300, 700, 360), image.Pt(704, 300)},
		{"received bubble near the bottom: to its right, moved up to fit", image.Rect(360, 700, 700, 760), image.Pt(704, 800-8-296)},
		{"sent bubble at the right edge: above it, ending at its right edge", image.Rect(900, 400, 1250, 460), image.Pt(1250-226, 400-4-296)},
		{"sent bubble at the top: below it", image.Rect(900, 60, 1250, 120), image.Pt(1250-226, 124)},
		{"wide bubble filling the pane, tall: no side fits, under the chevron", image.Rect(310, 100, 1270, 700), image.Pt(1270-226, 132)},
		{"tall and wide sent bubble: its far sides are out of reach, under the chevron", image.Rect(900, 100, 1250, 700), image.Pt(1250-226, 132)},
		{"large picture with room below: too far below, under the chevron", image.Rect(310, 50, 1200, 400), image.Pt(1200-226, 82)},
	} {
		chevron := chevronOf(c.bubble)
		got := menuByChevron(c.bubble, chevron, size, area)
		if got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
		menu := image.Rectangle{Min: got, Max: got.Add(size)}
		if !menuInside(got, size, area) {
			t.Errorf("%s: menu %v leaves the area", c.name, menu)
		}
		// The pointer is on the chevron: no menu entry may be under it,
		// and beside the bubble the menu covers none of the message.
		if center := chevron.Min.Add(chevron.Size().Div(2)); center.In(menu) {
			t.Errorf("%s: menu %v is under the pointer at %v", c.name, menu, center)
		}
		if covers := menu.Overlaps(c.bubble); covers != strings.HasSuffix(c.name, "under the chevron") {
			t.Errorf("%s: menu %v, bubble %v: covers=%v", c.name, menu, c.bubble, covers)
		}
	}
	// A short window: a small sent bubble has room only on its left.
	short := image.Rect(300, 0, 1280, 360)
	sent := image.Rect(1150, 150, 1250, 190)
	if got := menuByChevron(sent, chevronOf(sent), size, short); got != image.Pt(1150-4-226, 56) {
		t.Errorf("short window: %v", got)
	}
	// A small window: no side of the bubble has room and the menu is too
	// tall to hang under the chevron. It goes to the chevron's left, over
	// the message but not under the pointer.
	small := image.Rect(400, 0, 800, 600)
	b := image.Rect(497, 252, 780, 286)
	chevron := image.Rect(746, 252, 780, 282)
	got := menuByChevron(b, chevron, image.Pt(238, 350), small)
	if got != image.Pt(746-4-238, 242) {
		t.Errorf("small window: %v", got)
	}
	if center := chevron.Min.Add(chevron.Size().Div(2)); center.In(image.Rectangle{Min: got, Max: got.Add(image.Pt(238, 350))}) {
		t.Errorf("small window: menu at %v is under the pointer", got)
	}
	// An area smaller than the menu: the menu starts at the area's corner.
	tiny := image.Rect(0, 0, 200, 200)
	b = image.Rect(20, 20, 180, 80)
	if got := menuByChevron(b, chevronOf(b), size, tiny); got != image.Pt(8, 8) {
		t.Errorf("tiny area: %v", got)
	}
}
