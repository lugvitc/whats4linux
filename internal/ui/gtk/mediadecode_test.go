package gtkui

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func mediaTestdata(t testing.TB, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "media", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// px returns the premultiplied RGBA of (x, y).
func px(d decodedImage, x, y int) [4]byte {
	i := y*d.Stride + x*4
	return [4]byte{d.Pix[i], d.Pix[i+1], d.Pix[i+2], d.Pix[i+3]}
}

func near(a, b [4]byte, tol int) bool {
	for i := range a {
		if d := int(a[i]) - int(b[i]); d > tol || d < -tol {
			return false
		}
	}
	return true
}

func encodePNG(t testing.TB, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// halves is a w×h image whose left half is a and right half b.
func halves(w, h int, a, b color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := a
			if x >= w/2 {
				c = b
			}
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

var (
	red   = color.NRGBA{0xFF, 0, 0, 0xFF}
	blue  = color.NRGBA{0, 0, 0xFF, 0xFF}
	green = color.NRGBA{0, 0xFF, 0, 0xFF}
)

func TestDecodeFile(t *testing.T) {
	dir := filepath.Join("testdata", "media")

	// JPEG with EXIF orientation 6: 64×32 (red | blue) shows as 32×64 with
	// red on top.
	d, err := decodeFile(filepath.Join(dir, "exif6.jpg"), 32, 64, fitContain, defaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	if d.W != 32 || d.H != 64 || d.Stride != 32*4 || len(d.Pix) != 32*64*4 {
		t.Fatalf("exif6: %d×%d stride %d", d.W, d.H, d.Stride)
	}
	if !near(px(d, 16, 8), [4]byte{0xFF, 0, 0, 0xFF}, 40) || !near(px(d, 16, 56), [4]byte{0, 0, 0xFF, 0xFF}, 40) {
		t.Fatalf("exif6 not rotated: top %v bottom %v", px(d, 16, 8), px(d, 16, 56))
	}

	// PNG alpha is premultiplied.
	d, err = decodeFile(filepath.Join(dir, "alpha.png"), 16, 16, fitContain, defaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	if got := px(d, 0, 0); !near(got, [4]byte{128, 0, 0, 128}, 1) {
		t.Fatalf("alpha.png (0,0) = %v, want premultiplied red/128", got)
	}
	if got := px(d, 0, 5); got[3] != 0 || got[1] != 0 {
		t.Fatalf("transparent pixel not premultiplied: %v", got)
	}

	// Still WebP.
	d, err = decodeFile(filepath.Join(dir, "still.webp"), 48, 48, fitContain, defaultLimits)
	if err != nil || d.W != 48 || d.H != 48 {
		t.Fatalf("still.webp: %v %d×%d", err, d.W, d.H)
	}

	// An animated WebP decodes its first frame as a still.
	d, err = decodeFile(filepath.Join(dir, "anim_lossless.webp"), 96, 96, fitContain, defaultLimits)
	if err != nil || d.W != 96 || d.H != 96 {
		t.Fatalf("anim first frame: %v %d×%d", err, d.W, d.H)
	}

	// GIF: the first frame.
	pal := image.NewPaletted(image.Rect(0, 0, 10, 10), []color.Color{red, blue})
	g := &gif.GIF{Image: []*image.Paletted{pal, image.NewPaletted(image.Rect(0, 0, 10, 10), []color.Color{blue, red})}, Delay: []int{10, 10}}
	var gbuf bytes.Buffer
	if err := gif.EncodeAll(&gbuf, g); err != nil {
		t.Fatal(err)
	}
	d, err = decodeBytes(gbuf.Bytes(), 10, 10, fitCover, defaultLimits)
	if err != nil || !near(px(d, 5, 5), [4]byte{0xFF, 0, 0, 0xFF}, 0) {
		t.Fatalf("gif first frame: %v %v", err, px(d, 5, 5))
	}

	// Missing and non-regular files.
	if _, err := decodeFile(filepath.Join(dir, "missing.png"), 10, 10, fitCover, defaultLimits); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing: %v", err)
	}
	if _, err := decodeFile(dir, 10, 10, fitCover, defaultLimits); err == nil {
		t.Fatal("directory decoded")
	}
}

func TestDecodeCoverCropAndContain(t *testing.T) {
	// 200×100, left red right blue; three vertical bands make the centre
	// crop visible: red | green | blue.
	img := image.NewNRGBA(image.Rect(0, 0, 300, 100))
	for y := 0; y < 100; y++ {
		for x := 0; x < 300; x++ {
			c := red
			switch {
			case x >= 200:
				c = blue
			case x >= 100:
				c = green
			}
			img.SetNRGBA(x, y, c)
		}
	}
	data := encodePNG(t, img)

	// Cover into a square: the centre 100×100 (green) fills it.
	d, err := decodeBytes(data, 50, 50, fitCover, defaultLimits)
	if err != nil || d.W != 50 || d.H != 50 {
		t.Fatalf("cover: %v %d×%d", err, d.W, d.H)
	}
	for _, p := range [][2]int{{2, 25}, {25, 25}, {47, 25}} {
		if got := px(d, p[0], p[1]); !near(got, [4]byte{0, 0xFF, 0, 0xFF}, 8) {
			t.Fatalf("cover pixel %v = %v, want green", p, got)
		}
	}
	// Cover into a tall box crops the width; into a wide box the height.
	tall := encodePNG(t, halves(100, 300, red, blue))
	if d, err = decodeBytes(tall, 60, 20, fitCover, defaultLimits); err != nil || d.W != 60 || d.H != 20 {
		t.Fatalf("cover wide box: %v %d×%d", err, d.W, d.H)
	}

	// Contain keeps the aspect ratio and never upscales.
	if d, err = decodeBytes(data, 60, 60, fitContain, defaultLimits); err != nil || d.W != 60 || d.H != 20 {
		t.Fatalf("contain: %v %d×%d", err, d.W, d.H)
	}
	if d, err = decodeBytes(data, 1000, 1000, fitContain, defaultLimits); err != nil || d.W != 300 || d.H != 100 {
		t.Fatalf("contain upscaled: %v %d×%d", err, d.W, d.H)
	}
	// Contain with a small downscale (≤ 2×) uses the better filter path.
	if d, err = decodeBytes(data, 200, 200, fitContain, defaultLimits); err != nil || d.W != 200 {
		t.Fatalf("contain catmull: %v %d×%d", err, d.W, d.H)
	}
	// Cover with upscaling (a tiny image into a big box).
	tiny := encodePNG(t, halves(2, 2, red, blue))
	if d, err = decodeBytes(tiny, 300, 300, fitCover, defaultLimits); err != nil || d.W != 300 || d.H != 300 {
		t.Fatalf("cover upscale: %v %d×%d", err, d.W, d.H)
	}
	// JPEG without EXIF.
	var jbuf bytes.Buffer
	if err := jpeg.Encode(&jbuf, halves(40, 20, red, blue), nil); err != nil {
		t.Fatal(err)
	}
	if d, err = decodeBytes(jbuf.Bytes(), 40, 20, fitCover, defaultLimits); err != nil || d.W != 40 || d.H != 20 {
		t.Fatalf("jpeg: %v", err)
	}
}

func TestDecodeRejectsBombs(t *testing.T) {
	dir := filepath.Join("testdata", "media")
	bomb := mediaTestdata(t, "bomb.png")
	if _, err := decodeBytes(bomb, 100, 100, fitCover, defaultLimits); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("bomb.png: %v", err)
	}
	if _, err := decodeFile(filepath.Join(dir, "bomb.png"), 100, 100, fitCover, defaultLimits); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("bomb.png file: %v", err)
	}
	// One side over MaxSide, within the pixel budget.
	lim := decodeLimits{MaxFileBytes: 1 << 20, MaxSourcePixels: 1 << 40, MaxSide: 100}
	if _, err := decodeBytes(encodePNG(t, image.NewNRGBA(image.Rect(0, 0, 101, 1))), 10, 10, fitCover, lim); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("side: %v", err)
	}
	lim = decodeLimits{MaxFileBytes: 1 << 20, MaxSourcePixels: 99, MaxSide: 1000}
	if _, err := decodeBytes(encodePNG(t, image.NewNRGBA(image.Rect(0, 0, 10, 10))), 10, 10, fitCover, lim); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("pixels: %v", err)
	}
	// File larger than MaxFileBytes: refused before reading it all.
	lim = decodeLimits{MaxFileBytes: 64, MaxSourcePixels: 1 << 20, MaxSide: 1000}
	if _, err := decodeFile(filepath.Join(dir, "still.webp"), 10, 10, fitCover, lim); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("file size: %v", err)
	}
	if _, err := decodeBytes(mediaTestdata(t, "still.webp"), 10, 10, fitCover, lim); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("byte size: %v", err)
	}
	// Garbage, empty, truncated and lying headers.
	for name, data := range map[string][]byte{
		"empty":     nil,
		"garbage":   []byte("definitely not an image"),
		"png head":  bomb[:20],
		"jpeg head": {0xFF, 0xD8, 0xFF, 0xE0, 0, 0},
		"gif head":  []byte("GIF89a"),
		"webp head": []byte("RIFF\x04\x00\x00\x00WEBP"),
		"png body":  append(encodePNG(t, image.NewNRGBA(image.Rect(0, 0, 4, 4)))[:40:40], make([]byte, 8)...),
	} {
		if _, err := decodeBytes(data, 10, 10, fitCover, defaultLimits); !errors.Is(err, ErrUnsupportedImage) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Bad boxes.
	for _, box := range [][2]int{{0, 10}, {10, -1}, {maxBoxSide + 1, 10}} {
		if _, err := decodeBytes(encodePNG(t, image.NewNRGBA(image.Rect(0, 0, 4, 4))), box[0], box[1], fitCover, defaultLimits); !errors.Is(err, ErrUnsupportedImage) {
			t.Errorf("box %v: %v", box, err)
		}
	}
	// A zero-sized header.
	if err := checkSize(0, 5, defaultLimits); !errors.Is(err, ErrUnsupportedImage) {
		t.Fatal(err)
	}
}

func TestReadMediaFileGrows(t *testing.T) {
	// Exactly MaxFileBytes is read; one byte less refuses the file.
	p := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(p, make([]byte, 100), 0o600); err != nil {
		t.Fatal(err)
	}
	if b, err := readMediaFile(p, 100); err != nil || len(b) != 100 {
		t.Fatalf("exact size: %v", err)
	}
	if _, err := readMediaFile(p, 99); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("too large: %v", err)
	}
}

// exifJPEG returns a JPEG with an APP1 EXIF segment holding tiff.
func exifJPEG(t *testing.T, img image.Image, tiff []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 100}); err != nil {
		t.Fatal(err)
	}
	payload := append([]byte("Exif\x00\x00"), tiff...)
	seg := []byte{0xFF, 0xE1, byte((len(payload) + 2) >> 8), byte(len(payload) + 2)}
	out := append([]byte{0xFF, 0xD8}, seg...)
	out = append(out, payload...)
	return append(out, buf.Bytes()[2:]...)
}

// orientTIFF is a TIFF header with IFD0 holding orientation o (byte order
// bo; typ is the field type).
func orientTIFF(bo binary.ByteOrder, o, typ uint16) []byte {
	b := make([]byte, 26)
	if bo == binary.LittleEndian {
		copy(b, "II")
	} else {
		copy(b, "MM")
	}
	bo.PutUint16(b[2:], 42)
	bo.PutUint32(b[4:], 8)
	bo.PutUint16(b[8:], 1)
	bo.PutUint16(b[10:], 0x0112)
	bo.PutUint16(b[12:], typ)
	bo.PutUint32(b[14:], 1)
	bo.PutUint16(b[18:], o)
	return b
}

func TestEXIFOrientations(t *testing.T) {
	// A 4×2 source with a distinct colour per corner pixel region:
	// TL red, TR green, BL blue, BR white.
	src := image.NewNRGBA(image.Rect(0, 0, 40, 20))
	white := color.NRGBA{0xFF, 0xFF, 0xFF, 0xFF}
	for y := 0; y < 20; y++ {
		for x := 0; x < 40; x++ {
			c := red
			switch {
			case x >= 20 && y < 10:
				c = green
			case x < 20 && y >= 10:
				c = blue
			case x >= 20 && y >= 10:
				c = white
			}
			src.SetNRGBA(x, y, c)
		}
	}
	R, G, B, W := [4]byte{255, 0, 0, 255}, [4]byte{0, 255, 0, 255}, [4]byte{0, 0, 255, 255}, [4]byte{255, 255, 255, 255}
	// Expected top-left / top-right / bottom-left of the displayed image.
	want := map[uint16][3][4]byte{
		1: {R, G, B}, 2: {G, R, W}, 3: {W, B, G}, 4: {B, W, R},
		5: {R, B, G}, 6: {B, R, W}, 7: {W, G, B}, 8: {G, W, R},
	}
	for o := uint16(1); o <= 8; o++ {
		for _, bo := range []binary.ByteOrder{binary.LittleEndian, binary.BigEndian} {
			data := exifJPEG(t, src, orientTIFF(bo, o, 3))
			if got := jpegOrientation(data); got != int(o) {
				t.Fatalf("orientation %d (%v): read %d", o, bo, got)
			}
			bw, bh := 40, 20
			if o >= 5 {
				bw, bh = 20, 40
			}
			d, err := decodeBytes(data, bw, bh, fitCover, defaultLimits)
			if err != nil || d.W != bw || d.H != bh {
				t.Fatalf("orientation %d: %v %d×%d", o, err, d.W, d.H)
			}
			w := want[o]
			got := [3][4]byte{px(d, 2, 2), px(d, d.W-3, 2), px(d, 2, d.H-3)}
			for i := range got {
				if !near(got[i], w[i], 60) {
					t.Fatalf("orientation %d corner %d: %v, want %v", o, i, got[i], w[i])
				}
			}
		}
	}
}

func TestJPEGOrientationMalformed(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	le := binary.LittleEndian
	valid := orientTIFF(le, 6, 3)
	cases := map[string][]byte{
		"not jpeg":       []byte("PNG"),
		"no exif":        exifJPEG(t, img, nil)[:2],
		"bad type":       exifJPEG(t, img, orientTIFF(le, 6, 4)),
		"value 0":        exifJPEG(t, img, orientTIFF(le, 0, 3)),
		"value 9":        exifJPEG(t, img, orientTIFF(le, 9, 3)),
		"bad order":      exifJPEG(t, img, append([]byte("XX"), valid[2:]...)),
		"bad magic":      exifJPEG(t, img, append([]byte("II\x2b\x00"), valid[4:]...)),
		"short tiff":     exifJPEG(t, img, valid[:6]),
		"ifd past end":   exifJPEG(t, img, append(append([]byte{}, valid[:4]...), 0xFF, 0, 0, 0)),
		"entry past end": exifJPEG(t, img, valid[:14]),
		"zero count": func() []byte {
			v := append([]byte{}, valid...)
			le.PutUint32(v[14:], 0)
			return exifJPEG(t, img, v)
		}(),
		"other tag": func() []byte {
			v := append([]byte{}, valid...)
			le.PutUint16(v[10:], 0x0110)
			return exifJPEG(t, img, v)
		}(),
		"bad segment length": {0xFF, 0xD8, 0xFF, 0xE1, 0x00, 0x01, 0, 0},
		"segment too long":   {0xFF, 0xD8, 0xFF, 0xE1, 0x7F, 0xFF, 0, 0},
		"not a marker":       {0xFF, 0xD8, 0x00, 0xE1, 0, 0, 0, 0},
		"fill and rst":       {0xFF, 0xD8, 0xFF, 0xFF, 0xD0, 0xFF, 0x01, 0xFF, 0xD9, 0, 0},
		"sos first":          {0xFF, 0xD8, 0xFF, 0xDA, 0, 4, 0, 0},
	}
	for name, data := range cases {
		if got := jpegOrientation(data); got != 1 {
			t.Errorf("%s: %d", name, got)
		}
	}
	// A non-EXIF APP segment before the EXIF one is skipped.
	jfif := exifJPEG(t, img, valid)
	app0 := []byte{0xFF, 0xE0, 0x00, 0x04, 0x00, 0x00}
	data := append(append([]byte{0xFF, 0xD8}, app0...), jfif[2:]...)
	if got := jpegOrientation(data); got != 6 {
		t.Fatalf("after APP0: %d", got)
	}
}

func TestOrientRGBADefault(t *testing.T) {
	// Orientation values outside 2..8 leave the image alone.
	d := scaleInto(halves(4, 2, red, blue), 4, 2, fitCover, 9)
	if d.W != 4 || d.H != 2 {
		t.Fatalf("%d×%d", d.W, d.H)
	}
}

// TestReadMediaFileFIFO: a FIFO at a media path is refused at once (the
// open does not wait for a writer, which would pin a decode worker).
func TestReadMediaFileFIFO(t *testing.T) {
	p := filepath.Join(t.TempDir(), "pipe.jpg")
	if err := syscall.Mkfifo(p, 0o600); err != nil {
		t.Skip("mkfifo:", err)
	}
	done := make(chan error, 1)
	go func() { _, err := readMediaFile(p, 1<<20); done <- err }()
	select {
	case err := <-done:
		if !errors.Is(err, ErrUnsupportedImage) {
			t.Fatalf("fifo: %v", err)
		}
	case <-time.After(3 * time.Second):
		// Unblock the stuck open so the test binary can exit.
		if f, err := os.OpenFile(p, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			f.Close()
		}
		t.Fatal("readMediaFile blocked on a FIFO")
	}
}
