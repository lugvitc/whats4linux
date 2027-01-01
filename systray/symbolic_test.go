package main

import (
	"bytes"
	"image/png"
	"testing"
)

func TestTrayIcon(t *testing.T) {
	for _, style := range []string{"", "unknown"} {
		if !bytes.Equal(trayIcon(style), icon) {
			t.Fatalf("style %q changed the default icon", style)
		}
	}
	img, err := png.Decode(bytes.NewReader(trayIcon("symbolic")))
	if err != nil {
		t.Fatal(err)
	}
	var clear, solid bool
	for y := 0; y < img.Bounds().Dy(); y++ {
		for x := 0; x < img.Bounds().Dx(); x++ {
			r, g, b, a := img.At(x, y).RGBA()
			if r != a || g != a || b != a {
				t.Fatalf("non-white pixel at %d,%d", x, y)
			}
			clear = clear || a == 0
			solid = solid || a == 0xffff
		}
	}
	if !clear || !solid {
		t.Fatal("expected a visible glyph on a transparent background")
	}
}
