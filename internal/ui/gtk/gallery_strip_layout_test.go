package gtkui

import (
	"math"
	"testing"
)

func TestGalleryStripSide(t *testing.T) {
	for _, c := range []struct {
		name                          string
		width, n, gap, min, max, want int
	}{
		// The info panel: 400 px less its border, the block's margins and
		// the strip's padding leaves 343 px for three tiles.
		{"the default panel", 343, 3, 4, 48, 116, 111},
		{"room for full tiles", 356, 3, 4, 48, 116, 116},
		{"one px short of full tiles", 355, 3, 4, 48, 116, 115},
		{"a wide panel keeps the gallery's tile size", 503, 3, 4, 48, 116, 116},
		{"the largest UI scale", 307, 3, 4, 48, 116, 99},
		{"never under the smallest tile", 100, 3, 4, 48, 116, 48},
		{"no width", 0, 3, 4, 48, 116, 48},
		{"negative width", -50, 3, 4, 48, 116, 48},
		{"one tile", 343, 1, 4, 48, 116, 116},
		{"no tiles", 343, 0, 4, 48, 116, 0},
		{"negative count", 343, -1, 4, 48, 116, 0},
		{"negative gap counts as none", 300, 3, -4, 48, 116, 100},
		{"a maximum under the minimum", 343, 3, 4, 48, 20, 48},
		{"negative minimum", 6, 3, 0, -5, 116, 2},
		{"huge width", math.MaxInt32, 3, 4, 48, 116, 116},
		{"huge gap", 343, 3, math.MaxInt32, 48, 116, 48},
	} {
		if got := galleryStripSide(c.width, c.n, c.gap, c.min, c.max); got != c.want {
			t.Errorf("%s: galleryStripSide(%d, %d, %d, %d, %d) = %d, want %d", c.name, c.width, c.n, c.gap, c.min, c.max, got, c.want)
		}
	}
	// The tiles of a strip always fit the width they were sized for.
	for width := galleryStripWidth(3, 4, galleryStripTileMin); width < 400; width++ {
		side := galleryStripSide(width, 3, 4, galleryStripTileMin, galleryTileSide)
		if got := galleryStripWidth(3, 4, side); got > width {
			t.Fatalf("width %d: three tiles of %d px take %d px", width, side, got)
		}
	}
}

func TestGalleryStripWidth(t *testing.T) {
	for _, c := range []struct {
		name               string
		n, gap, side, want int
	}{
		{"three full tiles", 3, 4, 116, 356},
		{"three smallest tiles", 3, 4, 48, 152},
		{"one tile has no gap", 1, 4, 116, 116},
		{"no tiles", 0, 4, 116, 0},
		{"negative count", -3, 4, 116, 0},
		{"negative sizes count as none", 3, -4, -116, 0},
		{"saturates instead of overflowing", 3, math.MaxInt32, math.MaxInt32, math.MaxInt32},
	} {
		if got := galleryStripWidth(c.n, c.gap, c.side); got != c.want {
			t.Errorf("%s: galleryStripWidth(%d, %d, %d) = %d, want %d", c.name, c.n, c.gap, c.side, got, c.want)
		}
	}
}
