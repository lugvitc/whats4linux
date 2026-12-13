package imaging

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"runtime"
	"testing"
)

func uniform(w, h int, c color.RGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(img, img.Bounds(), &image.Uniform{C: c}, image.Point{}, draw.Src)
	return img
}

func near(a, b uint8, tol int) bool { return math.Abs(float64(a)-float64(b)) <= float64(tol) }

func TestScaleUniformStaysUniform(t *testing.T) {
	c := color.RGBA{10, 200, 77, 255}
	for _, tc := range []struct{ sw, sh, dw, dh int }{
		{100, 80, 10, 8}, {100, 80, 33, 27}, {7, 5, 3, 2}, {4000, 3, 9, 1}, {64, 64, 64, 64}, {5, 5, 17, 13},
	} {
		dst := image.NewRGBA(image.Rect(0, 0, tc.dw, tc.dh))
		Scale(dst, uniform(tc.sw, tc.sh, c), image.Rect(0, 0, tc.sw, tc.sh))
		for y := range tc.dh {
			for x := range tc.dw {
				got := dst.RGBAAt(x, y)
				if !near(got.R, c.R, 1) || !near(got.G, c.G, 1) || !near(got.B, c.B, 1) || got.A != 255 {
					t.Fatalf("%v: (%d,%d) = %v, want %v", tc, x, y, got, c)
				}
			}
		}
	}
}

// Area averaging: one-pixel stripes scaled by 3 become the stripe mean,
// not a sampled stripe (aliasing).
func TestScaleAveragesArea(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 90, 30))
	for y := range 30 {
		for x := range 90 {
			v := uint8(0)
			if x%3 == 0 {
				v = 255
			}
			src.SetRGBA(x, y, color.RGBA{v, v, v, 255})
		}
	}
	dst := image.NewRGBA(image.Rect(0, 0, 30, 10))
	Scale(dst, src, src.Bounds())
	for y := range 10 {
		for x := range 30 {
			if got := dst.RGBAAt(x, y); !near(got.R, 85, 1) {
				t.Fatalf("(%d,%d) = %v, want 85", x, y, got)
			}
		}
	}
}

// A fractional ratio keeps the mean intensity.
func TestScaleFractionalKeepsMean(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 50, 37))
	var sum float64
	for y := range 37 {
		for x := range 50 {
			v := uint8((x*7 + y*13) % 256)
			src.SetRGBA(x, y, color.RGBA{v, v, v, 255})
			sum += float64(v)
		}
	}
	dst := image.NewRGBA(image.Rect(0, 0, 30, 22))
	Scale(dst, src, src.Bounds())
	var dsum float64
	for y := range 22 {
		for x := range 30 {
			dsum += float64(dst.RGBAAt(x, y).R)
		}
	}
	if m1, m2 := sum/(50*37), dsum/(30*22); math.Abs(m1-m2) > 1 {
		t.Errorf("mean %.2f -> %.2f", m1, m2)
	}
}

func TestScaleSubRect(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 40, 20))
	draw.Draw(src, image.Rect(0, 0, 20, 20), &image.Uniform{C: color.RGBA{255, 0, 0, 255}}, image.Point{}, draw.Src)
	draw.Draw(src, image.Rect(20, 0, 40, 20), &image.Uniform{C: color.RGBA{0, 0, 255, 255}}, image.Point{}, draw.Src)
	dst := image.NewRGBA(image.Rect(0, 0, 5, 5))
	Scale(dst, src, image.Rect(20, 0, 40, 20)) // the blue half only
	if got := dst.RGBAAt(2, 2); got != (color.RGBA{0, 0, 255, 255}) {
		t.Errorf("crop = %v, want blue", got)
	}
	// A source whose bounds do not start at 0.
	off := src.SubImage(image.Rect(10, 0, 40, 20)).(*image.RGBA)
	Scale(dst, off, image.Rect(30, 0, 40, 10))
	if got := dst.RGBAAt(0, 0); got != (color.RGBA{0, 0, 255, 255}) {
		t.Errorf("offset source = %v, want blue", got)
	}
}

func TestScaleSourceTypes(t *testing.T) {
	ref := image.NewRGBA(image.Rect(0, 0, 64, 48))
	for y := range 48 {
		for x := range 64 {
			ref.SetRGBA(x, y, color.RGBA{uint8(x * 4), uint8(y * 5), 90, 255})
		}
	}
	want := image.NewRGBA(image.Rect(0, 0, 16, 12))
	Scale(want, ref, ref.Bounds())

	ycc := image.NewYCbCr(ref.Bounds(), image.YCbCrSubsampleRatio444)
	for y := range 48 {
		for x := range 64 {
			c := ref.RGBAAt(x, y)
			yy, cb, cr := color.RGBToYCbCr(c.R, c.G, c.B)
			ycc.Y[ycc.YOffset(x, y)], ycc.Cb[ycc.COffset(x, y)], ycc.Cr[ycc.COffset(x, y)] = yy, cb, cr
		}
	}
	nrgba := image.NewNRGBA(ref.Bounds())
	draw.Draw(nrgba, nrgba.Bounds(), ref, image.Point{}, draw.Src)
	for name, src := range map[string]image.Image{"ycbcr": ycc, "nrgba": nrgba} {
		got := image.NewRGBA(want.Rect)
		Scale(got, src, src.Bounds())
		for i := range got.Pix {
			if !near(got.Pix[i], want.Pix[i], 3) {
				t.Fatalf("%s: byte %d = %d, want %d", name, i, got.Pix[i], want.Pix[i])
			}
		}
	}
}

// Straight alpha becomes premultiplied.
func TestScalePremultiplies(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	draw.Draw(src, src.Bounds(), &image.Uniform{C: color.NRGBA{255, 0, 0, 128}}, image.Point{}, draw.Src)
	dst := image.NewRGBA(image.Rect(0, 0, 2, 2))
	Scale(dst, src, src.Bounds())
	if got := dst.RGBAAt(1, 1); !near(got.R, 128, 1) || got.G != 0 || !near(got.A, 128, 1) {
		t.Errorf("got %v, want premultiplied {128 0 0 128}", got)
	}
}

func TestScaleUpscales(t *testing.T) {
	src := uniform(4, 4, color.RGBA{1, 2, 3, 255})
	dst := image.NewRGBA(image.Rect(0, 0, 40, 30))
	Scale(dst, src, src.Bounds())
	if got := dst.RGBAAt(39, 29); got != (color.RGBA{1, 2, 3, 255}) {
		t.Errorf("upscaled corner = %v", got)
	}
}

func TestScaleCopiesSameSize(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 6, 4))
	for i := range src.Pix {
		src.Pix[i] = uint8(i)
	}
	dst := image.NewRGBA(image.Rect(0, 0, 6, 4))
	Scale(dst, src, src.Bounds())
	for i := range dst.Pix {
		if dst.Pix[i] != src.Pix[i] {
			t.Fatalf("byte %d = %d, want %d", i, dst.Pix[i], src.Pix[i])
		}
	}
}

func TestScaleDegenerate(t *testing.T) {
	src := uniform(10, 10, color.RGBA{9, 9, 9, 255})
	Scale(image.NewRGBA(image.Rectangle{}), src, src.Bounds())                    // empty dst
	Scale(image.NewRGBA(image.Rect(0, 0, 3, 3)), src, image.Rectangle{})          // empty source rect
	Scale(image.NewRGBA(image.Rect(0, 0, 3, 3)), src, image.Rect(50, 50, 60, 60)) // outside the source
	dst := image.NewRGBA(image.Rect(0, 0, 3, 3))
	Scale(dst, src, image.Rect(-5, -5, 20, 20)) // clipped to the source
	if got := dst.RGBAAt(1, 1); got != (color.RGBA{9, 9, 9, 255}) {
		t.Errorf("clipped = %v", got)
	}
}

// The scaler streams rows: scaling a 12 MP picture to a bubble allocates
// little more than the destination (x/image/draw's kernel scalers need
// 32 bytes per destination-width × source-height pixel).
func TestScaleAllocatesLittle(t *testing.T) {
	src := image.NewYCbCr(image.Rect(0, 0, 4000, 3000), image.YCbCrSubsampleRatio420)
	for _, d := range [][2]int{{330, 248}, {2400, 1800}} {
		dst := image.NewRGBA(image.Rect(0, 0, d[0], d[1]))
		var a, b runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&a)
		Scale(dst, src, src.Bounds())
		runtime.ReadMemStats(&b)
		if got := b.TotalAlloc - a.TotalAlloc; got > 1<<20 {
			t.Errorf("4000×3000 -> %v allocated %d bytes", d, got)
		}
	}
}

func BenchmarkScale12MPToBubble(b *testing.B) {
	src := image.NewYCbCr(image.Rect(0, 0, 4000, 3000), image.YCbCrSubsampleRatio420)
	dst := image.NewRGBA(image.Rect(0, 0, 660, 495))
	b.ReportAllocs()
	for b.Loop() {
		Scale(dst, src, src.Bounds())
	}
}
