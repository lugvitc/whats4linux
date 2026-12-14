package backend

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"runtime"
	"testing"
)

// quadPhoto is a w×h JPEG of four coloured quadrants.
func quadPhoto(t testing.TB, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	q := []color.RGBA{{220, 20, 20, 255}, {20, 220, 20, 255}, {20, 20, 220, 255}, {230, 230, 30, 255}}
	rs := []image.Rectangle{image.Rect(0, 0, w/2, h/2), image.Rect(w/2, 0, w, h/2), image.Rect(0, h/2, w/2, h), image.Rect(w/2, h/2, w, h)}
	for i, r := range rs {
		draw.Draw(img, r, &image.Uniform{C: q[i]}, image.Point{}, draw.Src)
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// A preview of a downloaded 12 MP photo (history-synced media has none
// embedded) is made from a DCT-scaled decode: it used to decode the full
// picture, copy it flattened on white (48 MB) and sample it pixel by
// pixel through image.Image.At.
func TestGenerateThumbnail12MPAllocatesLittle(t *testing.T) {
	data := quadPhoto(t, 4000, 3000)
	var a, b runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&a)
	thumb := generateThumbnail(data, "image/jpeg")
	runtime.ReadMemStats(&b)
	if thumb == nil {
		t.Fatal("no thumbnail")
	}
	if n := b.TotalAlloc - a.TotalAlloc; n > 4<<20 {
		t.Errorf("a 12 MP thumbnail allocated %d MiB", n>>20)
	}
	img := decodeThumb(t, thumb)
	if bb := img.Bounds(); bb.Dx() != 320 || bb.Dy() != 240 {
		t.Fatalf("thumbnail %v, want 320×240", bb)
	}
	for _, c := range []struct {
		x, y    int
		r, g, b uint32
	}{{80, 60, 220, 20, 20}, {240, 60, 20, 220, 20}, {80, 180, 20, 20, 220}, {240, 180, 230, 230, 30}} {
		r, g, b, _ := img.At(c.x, c.y).RGBA()
		if d := absDiff(r>>8, c.r) + absDiff(g>>8, c.g) + absDiff(b>>8, c.b); d > 30 {
			t.Errorf("(%d,%d) = %d,%d,%d want %d,%d,%d", c.x, c.y, r>>8, g>>8, b>>8, c.r, c.g, c.b)
		}
	}
}

func absDiff(a, b uint32) uint32 {
	if a > b {
		return a - b
	}
	return b - a
}

// Thumbnails fit a 320 px box, keep the aspect ratio (at least 1 px a
// side) and are never upscaled.
func TestThumbnailFit(t *testing.T) {
	for _, c := range []struct{ w, h, tw, th int }{
		{100, 400, 80, 320}, {4000, 1, 320, 1}, {10, 10, 10, 10}, {640, 320, 320, 160}, {1, 5000, 1, 320},
	} {
		if tw, th := thumbnailFit(c.w, c.h); tw != c.tw || th != c.th {
			t.Errorf("thumbnailFit(%d,%d) = %d×%d, want %d×%d", c.w, c.h, tw, th, c.tw, c.th)
		}
	}
}

func BenchmarkGenerateThumbnail12MP(b *testing.B) {
	data := quadPhoto(b, 4000, 3000)
	b.ReportAllocs()
	for b.Loop() {
		if generateThumbnail(data, "image/jpeg") == nil {
			b.Fatal("no thumbnail")
		}
	}
}
