package fake

import (
	"bytes"
	_ "embed"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// sampleWebM is a 1 s, 320×240 VP8 test pattern without audio, made with
// `gst-launch-1.0 videotestsrc num-buffers=30 ! vp8enc ! webmmux ! filesink`.
//
//go:embed testdata/sample.webm
var sampleWebM []byte

// stickerAnimWebP is a 160×160 animated WebP sticker (8 frames, 125 ms,
// lossy with alpha, round), made with `ffmpeg -f lavfi -i
// "testsrc2=s=160x160:r=8:d=1,format=rgba,geq=r='r(X,Y)':g='g(X,Y)':b='b(X,Y)':a='if(lt(hypot(X-80,Y-80),72),255,0)'"
// -loop 0 -c:v libwebp_anim -lossless 0 -q:v 60 sticker_anim.webp`.
//
//go:embed testdata/sticker_anim.webp
var stickerAnimWebP []byte

const (
	sampleWidth    = 320
	sampleHeight   = 240
	sampleDuration = time.Second

	stickerAnimSide = 160 // stickerAnimWebP is square

	thumbMax   = 96   // longest side of generated thumbnails
	wavRate    = 8000 // Hz, 8-bit unsigned mono
	wavToneHz  = 440
	wavHeader  = 44
	maxGenSide = 4096 // generated image bound
)

// thumbSize scales w×h so the longest side is at most thumbMax (≥ 1 px).
func thumbSize(w, h int) (int, int) {
	if w <= thumbMax && h <= thumbMax {
		return w, h
	}
	if w >= h {
		return thumbMax, max(1, h*thumbMax/w)
	}
	return max(1, w*thumbMax/h), thumbMax
}

var genPalette = []color.RGBA{
	{0x1F, 0x8A, 0x70, 0xFF}, {0x3B, 0x6E, 0xD9, 0xFF}, {0xC2, 0x4D, 0x7B, 0xFF},
	{0xD9, 0x82, 0x2B, 0xFF}, {0x7A, 0x4F, 0xC9, 0xFF}, {0x2B, 0xA3, 0xC9, 0xFF},
	{0xE0, 0x5A, 0x47, 0xFF}, {0x55, 0x8B, 0x2F, 0xFF},
}

// shape is a circle or rectangle in coordinates relative to the image
// (0..1), so a thumbnail looks like its full image.
type shape struct {
	circle     bool
	x, y, r, h float64
	c          color.RGBA
}

// pngKey identifies a generated picture; genCache memoises them (the
// fixtures of every New call reuse the bytes, which are never modified).
type pngKey struct {
	w, h, variant int
	seed          int64
	sticker       bool
}

var genCache sync.Map // pngKey or time.Duration -> []byte

// genPNG renders a deterministic picture for (seed, variant): a diagonal
// gradient with a few shapes; sticker pictures have a transparent
// background and one large disc. Sizes are clamped to 1..maxGenSide. The
// result is shared: never modify it.
func genPNG(w, h int, seed int64, variant int, sticker bool) []byte {
	w, h = min(max(w, 1), maxGenSide), min(max(h, 1), maxGenSide)
	k := pngKey{w, h, variant, seed, sticker}
	if v, ok := genCache.Load(k); ok {
		return v.([]byte)
	}
	data := renderPNG(w, h, seed, variant, sticker)
	genCache.Store(k, data)
	return data
}

func renderPNG(w, h int, seed int64, variant int, sticker bool) []byte {
	rng := rand.New(rand.NewPCG(uint64(seed), uint64(variant)*0x9E37+0x51))
	a := genPalette[(variant+int(uint64(seed)%8))%len(genPalette)]
	b := genPalette[(variant*3+1)%len(genPalette)]
	shapes := make([]shape, 3+rng.IntN(3))
	for i := range shapes {
		shapes[i] = shape{
			circle: rng.IntN(2) == 0,
			x:      rng.Float64(), y: rng.Float64(),
			r: 0.08 + rng.Float64()*0.2, h: 0.05 + rng.Float64()*0.2,
			c: lightenRGBA(genPalette[rng.IntN(len(genPalette))]),
		}
	}
	if sticker {
		shapes = []shape{{circle: true, x: 0.5, y: 0.5, r: 0.42, c: a}, {circle: true, x: 0.36, y: 0.4, r: 0.06, c: color.RGBA{0xFF, 0xFF, 0xFF, 0xFF}}, {circle: true, x: 0.64, y: 0.4, r: 0.06, c: color.RGBA{0xFF, 0xFF, 0xFF, 0xFF}}}
	}
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			fx, fy := (float64(x)+0.5)/float64(w), (float64(y)+0.5)/float64(h)
			px := color.NRGBA{}
			if !sticker {
				t := (fx + fy) / 2
				px = color.NRGBA{mix(a.R, b.R, t), mix(a.G, b.G, t), mix(a.B, b.B, t), 0xFF}
			}
			for _, s := range shapes {
				if s.contains(fx, fy, float64(w)/float64(h)) {
					px = color.NRGBA{s.c.R, s.c.G, s.c.B, 0xFF}
				}
			}
			img.SetNRGBA(x, y, px)
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img) // writing to memory cannot fail
	return buf.Bytes()
}

// contains reports whether the relative point (x, y) is inside s; aspect
// (w/h) keeps circles round (radii are relative to the shorter side).
func (s shape) contains(x, y, aspect float64) bool {
	if s.circle {
		dx, dy := (x-s.x)*aspect, y-s.y
		if aspect < 1 { // tall: normalise by the width
			dx, dy = x-s.x, (y-s.y)/aspect
		}
		return dx*dx+dy*dy <= s.r*s.r
	}
	return math.Abs(x-s.x) <= s.r && math.Abs(y-s.y) <= s.h
}

func mix(a, b uint8, t float64) uint8 { return uint8(float64(a) + (float64(b)-float64(a))*t) }

func lightenRGBA(c color.RGBA) color.RGBA {
	return color.RGBA{lighten(c.R), lighten(c.G), lighten(c.B), 0xFF}
}

// genWAV renders d of a quiet 440 Hz sine as 8 kHz 8-bit mono PCM WAV
// (memoised and shared: never modify the result).
func genWAV(d time.Duration) []byte {
	if v, ok := genCache.Load(d); ok {
		return v.([]byte)
	}
	data := renderWAV(d)
	genCache.Store(d, data)
	return data
}

func renderWAV(d time.Duration) []byte {
	n := int(d.Seconds() * wavRate)
	n = max(n, 0)
	buf := bytes.NewBuffer(make([]byte, 0, wavHeader+n))
	w := func(v any) { _ = binary.Write(buf, binary.LittleEndian, v) } // in-memory writes cannot fail
	buf.WriteString("RIFF")
	w(uint32(36 + n))
	buf.WriteString("WAVEfmt ")
	w(uint32(16))      // fmt chunk size
	w(uint16(1))       // PCM
	w(uint16(1))       // mono
	w(uint32(wavRate)) // sample rate
	w(uint32(wavRate)) // byte rate
	w(uint16(1))       // block align
	w(uint16(8))       // bits per sample
	buf.WriteString("data")
	w(uint32(n))
	for i := 0; i < n; i++ {
		v := 128 + 24*math.Sin(2*math.Pi*wavToneHz*float64(i)/wavRate)
		buf.WriteByte(uint8(math.Round(v)))
	}
	return buf.Bytes()
}

// wavDuration reads the duration of a WAV made by genWAV.
func wavDuration(data []byte) (time.Duration, error) {
	if len(data) < wavHeader || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WAVE" || string(data[36:40]) != "data" {
		return 0, errors.New("fake: not a WAV file")
	}
	rate := binary.LittleEndian.Uint32(data[24:28])
	byteRate := binary.LittleEndian.Uint32(data[28:32])
	n := binary.LittleEndian.Uint32(data[40:44])
	if rate == 0 || byteRate == 0 {
		return 0, errors.New("fake: WAV without rate")
	}
	return time.Duration(n) * time.Second / time.Duration(byteRate), nil
}

// genPDF renders a minimal one-page PDF (A4) showing title.
func genPDF(title string) []byte {
	esc := strings.NewReplacer(`\`, `\\`, "(", `\(`, ")", `\)`).Replace
	safe := strings.Map(func(r rune) rune {
		if r < 0x20 || r > 0x7E {
			return '?'
		}
		return r
	}, title)
	content := fmt.Sprintf("BT /F1 18 Tf 56 770 Td (%s) Tj ET\nBT /F1 11 Tf 56 740 Td (Generated by the whats4linux fake backend.) Tj ET\n", esc(safe))
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(content), content),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	}
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n")
	offs := make([]int, len(objs))
	for i, o := range objs {
		offs[i] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, o := range offs {
		fmt.Fprintf(&buf, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xref)
	return buf.Bytes()
}

// writeAssets writes the generated files into dir (0700, created if
// needed; a symlinked dir is refused). Each file is written to a temp file
// and renamed over the target, so an existing symlink at the target is
// replaced, never followed. Files are 0600.
func writeAssets(dir string, assets map[string][]byte) error {
	if len(assets) == 0 {
		return nil
	}
	if dir == "" {
		return errors.New("fake: media dir not set")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("fake: media dir: %w", err)
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		return fmt.Errorf("fake: media dir: %w", err)
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return fmt.Errorf("fake: media dir %s is not a plain directory", dir)
	}
	names := make([]string, 0, len(assets))
	for n := range assets {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		if n == "" || n != filepath.Base(n) || n == "." || n == ".." {
			return fmt.Errorf("fake: bad asset name %q", n)
		}
		if err := writeFileAtomic(dir, n, assets[n], 0o600); err != nil {
			return err
		}
	}
	return nil
}

// writeFileAtomic writes data to dir/name through a temp file and rename.
func writeFileAtomic(dir, name string, data []byte, perm os.FileMode) error {
	f, err := os.CreateTemp(dir, ".asset-*.tmp")
	if err != nil {
		return fmt.Errorf("fake: create %s: %w", name, err)
	}
	tmp := f.Name()
	_, werr := f.Write(data)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Chmod(tmp, perm)
	}
	if werr == nil {
		werr = os.Rename(tmp, filepath.Join(dir, name))
	}
	if werr != nil {
		os.Remove(tmp)
		return fmt.Errorf("fake: write %s: %w", name, werr)
	}
	return nil
}
