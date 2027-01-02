package trayicon

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
)

func decode(t *testing.T, style string) image.Image {
	t.Helper()
	img, err := png.Decode(bytes.NewReader(Image(style)))
	if err != nil {
		t.Fatalf("%s: %v", style, err)
	}
	return img
}

// White and black are one drawing: the same shape, each in a single colour.
func TestImages(t *testing.T) {
	white, black := decode(t, White), decode(t, Black)
	if white.Bounds() != black.Bounds() || white.Bounds().Dx() != white.Bounds().Dy() || white.Bounds().Dx() < 64 {
		t.Fatalf("sizes %v and %v", white.Bounds(), black.Bounds())
	}
	var clear, solid int
	for y := range white.Bounds().Dy() {
		for x := range white.Bounds().Dx() {
			w := color.NRGBAModel.Convert(white.At(x, y)).(color.NRGBA)
			b := color.NRGBAModel.Convert(black.At(x, y)).(color.NRGBA)
			switch {
			case w.A != b.A:
				t.Fatalf("%d,%d: the shapes differ: %v and %v", x, y, w, b)
			case w.A == 0:
				clear++
				continue
			case w.R != 255 || w.G != 255 || w.B != 255 || b.R != 0 || b.G != 0 || b.B != 0:
				t.Fatalf("%d,%d: %v and %v", x, y, w, b)
			case w.A == 255:
				solid++
			}
		}
	}
	if all := white.Bounds().Dx() * white.Bounds().Dy(); solid < all/5 || clear < all/3 {
		t.Fatalf("%d solid and %d clear of %d pixels", solid, clear, all)
	}
}

// Every other style is the app's own icon, which its user has already.
func TestNoImage(t *testing.T) {
	for _, style := range []string{Color, "", "White", "symbolic"} {
		if Image(style) != nil {
			t.Errorf("%q has an image", style)
		}
	}
	for _, style := range Styles[1:] {
		if Image(style) == nil {
			t.Errorf("%q has no image", style)
		}
	}
	if len(Styles) != 3 || Styles[0] != Color {
		t.Errorf("Styles = %v", Styles)
	}
}
