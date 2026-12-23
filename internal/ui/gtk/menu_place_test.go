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
	// An area smaller than the menu: the menu hangs under the chevron,
	// out of the area, rather than over the chevron and the pointer.
	tiny := image.Rect(0, 0, 200, 200)
	b = image.Rect(20, 20, 180, 80)
	if got := menuByChevron(b, chevronOf(b), size, tiny); got != image.Pt(8, 48+menuGap) {
		t.Errorf("tiny area: %v", got)
	}
}

func TestBesideSpan(t *testing.T) {
	for _, c := range []struct {
		name                   string
		from, to, size, lo, hi int
		want                   int
		ok                     bool
	}{
		{"after a point", 50, 50, 20, 0, 100, 50, true},
		{"after does not fit: before", 90, 90, 20, 0, 100, 70, true},
		{"exactly to the end", 80, 80, 20, 0, 100, 80, true},
		{"exactly from the start", 20, 20, 20, 0, 30, 0, true},
		{"around a span: after it", 40, 60, 30, 0, 100, 60, true},
		{"around a span: before it", 40, 80, 30, 0, 100, 10, true},
		{"fits on neither side, more room after", 40, 40, 70, 0, 100, 40, false},
		{"fits on neither side, more room before", 60, 60, 70, 0, 100, -10, false},
		{"fits on neither side, equal room: after", 50, 50, 70, 0, 100, 50, false},
		{"longer than the range", 10, 10, 200, 0, 100, 10, false},
		{"point before the range", -5, -5, 20, 0, 100, -5, false},
		{"point after the range", 120, 120, 20, 0, 100, 100, false},
	} {
		if got, ok := besideSpan(c.from, c.to, c.size, c.lo, c.hi); got != c.want || ok != c.ok {
			t.Errorf("%s: besideSpan(%d, %d, %d, %d, %d) = %d, %v; want %d, %v", c.name, c.from, c.to, c.size, c.lo, c.hi, got, ok, c.want, c.ok)
		}
	}
}

// underPointer reports whether an entry of a menu with its corner at
// corner can lie under p: p is inside the menu's box, off its edge (the
// edge is the menu's border and padding).
func underPointer(corner, size, p image.Point) bool {
	return p.X > corner.X && p.X < corner.X+size.X-1 && p.Y > corner.Y && p.Y < corner.Y+size.Y-1
}

// smallAreas are the chat pane in the two small windows: 800x600 and
// the smallest the window gets, 701x400.
var smallAreas = []image.Rectangle{image.Rect(400, 0, 800, 600), image.Rect(301, 0, 701, 400)}

// menuSizes are the message menu of a received and of a sent message.
var menuSizes = []image.Point{{238, 308}, {238, 350}}

// A right click where the menu fits on neither side of the pointer was
// moved back into the area on both axes: at 800x600 a click in the
// middle of the chat left "Copy" under the pointer.
func TestMenuAtPointerNeverUnderPointer(t *testing.T) {
	// The reported click.
	p, size := image.Pt(600, 300), image.Pt(238, 350)
	if got := menuAtPointer(p, size, smallAreas[0]); got != image.Pt(800-8-238, 300) || underPointer(got, size, p) {
		t.Errorf("800x600, click at %v: menu at %v", p, got)
	}
	// The smallest window: no side has room either; equal room above
	// and below goes down.
	p = image.Pt(500, 200)
	if got := menuAtPointer(p, size, smallAreas[1]); got != image.Pt(701-8-238, 200) || underPointer(got, size, p) {
		t.Errorf("701x400, click at %v: menu at %v", p, got)
	}
	// More room above than below: the menu goes up, out of the area.
	p = image.Pt(500, 260)
	if got := menuAtPointer(p, size, smallAreas[1]); got != image.Pt(701-8-238, 260-350) {
		t.Errorf("701x400, click at %v: menu at %v", p, got)
	}
	for _, area := range smallAreas {
		in := area.Inset(menuEdge)
		for _, size := range menuSizes {
			for y := in.Min.Y; y < in.Max.Y; y += 7 {
				for x := in.Min.X; x < in.Max.X; x += 7 {
					p := image.Pt(x, y)
					got := menuAtPointer(p, size, area)
					if underPointer(got, size, p) {
						t.Fatalf("area %v, menu %v: a click at %v opens the menu at %v, over the pointer", area, size, p, got)
					}
					if got.X != x && got.X+size.X != x && got.Y != y && got.Y+size.Y != y {
						t.Fatalf("area %v, menu %v: a click at %v opens the menu at %v, away from the pointer", area, size, p, got)
					}
					if got.X < in.Min.X || got.X+size.X > in.Max.X {
						t.Fatalf("area %v, menu %v: a click at %v opens the menu at %v, out of the area sideways", area, size, p, got)
					}
					// It leaves the area only when no side of the
					// pointer has room.
					room := x+size.X <= in.Max.X || x-size.X >= in.Min.X || y+size.Y <= in.Max.Y || y-size.Y >= in.Min.Y
					if inside := got.Y >= in.Min.Y && got.Y+size.Y <= in.Max.Y; inside != room {
						t.Fatalf("area %v, menu %v: a click at %v opens the menu at %v: inside the area %v, room beside the pointer %v", area, size, p, got, inside, room)
					}
				}
			}
		}
	}
}

// The chevron menu's last resort was to move the menu back into the area
// on both axes, which in the smallest window could put it over the
// chevron and the pointer on it.
func TestMenuByChevronNeverUnderPointer(t *testing.T) {
	for _, area := range smallAreas {
		in := area.Inset(menuEdge)
		for _, size := range menuSizes {
			for _, bw := range []int{70, 160, 300} {
				for _, bh := range []int{34, 60, 200} {
					for top := in.Min.Y; top+bh <= in.Max.Y; top += 13 {
						for left := in.Min.X; left+bw <= in.Max.X; left += 11 {
							bubble := image.Rect(left, top, left+bw, top+bh)
							chevron := image.Rect(bubble.Max.X-34, top, bubble.Max.X, top+30)
							got := menuByChevron(bubble, chevron, size, area)
							if c := chevron.Min.Add(chevron.Size().Div(2)); underPointer(got, size, c) {
								t.Fatalf("area %v, menu %v, bubble %v: the menu opens at %v, over the pointer on the chevron at %v", area, size, bubble, got, c)
							}
							if got.X < in.Min.X || got.X+size.X > in.Max.X {
								t.Fatalf("area %v, menu %v, bubble %v: the menu opens at %v, out of the area sideways", area, size, bubble, got)
							}
						}
					}
				}
			}
		}
	}
}
