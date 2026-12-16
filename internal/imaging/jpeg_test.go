package imaging

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"os"
	"runtime"
	"strings"
	"sync"
	"testing"
)

// quadJPEG encodes a w×h picture of four coloured quadrants.
func quadJPEG(t testing.TB, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	q := []color.RGBA{{220, 20, 20, 255}, {20, 220, 20, 255}, {20, 20, 220, 255}, {230, 230, 30, 255}}
	draw.Draw(img, image.Rect(0, 0, w/2, h/2), &image.Uniform{C: q[0]}, image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(w/2, 0, w, h/2), &image.Uniform{C: q[1]}, image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(0, h/2, w/2, h), &image.Uniform{C: q[2]}, image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(w/2, h/2, w, h), &image.Uniform{C: q[3]}, image.Point{}, draw.Src)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func nearRGBA(got, want color.RGBA, tol int) bool {
	return near(got.R, want.R, tol) && near(got.G, want.G, tol) && near(got.B, want.B, tol) && got.A == want.A
}

func TestJPEGScaledSize(t *testing.T) {
	for _, tc := range []struct {
		w, h, minW, minH, n, ow, oh int
	}{
		{800, 600, 100, 75, 1, 100, 75},
		{800, 600, 101, 75, 2, 200, 150},
		{800, 600, 150, 100, 2, 200, 150},
		{800, 600, 800, 600, 8, 800, 600},
		{800, 600, 9000, 1, 8, 800, 600}, // never upscales
		{4000, 3000, 330, 248, 1, 500, 375},
		{4000, 3000, 660, 495, 2, 1000, 750},
		{4000, 3000, 2400, 1800, 5, 2500, 1875},
		{4001, 3001, 1, 1, 1, 501, 376}, // rounds up like libjpeg
		{7, 5, 1, 1, 1, 1, 1},
		{800, 600, 0, 0, 1, 100, 75},
	} {
		n, ow, oh := JPEGScaledSize(tc.w, tc.h, tc.minW, tc.minH)
		if n != tc.n || ow != tc.ow || oh != tc.oh {
			t.Errorf("JPEGScaledSize(%d,%d,%d,%d) = %d %d×%d, want %d %d×%d",
				tc.w, tc.h, tc.minW, tc.minH, n, ow, oh, tc.n, tc.ow, tc.oh)
		}
	}
}

func TestDecodeJPEGScaled(t *testing.T) {
	data := quadJPEG(t, 800, 600)
	for _, tc := range []struct{ minW, minH, w, h int }{
		{100, 75, 100, 75}, {150, 100, 200, 150}, {800, 600, 800, 600}, {5000, 5000, 800, 600},
	} {
		img, err := DecodeJPEGScaled(data, tc.minW, tc.minH)
		if err != nil {
			t.Fatalf("min %d×%d: %v", tc.minW, tc.minH, err)
		}
		if b := img.Bounds(); b.Dx() != tc.w || b.Dy() != tc.h || b.Min != (image.Point{}) {
			t.Fatalf("min %d×%d: bounds %v, want %d×%d", tc.minW, tc.minH, b, tc.w, tc.h)
		}
		w, h := tc.w, tc.h
		for _, p := range []struct {
			x, y int
			c    color.RGBA
		}{
			{w / 4, h / 4, color.RGBA{220, 20, 20, 255}},
			{3 * w / 4, h / 4, color.RGBA{20, 220, 20, 255}},
			{w / 4, 3 * h / 4, color.RGBA{20, 20, 220, 255}},
			{3 * w / 4, 3 * h / 4, color.RGBA{230, 230, 30, 255}},
		} {
			if got := img.RGBAAt(p.x, p.y); !nearRGBA(got, p.c, 8) {
				t.Errorf("%d×%d at (%d,%d) = %v, want %v", w, h, p.x, p.y, got, p.c)
			}
		}
	}
}

func TestDecodeJPEGScaledFixtures(t *testing.T) {
	for _, name := range []string{"progressive.jpg", "gray.jpg"} {
		data, err := os.ReadFile("testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		img, err := DecodeJPEGScaled(data, 16, 12)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if b := img.Bounds(); b.Dx() != 16 || b.Dy() != 12 {
			t.Errorf("%s: %v, want 16×12", name, b)
		}
		ref, _ := jpeg.Decode(bytes.NewReader(data))
		r, g, b, _ := ref.At(32, 24).RGBA()
		want := color.RGBA{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8), 255}
		if got := img.RGBAAt(8, 6); !nearRGBA(got, want, 12) {
			t.Errorf("%s: centre %v, want ~%v", name, got, want)
		}
	}
}

func TestDecodeJPEGScaledRefusesCMYK(t *testing.T) {
	data, err := os.ReadFile("testdata/cmyk.jpg")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeJPEGScaled(data, 8, 8); !errors.Is(err, ErrUnsupported) {
		t.Errorf("CMYK: %v, want ErrUnsupported", err)
	}
}

func TestDecodeJPEGScaledBadInput(t *testing.T) {
	good := quadJPEG(t, 64, 48)
	for name, data := range map[string][]byte{
		"nil":       nil,
		"empty":     {},
		"not jpeg":  []byte("GIF89a not a jpeg at all"),
		"soi only":  {0xFF, 0xD8},
		"header":    good[:20],
		"garbage":   append([]byte{0xFF, 0xD8, 0xFF, 0xC0, 0x00, 0x11}, bytes.Repeat([]byte{0xAB}, 64)...),
		"zero size": zeroSizeJPEG(t, good),
	} {
		if img, err := DecodeJPEGScaled(data, 8, 8); err == nil {
			t.Errorf("%s: decoded %v, want an error", name, img.Bounds())
		}
	}
	// Truncated scan data: libjpeg fills the rest (gray), like browsers.
	big := quadJPEG(t, 640, 480)
	if img, err := DecodeJPEGScaled(big[:len(big)*2/3], 80, 60); err != nil || img.Bounds().Dx() != 80 {
		t.Errorf("truncated: %v, %v", img, err)
	}
}

// zeroSizeJPEG patches good's SOF0 to a 0-pixel height.
func zeroSizeJPEG(t *testing.T, good []byte) []byte {
	data := bytes.Clone(good)
	i := bytes.Index(data, []byte{0xFF, 0xC0})
	if i < 0 {
		t.Fatal("no SOF0")
	}
	data[i+5], data[i+6] = 0, 0
	return data
}

func TestDecodeJPEGScaledLimits(t *testing.T) {
	data := quadJPEG(t, 640, 480)
	if _, err := DecodeJPEGScaledLimit(data, 8, 8, Limits{MaxPixels: 100_000}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("over the pixel limit: %v, want ErrTooLarge", err)
	}
	if _, err := DecodeJPEGScaledLimit(data, 8, 8, Limits{MaxPixels: 640 * 480}); err != nil {
		t.Errorf("at the limit: %v", err)
	}
}

// Decoding a 12 MP photo for a bubble allocates the scaled result only.
func TestDecodeJPEGScaledAllocatesLittle(t *testing.T) {
	data := quadJPEG(t, 4000, 3000)
	var a, b runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&a)
	img, err := DecodeJPEGScaled(data, 330, 248)
	runtime.ReadMemStats(&b)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := b.TotalAlloc-a.TotalAlloc, uint64(len(img.Pix))+64<<10; got > want {
		t.Errorf("allocated %d bytes, want ≤ %d", got, want)
	}
}

func TestDecodeJPEGScaledConcurrent(t *testing.T) {
	data := quadJPEG(t, 320, 240)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 10 {
				if _, err := DecodeJPEGScaled(data, 40, 30); err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	wg.Wait()
}

func FuzzDecodeJPEGScaled(f *testing.F) {
	f.Add(quadJPEG(f, 32, 24))
	for _, name := range []string{"progressive.jpg", "gray.jpg", "cmyk.jpg"} {
		if data, err := os.ReadFile("testdata/" + name); err == nil {
			f.Add(data)
		}
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		img, err := DecodeJPEGScaledLimit(data, 16, 16, Limits{MaxPixels: 1 << 20})
		if err == nil && (img.Bounds().Empty() || len(img.Pix) < img.Stride*img.Bounds().Dy()) {
			t.Fatalf("bad image %v", img.Bounds())
		}
	})
}

func BenchmarkDecodeJPEGScaled12MPToBubble(b *testing.B) {
	data := quadJPEG(b, 4000, 3000)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := DecodeJPEGScaled(data, 660, 495); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkGoJPEGDecode12MP(b *testing.B) {
	data := quadJPEG(b, 4000, 3000)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := jpeg.Decode(bytes.NewReader(data)); err != nil {
			b.Fatal(err)
		}
	}
}

func writeTemp(t testing.TB, data []byte) *os.File {
	t.Helper()
	p := t.TempDir() + "/f.jpg"
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return f
}

// Decoding from an open file streams it (64 KiB reads): the file is never
// held in memory, so a 12 MP photo costs its scaled pixels only.
func TestDecodeJPEGFileScaled(t *testing.T) {
	data := quadJPEG(t, 4000, 3000)
	f := writeTemp(t, data)
	w, h, err := JPEGFileSize(f)
	if err != nil || w != 4000 || h != 3000 {
		t.Fatalf("JPEGFileSize = %d×%d %v", w, h, err)
	}
	var img *image.RGBA
	var a, b runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&a)
	img, err = DecodeJPEGFileScaledLimit(f, 330, 248, Limits{MaxPixels: DefaultMaxPixels})
	runtime.ReadMemStats(&b)
	if err != nil {
		t.Fatal(err)
	}
	if bb := img.Bounds(); bb.Dx() != 500 || bb.Dy() != 375 {
		t.Fatalf("decoded %v, want 500×375", bb)
	}
	if got, want := b.TotalAlloc-a.TotalAlloc, uint64(len(img.Pix))+64<<10; got > want {
		t.Errorf("allocated %d bytes, want ≤ %d", got, want)
	}
	mem, _ := DecodeJPEGScaled(data, 330, 248)
	for i := range img.Pix {
		if img.Pix[i] != mem.Pix[i] {
			t.Fatalf("file and memory decodes differ at byte %d", i)
		}
	}
	// The file position does not matter (reads are positioned).
	if _, err := f.Seek(1234, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeJPEGFileScaledLimit(f, 8, 8, Limits{MaxPixels: DefaultMaxPixels}); err != nil {
		t.Errorf("after a seek: %v", err)
	}
	if _, err := DecodeJPEGFileScaledLimit(f, 8, 8, Limits{MaxPixels: 1000}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("limit: %v", err)
	}
}

func TestDecodeJPEGFileScaledBadInput(t *testing.T) {
	good := quadJPEG(t, 640, 480)
	cmyk, _ := os.ReadFile("testdata/cmyk.jpg")
	for name, c := range map[string]struct {
		data []byte
		want error
	}{
		"empty":    {nil, ErrInvalid},
		"not jpeg": {[]byte("GIF89a"), ErrInvalid},
		"header":   {good[:20], ErrInvalid},
		"cmyk":     {cmyk, ErrUnsupported},
	} {
		f := writeTemp(t, c.data)
		if _, _, err := JPEGFileSize(f); !errors.Is(err, c.want) {
			t.Errorf("%s: size %v, want %v", name, err, c.want)
		}
		if _, err := DecodeJPEGFileScaledLimit(f, 8, 8, Limits{MaxPixels: DefaultMaxPixels}); !errors.Is(err, c.want) {
			t.Errorf("%s: decode %v, want %v", name, err, c.want)
		}
	}
	// Truncated scan data decodes (grey rest).
	f := writeTemp(t, good[:len(good)*2/3])
	if img, err := DecodeJPEGFileScaledLimit(f, 80, 60, Limits{MaxPixels: DefaultMaxPixels}); err != nil || img.Bounds().Dx() != 80 {
		t.Errorf("truncated: %v", err)
	}
	// A closed file.
	cf := writeTemp(t, good)
	cf.Close()
	if _, _, err := JPEGFileSize(cf); err == nil {
		t.Error("closed file")
	}
	if _, err := DecodeJPEGFileScaledLimit(cf, 8, 8, Limits{MaxPixels: DefaultMaxPixels}); err == nil {
		t.Error("closed file decoded")
	}
}

func TestJPEGSize(t *testing.T) {
	if w, h, err := JPEGSize(quadJPEG(t, 64, 48)); err != nil || w != 64 || h != 48 {
		t.Errorf("JPEGSize = %d×%d %v", w, h, err)
	}
	if _, _, err := JPEGSize(nil); !errors.Is(err, ErrInvalid) {
		t.Errorf("empty: %v", err)
	}
}

// An error past the header (a progressive file's later scan header is
// read while decoding) is reported, not a crash or a half picture.
func TestDecodeJPEGScaledErrorWhileDecoding(t *testing.T) {
	data, err := os.ReadFile("testdata/progressive.jpg")
	if err != nil {
		t.Fatal(err)
	}
	first := bytes.Index(data, []byte{0xFF, 0xDA})
	second := bytes.Index(data[first+2:], []byte{0xFF, 0xDA})
	if first < 0 || second < 0 {
		t.Fatal("fixture has no second scan")
	}
	bad := bytes.Clone(data)
	at := first + 2 + second
	bad[at+2], bad[at+3] = 0, 3 // bogus scan header length
	if _, _, err := JPEGSize(bad); err != nil {
		t.Fatalf("header: %v", err)
	}
	if _, err := DecodeJPEGScaled(bad, 16, 12); !errors.Is(err, ErrInvalid) {
		t.Errorf("decode: %v, want ErrInvalid", err)
	}
}

func TestJPEGInfo(t *testing.T) {
	base, err := JPEGInfoOf(quadJPEG(t, 64, 48))
	if err != nil || base.Width != 64 || base.Height != 48 || base.CoefBytes != 0 || base.FullSizeOnly {
		t.Errorf("baseline: %+v %v", base, err)
	}
	prog, err := JPEGInfoOf(mustRead(t, "progressive.jpg"))
	// 64×48: at least the 8×6 luma blocks of 64 16-bit coefficients.
	if err != nil || prog.CoefBytes < 8*6*128 || prog.FullSizeOnly {
		t.Errorf("progressive: %+v %v", prog, err)
	}
	if n, w, h := base.ScaledSize(8, 6); n != 1 || w != 8 || h != 6 {
		t.Errorf("baseline scaled size %d %d×%d", n, w, h)
	}
	f := writeTemp(t, mustRead(t, "progressive.jpg"))
	if fi, err := JPEGFileInfo(f); err != nil || fi != prog {
		t.Errorf("file info %+v %v, want %+v", fi, err, prog)
	}
}

func mustRead(t testing.TB, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// Lossless JPEGs (SOF3) cannot be DCT-scaled: they decode at full size
// instead of failing on the unexpected size.
func TestDecodeJPEGLossless(t *testing.T) {
	data := mustRead(t, "lossless.jpg")
	ll, err := JPEGInfoOf(data)
	// Ubuntu's libjpeg-turbo 2.x rejects the SOF3 marker before it
	// knows the dimensions. Check the specific failure and ensure neither
	// API returns partial data. Backports that can decode run the full test.
	if jpegTurboVersion > 0 && jpegTurboVersion < 3000000 && err != nil {
		if ll != (JPEGInfo{}) || !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "SOF type 0xc3") {
			t.Fatalf("unexpected SOF3 header result: %+v %v", ll, err)
		}
		img, decodeErr := DecodeJPEGScaled(data, 4, 3)
		if img != nil || !errors.Is(decodeErr, ErrInvalid) || !strings.Contains(decodeErr.Error(), "SOF type 0xc3") {
			t.Fatalf("unexpected SOF3 decode result: %v %v", img, decodeErr)
		}
		return
	}
	if err != nil || ll.Width != 32 || ll.Height != 24 || !ll.FullSizeOnly {
		t.Errorf("lossless: %+v %v", ll, err)
	}
	if n, w, h := ll.ScaledSize(4, 3); n != 8 || w != 32 || h != 24 {
		t.Errorf("lossless scaled size %d %d×%d, want full size", n, w, h)
	}
	img, err := DecodeJPEGScaled(data, 4, 3)
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != 32 || b.Dy() != 24 {
		t.Fatalf("decoded %v, want 32×24", b)
	}
	if c := img.RGBAAt(16, 0); c.R < 200 || c.B > 60 {
		t.Errorf("top %v, want red", c)
	}
}

// A progressive file with more scans than allowed is refused while
// decoding (each scan is another pass over the coefficients: a CPU bomb).
func TestDecodeJPEGScanLimit(t *testing.T) {
	data := mustRead(t, "manyscans.jpg") // 97 scans
	if _, err := DecodeJPEGScaledLimit(data, 8, 8, Limits{MaxScans: 50}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("50-scan limit: %v, want ErrTooLarge", err)
	}
	if img, err := DecodeJPEGScaled(data, 32, 24); err != nil || img.Bounds().Dx() != 32 {
		t.Errorf("default limit: %v", err)
	}
	f := writeTemp(t, data)
	if _, err := DecodeJPEGFileScaledLimit(f, 8, 8, Limits{MaxScans: 10}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("file, 10-scan limit: %v", err)
	}
}

// bombJPEG is the 64×48 progressive fixture claiming 3000×16383 pixels:
// libjpeg allocates the coefficients of the claimed size (~150 MB) before
// it finds there is no data for them.
func bombJPEG(t testing.TB) []byte {
	data := bytes.Clone(mustRead(t, "progressive.jpg"))
	i := bytes.Index(data, []byte{0xFF, 0xC2})
	if i < 0 {
		t.Fatal("no SOF2")
	}
	data[i+5], data[i+6] = 0x3F, 0xFF // height 16383
	data[i+7], data[i+8] = 0x0B, 0xB8 // width 3000
	return data
}

func peakRSS(t *testing.T) int64 {
	t.Helper()
	data, err := os.ReadFile("/proc/self/status")
	if err != nil {
		t.Skip("no /proc")
	}
	for _, line := range strings.Split(string(data), "\n") {
		if rest, ok := strings.CutPrefix(line, "VmHWM:"); ok {
			var kb int64
			fmt.Sscan(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(rest), "kB")), &kb)
			return kb << 10
		}
	}
	t.Skip("no VmHWM")
	return 0
}

// libjpeg's working memory is capped (max_memory_to_use): the bomb is
// refused instead of allocating its claimed coefficients.
func TestDecodeJPEGMemoryLimit(t *testing.T) {
	bomb := bombJPEG(t)
	info, err := JPEGInfoOf(bomb)
	if err != nil || info.CoefBytes < 100<<20 {
		t.Fatalf("bomb info %+v %v: the coefficients are not counted", info, err)
	}
	_ = os.WriteFile("/proc/self/clear_refs", []byte("5"), 0)
	before := peakRSS(t)
	if _, err := DecodeJPEGScaledLimit(bomb, 8, 8, Limits{MaxMemory: 16 << 20}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("16 MiB cap: %v, want ErrTooLarge", err)
	}
	if grew := peakRSS(t) - before; grew > 64<<20 {
		t.Errorf("peak RSS grew %d MiB decoding a capped bomb", grew>>20)
	}
	f := writeTemp(t, bomb)
	if _, err := DecodeJPEGFileScaledLimit(f, 8, 8, Limits{MaxMemory: 16 << 20}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("file, 16 MiB cap: %v", err)
	}
	// Within the cap a normal progressive file decodes.
	if _, err := DecodeJPEGScaledLimit(mustRead(t, "progressive.jpg"), 8, 8, Limits{MaxMemory: 4 << 20}); err != nil {
		t.Errorf("progressive within 4 MiB: %v", err)
	}
}
