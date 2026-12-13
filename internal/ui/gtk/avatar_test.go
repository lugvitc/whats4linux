package gtkui

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func writePNG(t *testing.T, w, h int, fill func(x, y int) color.Color) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, fill(x, y))
		}
	}
	p := filepath.Join(t.TempDir(), "a.png")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestDecodeAvatarCropsCenterSquare(t *testing.T) {
	red, blue := color.RGBA{255, 0, 0, 255}, color.RGBA{0, 0, 255, 255}
	// 30x10: left/right 10px red, middle 10px blue → crop must be all blue.
	p := writePNG(t, 30, 10, func(x, _ int) color.Color {
		if x >= 10 && x < 20 {
			return blue
		}
		return red
	})
	img, err := decodeAvatar(p, 10)
	if err != nil {
		t.Fatal(err)
	}
	if img.W != 10 || img.H != 10 {
		t.Fatalf("decoded %d×%d, want 10×10", img.W, img.H)
	}
	for _, pt := range []image.Point{{0, 0}, {9, 9}, {5, 5}} {
		if got := px(img, pt.X, pt.Y); got != [4]byte{blue.R, blue.G, blue.B, blue.A} {
			t.Fatalf("pixel %v = %v, want blue", pt, got)
		}
	}
}

func TestDecodeAvatarTallImage(t *testing.T) {
	p := writePNG(t, 4, 12, func(int, int) color.Color { return color.White })
	img, err := decodeAvatar(p, 4)
	if err != nil {
		t.Fatal(err)
	}
	if img.W != 4 || img.H != 4 {
		t.Fatalf("decoded %d×%d, want 4×4", img.W, img.H)
	}
}

func TestDecodeAvatarErrors(t *testing.T) {
	dir := t.TempDir()
	garbage := filepath.Join(dir, "g.png")
	if err := os.WriteFile(garbage, []byte("not an image"), 0o600); err != nil {
		t.Fatal(err)
	}
	huge := filepath.Join(dir, "huge.bin")
	if err := os.WriteFile(huge, make([]byte, maxAvatarBytes+1), 0o600); err != nil {
		t.Fatal(err)
	}
	wide := writePNG(t, maxAvatarSide+1, 1, func(int, int) color.Color { return color.Black })
	for name, p := range map[string]string{
		"missing":   filepath.Join(dir, "nope.png"),
		"directory": dir,
		"garbage":   garbage,
		"too large": huge,
		"too wide":  wide,
	} {
		if _, err := decodeAvatar(p, 40); err == nil {
			t.Errorf("%s: want error", name)
		}
	}
}

func TestHexRGB(t *testing.T) {
	r, g, b := hexRGB("#FF8000")
	if r != 1 || g != float64(0x80)/255 || b != 0 {
		t.Fatalf("got %v %v %v", r, g, b)
	}
	if r, g, b := hexRGB("zz"); r != 0.5 || g != 0.5 || b != 0.5 {
		t.Fatalf("invalid hex fallback: %v %v %v", r, g, b)
	}
}
