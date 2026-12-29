package gtkui

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestPrepareGroupPhoto(t *testing.T) {
	path := filepath.Join(t.TempDir(), "picture.png")
	if _, _, err := prepareGroupPhoto(path); err == nil {
		t.Fatal("accepted a missing image")
	}
	// The center square should fill the output, without either side band.
	src := image.NewRGBA(image.Rect(0, 0, 800, 400))
	draw.Draw(src, image.Rect(200, 0, 600, 400), image.NewUniform(color.RGBA{R: 255, A: 255}), image.Point{}, draw.Src)
	var data bytes.Buffer
	if err := png.Encode(&data, src); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	preview, encoded, err := prepareGroupPhoto(path)
	if err != nil {
		t.Fatal(err)
	}
	img, err := jpeg.Decode(bytes.NewReader(encoded))
	if err != nil {
		t.Fatal(err)
	}
	if preview.W != 640 || preview.H != 640 || img.Bounds() != image.Rect(0, 0, 640, 640) {
		t.Fatalf("preview %dx%d, encoded %v", preview.W, preview.H, img.Bounds())
	}
	for _, x := range []int{8, 320, 632} {
		r, _, _, _ := img.At(x, 320).RGBA()
		if r < 0xf000 {
			t.Errorf("missing center crop at %d", x)
		}
	}
}
