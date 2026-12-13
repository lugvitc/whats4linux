package gtkui

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/lugvitc/whats4linux/internal/imaging"
)

// quadrantJPEG is a w×h JPEG with four coloured quadrants.
func quadrantJPEG(t testing.TB, w, h int) []byte {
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

// allocated is the bytes f allocates on the Go heap.
func allocated(f func()) uint64 {
	var a, b runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&a)
	f()
	runtime.ReadMemStats(&b)
	return b.TotalAlloc - a.TotalAlloc
}

// A 12 MP photo decodes for a bubble at display size: the decoder
// downsamples while decoding (no full-resolution pixels) and the result
// shows the right quadrants.
func TestDecodeJPEGAtBubbleSize(t *testing.T) {
	data := quadrantJPEG(t, 4000, 3000)
	var d decodedImage
	var err error
	n := allocated(func() { d, err = decodeBytes(data, 660, 496, fitCover, defaultLimits) })
	if err != nil {
		t.Fatal(err)
	}
	if d.W != 660 || d.H != 496 {
		t.Fatalf("decoded %d×%d", d.W, d.H)
	}
	if n > 8<<20 {
		t.Errorf("decoding a 12 MP JPEG for a 660×496 box allocated %d MiB", n>>20)
	}
	for _, c := range []struct {
		x, y int
		want [4]byte
	}{{165, 124, [4]byte{220, 20, 20, 255}}, {495, 124, [4]byte{20, 220, 20, 255}}, {165, 372, [4]byte{20, 20, 220, 255}}, {495, 372, [4]byte{230, 230, 30, 255}}} {
		if got := px(d, c.x, c.y); !near(got, c.want, 10) {
			t.Errorf("(%d,%d) = %v, want %v", c.x, c.y, got, c.want)
		}
	}
}

// The viewer's old decode box (1280×800 × zoom 4): a portrait 12 MP photo
// contained in 4096×3200. x/image/draw's Catmull-Rom scaler (used when
// downscaling by less than 2) needed a 32-byte-per-pixel buffer of the
// destination width × source height (300+ MB) for this.
func TestDecodeJPEGViewerBoxAllocatesLittle(t *testing.T) {
	data := quadrantJPEG(t, 3000, 4000)
	var d decodedImage
	var err error
	n := allocated(func() { d, err = decodeBytes(data, 4096, 3200, fitContain, defaultLimits) })
	if err != nil {
		t.Fatal(err)
	}
	if d.W != 2400 || d.H != 3200 {
		t.Fatalf("decoded %d×%d, want 2400×3200", d.W, d.H)
	}
	if out := uint64(len(d.Pix)); n > 3*out {
		t.Errorf("allocated %d MiB for a %d MiB result", n>>20, out>>20)
	}
}

// CMYK JPEGs (no libjpeg RGB conversion) still decode, through image/jpeg.
func TestDecodeJPEGCMYKFallsBack(t *testing.T) {
	d, err := decodeFile(filepath.Join("testdata", "media", "cmyk.jpg"), 32, 24, fitContain, defaultLimits)
	if err != nil || d.W != 32 || d.H != 24 {
		t.Fatalf("cmyk: %v %d×%d", err, d.W, d.H)
	}
	// magick's gradient runs top (red) to bottom (blue).
	if p := px(d, 16, 1); p[0] < 150 || p[2] > 100 {
		t.Errorf("cmyk top %v, want red", p)
	}
	if p := px(d, 16, 22); p[2] < 150 || p[0] > 100 {
		t.Errorf("cmyk bottom %v, want blue", p)
	}
}

// Size limits apply to JPEGs before decoding.
func TestDecodeJPEGLimits(t *testing.T) {
	data := quadrantJPEG(t, 640, 480)
	small := decodeLimits{MaxFileBytes: 1 << 20, MaxSourcePixels: 100_000, MaxSide: 16384}
	if _, err := decodeBytes(data, 64, 48, fitCover, small); !errors.Is(err, ErrTooLarge) {
		t.Errorf("pixels: %v", err)
	}
	narrow := decodeLimits{MaxFileBytes: 1 << 20, MaxSourcePixels: 1 << 30, MaxSide: 600}
	if _, err := decodeBytes(data, 64, 48, fitCover, narrow); !errors.Is(err, ErrTooLarge) {
		t.Errorf("side: %v", err)
	}
	if _, err := decodeBytes(data[:40], 64, 48, fitCover, defaultLimits); !errors.Is(err, ErrUnsupportedImage) {
		t.Errorf("truncated header: %v", err)
	}
}

// The budget estimate of a JPEG decode follows the box: the scaled output
// (+ libjpeg's rows), plus the coefficients of a progressive file.
func TestJPEGDecodeCostFollowsBox(t *testing.T) {
	data := quadrantJPEG(t, 4000, 3000)
	bubble, err := jpegDecodeCost(jpegInput{data: data}, textureKey{W: 660, H: 496, Fit: fitCover})
	if err != nil {
		t.Fatal(err)
	}
	// 1000×750 (2/8) RGBA + the destination + row buffers.
	if bubble < 1000*750*4 || bubble > 8<<20 {
		t.Errorf("bubble estimate %d", bubble)
	}
	full, err := jpegDecodeCost(jpegInput{data: data}, textureKey{W: 4096, H: 4096, Fit: fitContain})
	if err != nil || full < 4000*3000*4 {
		t.Errorf("full-size estimate %d %v", full, err)
	}
	progData := mediaTestdata(t, "progressive.jpg")
	info, _ := imaging.JPEGInfoOf(progData)
	prog, err := jpegDecodeCost(jpegInput{data: progData}, textureKey{W: 32, H: 16, Fit: fitCover})
	if err != nil || info.CoefBytes == 0 || prog < info.CoefBytes {
		t.Errorf("progressive estimate %d %v (coefficients %d)", prog, err, info.CoefBytes)
	}
	if _, err := jpegDecodeCost(jpegInput{data: []byte{0xFF, 0xD8, 0xFF}}, textureKey{W: 8, H: 8}); !errors.Is(err, ErrUnsupportedImage) {
		t.Errorf("bad header: %v", err)
	}
	// CMYK (image/jpeg at full size): the full-size estimate.
	if c, err := jpegDecodeCost(jpegInput{data: mediaTestdata(t, "cmyk.jpg")}, textureKey{W: 8, H: 8}); err != nil || c != 64*48*costJPEG {
		t.Errorf("cmyk estimate %d %v", c, err)
	}
}

// A media file is read into one buffer of its size (io.ReadAll grew a
// buffer by doubling: about twice the file per decode).
func TestReadMediaFileAllocatesItsSize(t *testing.T) {
	p := filepath.Join(t.TempDir(), "photo.jpg")
	const size = 5<<20 + 123
	if err := os.WriteFile(p, make([]byte, size), 0o600); err != nil {
		t.Fatal(err)
	}
	var data []byte
	var err error
	n := allocated(func() { data, err = readMediaFile(p, 64<<20) })
	if err != nil || len(data) != size {
		t.Fatalf("read %d bytes, %v", len(data), err)
	}
	if n > size+64<<10 {
		t.Errorf("reading a %d-byte file allocated %d bytes", size, n)
	}
	// An empty file reads as empty.
	e := filepath.Join(t.TempDir(), "empty")
	if err := os.WriteFile(e, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if b, err := readMediaFile(e, 10); err != nil || len(b) != 0 {
		t.Errorf("empty file: %d %v", len(b), err)
	}
}

// noisyJPEG is a w×h JPEG that compresses like a photo (a few bytes per
// pixel at q90).
func noisyJPEG(t testing.TB, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	x := uint32(7)
	for i := range img.Pix {
		x ^= x << 13
		x ^= x >> 17
		x ^= x << 5
		img.Pix[i] = uint8(x)
		if i%4 == 3 {
			img.Pix[i] = 255
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// The loader streams JPEG files through libjpeg: the file is never read
// into memory (a 12 MP photo is several MB; every decode read it whole).
func TestDecodeRequestStreamsJPEG(t *testing.T) {
	data := noisyJPEG(t, 3000, 2000)
	p := filepath.Join(t.TempDir(), "photo.jpg")
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	var r decodeResult
	var err error
	n := allocated(func() { r, err = decodeRequest(textureKey{Path: p, W: 330, H: 220, Fit: fitCover}) })
	if err != nil {
		t.Fatal(err)
	}
	if r.Img.W != 330 || r.Img.H != 220 {
		t.Fatalf("decoded %d×%d", r.Img.W, r.Img.H)
	}
	if n > uint64(len(data))/4 {
		t.Errorf("decoding a %d KiB file allocated %d KiB", len(data)>>10, n>>10)
	}
}

// Through the loader path: EXIF orientation (read from the file's head)
// and the CMYK fallback (image/jpeg on the whole file).
func TestDecodeRequestJPEGOrientationAndCMYK(t *testing.T) {
	r, err := decodeRequest(textureKey{Path: filepath.Join("testdata", "media", "exif6.jpg"), W: 32, H: 64, Fit: fitContain})
	if err != nil || r.Img.W != 32 || r.Img.H != 64 {
		t.Fatalf("exif6: %v %d×%d", err, r.Img.W, r.Img.H)
	}
	if !near(px(r.Img, 16, 8), [4]byte{0xFF, 0, 0, 0xFF}, 40) {
		t.Fatalf("exif6 not rotated: top %v", px(r.Img, 16, 8))
	}
	r, err = decodeRequest(textureKey{Path: filepath.Join("testdata", "media", "cmyk.jpg"), W: 32, H: 24, Fit: fitContain})
	if err != nil || r.Img.W != 32 {
		t.Fatalf("cmyk: %v %d×%d", err, r.Img.W, r.Img.H)
	}
	// A JPEG header with nothing decodable.
	bad := filepath.Join(t.TempDir(), "bad.jpg")
	if err := os.WriteFile(bad, []byte{0xFF, 0xD8, 0xFF, 0xE0, 0, 4, 0, 0}, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := decodeRequest(textureKey{Path: bad, W: 8, H: 8}); !errors.Is(err, ErrUnsupportedImage) {
		t.Fatalf("bad jpeg: %v", err)
	}
}

// withLateFrame puts five 64 KiB APP2 segments between SOI and the rest:
// the frame header (SOF2 of a progressive file) lands past the 256 KiB
// head the loader reads to sniff a file.
func withLateFrame(t *testing.T, data []byte) []byte {
	t.Helper()
	out := append([]byte(nil), data[:2]...)
	seg := make([]byte, 65533)
	for range 5 {
		out = append(out, 0xFF, 0xE2, 0xFF, 0xFF)
		out = append(out, seg...)
	}
	return append(out, data[2:]...)
}

// A progressive file whose frame header comes late is still costed with
// its coefficients (libjpeg reads the headers; a head-only scan for SOF2
// missed it and under-reserved the budget).
func TestJPEGDecodeCostLateFrame(t *testing.T) {
	data := withLateFrame(t, mediaTestdata(t, "progressive.jpg"))
	if len(data) <= mediaHeadBytes {
		t.Fatal("frame header not past the head")
	}
	p := filepath.Join(t.TempDir(), "late.jpg")
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	info, err := imaging.JPEGFileInfo(f)
	if err != nil || info.CoefBytes == 0 {
		t.Fatalf("info %+v %v", info, err)
	}
	cost, err := jpegDecodeCost(jpegInput{f: f, head: data[:mediaHeadBytes]}, textureKey{W: 32, H: 16, Fit: fitCover})
	if err != nil || cost < info.CoefBytes {
		t.Errorf("cost %d %v, want ≥ the %d coefficient bytes", cost, err, info.CoefBytes)
	}
	if r, err := decodeRequest(textureKey{Path: p, W: 32, H: 16, Fit: fitCover}); err != nil || r.Img.W != 32 {
		t.Errorf("decode: %v", err)
	}
}

// libjpeg may not use more than the decode reserved: a file whose headers
// claim far more than its data (3000×16383 progressive: ~150 MB of
// coefficients) is refused within the budget instead of allocating it.
func TestDecodeJPEGBombWithinBudget(t *testing.T) {
	data := bytes.Clone(mediaTestdata(t, "progressive.jpg"))
	i := bytes.Index(data, []byte{0xFF, 0xC2})
	data[i+5], data[i+6], data[i+7], data[i+8] = 0x3F, 0xFF, 0x0B, 0xB8
	p := filepath.Join(t.TempDir(), "bomb.jpg")
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	withBudget(t, 64<<20)
	if _, err := decodeRequest(textureKey{Path: p, W: 64, H: 64, Fit: fitCover}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("bomb over the budget: %v", err)
	}
}
