package gtkui

import (
	"image"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// Where the message menu opens. GTK centres a popover on the rectangle
// it points to and the compositor only keeps it on the screen, so the
// menu of a message covered its own bubble (opened from the chevron,
// with "Reply" under the pointer) or hung over the sidebar (opened with
// a right click near the left edge). The app picks the place itself:
// beside the chevron and clear of the bubble, or starting at the pointer
// like the chat row menu, and always inside the chat area.
//
// All rectangles are in one coordinate system (the popover's parent).

const (
	// menuGap separates a menu from the bubble it belongs to.
	menuGap = 4
	// menuEdge is the room kept between a menu and the chat area's edge.
	menuEdge = 8
	// menuReach is how far from the chevron a menu may open to stay
	// clear of the bubble: below a bubble taller than that, or left of
	// one wider, the menu would no longer belong to the chevron.
	menuReach = 96
)

// clampInto moves the span [pos, pos+size) into [lo, hi) as far as it
// fits: a span longer than the range starts at lo.
func clampInto(pos, size, lo, hi int) int {
	if pos+size > hi {
		pos = hi - size
	}
	if pos < lo {
		pos = lo
	}
	return pos
}

// besideSpan places a span of the given size next to [from, to) on one
// axis, inside [lo, hi): right after it, else right before it. When it
// fits on neither side ok is false and pos is on the side with more
// room, where the span leaves the range.
func besideSpan(from, to, size, lo, hi int) (pos int, ok bool) {
	after, before := to, from-size
	switch {
	case after >= lo && after+size <= hi:
		return after, true
	case before >= lo && before+size <= hi:
		return before, true
	case hi-to >= from-lo:
		return after, false
	}
	return before, false
}

// menuAtPointer is the top-left corner of a menu of the given size
// opened at p. The menu starts at the pointer and grows right and down;
// where that would leave the area it grows left or up from the pointer
// instead. No entry may lie under the pointer when the menu opens, so
// the menu always has an edge at the pointer: when it fits on neither
// side of the pointer on one axis it is moved into the area along that
// axis only, and when it fits on neither axis (a small window) it stays
// inside sideways and leaves the area downwards or upwards, whichever
// has more room, rather than open over the pointer.
func menuAtPointer(p image.Point, size image.Point, area image.Rectangle) image.Point {
	area = area.Inset(menuEdge)
	x, okX := besideSpan(p.X, p.X, size.X, area.Min.X, area.Max.X)
	y, okY := besideSpan(p.Y, p.Y, size.Y, area.Min.Y, area.Max.Y)
	switch {
	case okX && okY:
		return image.Pt(x, y)
	case okX:
		return image.Pt(x, clampInto(p.Y, size.Y, area.Min.Y, area.Max.Y))
	}
	return image.Pt(clampInto(p.X, size.X, area.Min.X, area.Max.X), y)
}

// menuByChevron is the top-left corner of a menu of the given size
// opened from the chevron in the top right corner of bubble. The menu
// touches the corner the chevron is in without covering the bubble, so
// no entry lies under the pointer: to the right of the bubble, else
// above it; else below it or to its left when that is still within
// menuReach of the chevron. A menu that fits nowhere beside the bubble
// (a small window, a large picture) covers part of it but keeps clear of
// the chevron, where the pointer is: under it, else to its left, else
// under or over it out of the area, whichever has more room.
func menuByChevron(bubble, chevron image.Rectangle, size image.Point, area image.Rectangle) image.Point {
	area = area.Inset(menuEdge)
	fitsX := func(x int) bool { return x >= area.Min.X && x+size.X <= area.Max.X }
	fitsY := func(y int) bool { return y >= area.Min.Y && y+size.Y <= area.Max.Y }
	// Beside the bubble the menu starts level with the chevron; above
	// or below it ends at the bubble's right edge, where the chevron is.
	level := clampInto(chevron.Min.Y, size.Y, area.Min.Y, area.Max.Y)
	under := clampInto(bubble.Max.X-size.X, size.X, area.Min.X, area.Max.X)
	switch right, above, below, left := bubble.Max.X+menuGap, bubble.Min.Y-menuGap-size.Y, bubble.Max.Y+menuGap, bubble.Min.X-menuGap-size.X; {
	case fitsX(right):
		return image.Pt(right, level)
	case fitsY(above):
		return image.Pt(under, above)
	case fitsY(below) && bubble.Max.Y-chevron.Max.Y <= menuReach:
		return image.Pt(under, below)
	case fitsX(left) && chevron.Min.X-bubble.Min.X <= menuReach:
		return image.Pt(left, level)
	}
	ends := clampInto(chevron.Max.X-size.X, size.X, area.Min.X, area.Max.X)
	if y := chevron.Max.Y + menuGap; fitsY(y) {
		return image.Pt(ends, y)
	}
	if x := chevron.Min.X - menuGap - size.X; fitsX(x) {
		return image.Pt(x, level)
	}
	y, _ := besideSpan(chevron.Min.Y-menuGap, chevron.Max.Y+menuGap, size.Y, area.Min.Y, area.Max.Y)
	return image.Pt(ends, y)
}

// popoverContents is p's contents node: the sheet inside the shadow
// margin of the popover's surface (nil = none).
func popoverContents(p *gtk.Popover) *gtk.Widget {
	for w := gtk.BaseWidget(p).FirstChild(); w != nil; w = gtk.BaseWidget(w).NextSibling() {
		if gtk.BaseWidget(w).CSSName() == "contents" {
			return gtk.BaseWidget(w)
		}
	}
	return nil
}

// popoverSize is the size p's box will have when shown (its contents
// node).
func popoverSize(p *gtk.Popover) image.Point {
	c := popoverContents(p)
	if c == nil {
		return image.Point{}
	}
	_, width, _, _ := c.Measure(gtk.OrientationHorizontal, -1)
	_, height, _, _ := c.Measure(gtk.OrientationVertical, width)
	return image.Pt(width, height)
}

// rectIn is w's box in the coordinates of ref; ok is false when the
// two share no ancestor or w has no size yet.
func rectIn(w, ref gtk.Widgetter) (r image.Rectangle, ok bool) {
	if w == nil || ref == nil {
		return r, false
	}
	b, ok := gtk.BaseWidget(w).ComputeBounds(ref)
	if !ok || b.Width() <= 0 || b.Height() <= 0 {
		return r, false
	}
	x, y := int(b.X()), int(b.Y())
	return image.Rect(x, y, x+int(b.Width()), y+int(b.Height())), true
}

// popoverAt makes p open with the top-left corner of its box at corner
// (in the coordinates of p's parent) instead of centred on a rectangle.
func popoverAt(p *gtk.Popover, corner image.Point) {
	p.SetPosition(gtk.PosBottom)
	p.SetHAlign(gtk.AlignStart)
	// Below a rectangle and aligned with its start, the box hangs from
	// the rectangle's bottom left corner.
	r := gdk.NewRectangle(corner.X, corner.Y-1, 1, 1)
	p.SetPointingTo(&r)
}
