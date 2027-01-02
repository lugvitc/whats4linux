package desktop

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"

	"golang.org/x/image/draw"

	"github.com/lugvitc/whats4linux/packaging"
)

// shown is the icon at a taskbar's size on a panel of one colour.
func shown(t *testing.T, size int, panel color.Color) *image.RGBA {
	t.Helper()
	icon, err := png.Decode(bytes.NewReader(packaging.Icon))
	if err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	draw.Draw(img, img.Bounds(), image.NewUniform(panel), image.Point{}, draw.Src)
	draw.CatmullRom.Scale(img, img.Bounds(), icon, icon.Bounds(), draw.Over, nil)
	return img
}

// The icon is the message bubble alone, without a tile behind it, and fills
// its picture.
func TestIconIsOnlyTheBubble(t *testing.T) {
	icon, err := png.Decode(bytes.NewReader(packaging.Icon))
	if err != nil {
		t.Fatal(err)
	}
	if b := icon.Bounds(); b != image.Rect(0, 0, 512, 512) {
		t.Fatalf("bounds %v", b)
	}
	for _, p := range []image.Point{{0, 0}, {511, 0}, {0, 511}, {511, 511}, {460, 460}} {
		if _, _, _, a := icon.At(p.X, p.Y).RGBA(); a != 0 {
			t.Errorf("%v is not clear", p)
		}
	}
	for _, p := range []image.Point{{256, 30}, {30, 256}, {482, 256}, {256, 480}} { // the ring
		if r, g, b, a := icon.At(p.X, p.Y).RGBA(); r&g&b&a != 0xffff {
			t.Errorf("%v is not white: %v", p, icon.At(p.X, p.Y))
		}
	}
}

// The ring is white: its shadow shows where it ends on a white panel, on every
// side.
func TestIconRingShowsOnWhite(t *testing.T) {
	for _, size := range []int{16, 20, 24, 32, 48, 64, 128} {
		img := shown(t, size, color.White)
		for name, at := range map[string]func(i int) color.RGBA{
			"top":    func(i int) color.RGBA { return img.RGBAAt(size/2, i) },
			"bottom": func(i int) color.RGBA { return img.RGBAAt(size/2, size-1-i) },
			"left":   func(i int) color.RGBA { return img.RGBAAt(i, size/2) },
			"right":  func(i int) color.RGBA { return img.RGBAAt(size-1-i, size/2) },
		} {
			darkest := uint8(255)
			for i := range size/20 + 1 { // the ring begins after a twentieth
				darkest = min(darkest, at(i).R)
			}
			if darkest > 242 {
				t.Errorf("%d pixels, %s: the darkest pixel before the ring is %d of 255", size, name, darkest)
			}
		}
	}
}
