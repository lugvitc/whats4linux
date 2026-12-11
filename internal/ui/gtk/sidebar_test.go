package gtkui

import (
	"context"
	"testing"

	"github.com/diamondburned/gotk4/pkg/cairo"
)

func TestTracePathFillsIcon(t *testing.T) {
	// A 10×10 square path filled on a 20×20 surface: inside painted, outside not.
	ops, err := parseSVGPath("M5 5h10v10H5z M0 0C0 1 1 1 1 0z")
	if err != nil {
		t.Fatal(err)
	}
	surf := cairo.CreateImageSurface(cairo.FormatARGB32, 20, 20)
	cr := cairo.Create(surf)
	cr.SetSourceRGBA(1, 0, 0, 1)
	tracePath(cr, ops)
	cr.Fill()
	surf.Flush()
	data, stride := surf.Data(), surf.Stride()
	alpha := func(x, y int) byte { return data[y*stride+x*4+3] } // ARGB32 little-endian: B G R A
	if alpha(10, 10) != 255 {
		t.Fatalf("inside alpha = %d", alpha(10, 10))
	}
	if alpha(2, 2) != 0 || alpha(17, 17) != 0 {
		t.Fatal("outside painted")
	}
}

func TestPaintIcon(t *testing.T) {
	ops, err := parseSVGPath(iconMenu.d) // three dots on the vertical center line
	if err != nil {
		t.Fatal(err)
	}
	surf := cairo.CreateImageSurface(cairo.FormatARGB32, 48, 24)
	cr := cairo.Create(surf)
	paintIcon(cr, ops, iconMenu.viewBox, 48, 24, [4]float64{0, 0, 0, 1})
	// Degenerate inputs paint nothing.
	paintIcon(cr, nil, 24, 48, 24, [4]float64{1, 0, 0, 1})
	paintIcon(cr, ops, 0, 48, 24, [4]float64{1, 0, 0, 1})
	paintIcon(cr, ops, 24, 0, 24, [4]float64{1, 0, 0, 1})
	surf.Flush()
	data, stride := surf.Data(), surf.Stride()
	px := func(x, y int) []byte { return data[y*stride+x*4 : y*stride+x*4+4] }
	// 24px icon centered in 48px: the middle dot (r=2) is centered at
	// (24, 11), so pixel [23,24]×[10,11] is fully covered; margins are empty.
	if p := px(23, 10); p[3] != 255 || p[2] != 0 {
		t.Fatalf("center pixel = %v, want opaque black", p)
	}
	if p := px(4, 12); p[3] != 0 {
		t.Fatalf("margin pixel = %v, want transparent", p)
	}
}

func TestCtxOf(t *testing.T) {
	if ctxOf(nil) == nil || ctxOf(&Context{}) == nil {
		t.Fatal("nil context not defaulted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if ctxOf(&Context{Ctx: ctx}) != ctx {
		t.Fatal("context not passed through")
	}
}

func TestBadgeText(t *testing.T) {
	for n, want := range map[int]string{1: "1", 9: "9", 10: "10", 99: "99", 100: "99+", 128: "99+", 1 << 30: "99+"} {
		if got := badgeText(n); got != want {
			t.Errorf("badgeText(%d) = %q, want %q", n, got, want)
		}
	}
}
