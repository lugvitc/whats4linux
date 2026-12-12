package gtkui

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"
	"time"
)

// vp8lOf returns the VP8L bitstream of a simple lossless still WebP.
func vp8lOf(t testing.TB, still []byte) []byte {
	t.Helper()
	if string(still[12:16]) != "VP8L" {
		t.Fatalf("not a simple VP8L file: %q", still[12:16])
	}
	n := binary.LittleEndian.Uint32(still[16:])
	return still[20 : 20+n]
}

// anmf describes a synthetic frame.
type anmf struct {
	x, y, w, h int
	ms         int
	noBlend    bool
	dispose    bool
	bits       []byte // VP8L bitstream
	raw        []byte // payload override
}

func riffChunk(id string, b []byte) []byte {
	out := append([]byte(id), binary.LittleEndian.AppendUint32(nil, uint32(len(b)))...)
	out = append(out, b...)
	if len(b)%2 == 1 {
		out = append(out, 0)
	}
	return out
}

func put24(b []byte, v int) { b[0], b[1], b[2] = byte(v), byte(v>>8), byte(v>>16) }

// buildAnim assembles an animated WebP of a w×h canvas.
func buildAnim(w, h, loops int, frames ...anmf) []byte {
	vp8x := make([]byte, 10)
	vp8x[0] = vp8xAnimationBit | vp8xAlphaBit
	put24(vp8x[4:], w-1)
	put24(vp8x[7:], h-1)
	body := riffChunk("VP8X", vp8x)
	anim := make([]byte, 6)
	binary.LittleEndian.PutUint16(anim[4:], uint16(loops))
	body = append(body, riffChunk("ANIM", anim)...)
	for _, f := range frames {
		p := f.raw
		if p == nil {
			p = make([]byte, 16)
			put24(p[0:], f.x/2)
			put24(p[3:], f.y/2)
			put24(p[6:], f.w-1)
			put24(p[9:], f.h-1)
			put24(p[12:], f.ms)
			if f.noBlend {
				p[15] |= 0x02
			}
			if f.dispose {
				p[15] |= 0x01
			}
			p = append(p, riffChunk("VP8L", f.bits)...)
		}
		body = append(body, riffChunk("ANMF", p)...)
	}
	out := append([]byte("RIFF"), binary.LittleEndian.AppendUint32(nil, uint32(4+len(body)))...)
	out = append(out, "WEBP"...)
	return append(out, body...)
}

func TestDecodeAnimatedWebPFiles(t *testing.T) {
	// Lossy + alpha (VP8 + ALPH, no-blend sub-rectangles).
	frames, loops, err := decodeAnimatedWebP(mediaTestdata(t, "anim.webp"), 48, 48, fitContain, defaultAnimLimits)
	if err != nil || len(frames) != 3 || loops != 0 {
		t.Fatalf("anim.webp: %v frames %d loops %d", err, len(frames), loops)
	}
	for i, f := range frames {
		if f.Img.W != 48 || f.Img.H != 48 || f.Delay != 250*time.Millisecond {
			t.Fatalf("frame %d: %d×%d %v", i, f.Img.W, f.Img.H, f.Delay)
		}
		if a := px(f.Img, 24, 24)[3]; a < 140 || a > 165 { // 0.6 alpha
			t.Fatalf("frame %d alpha %d", i, a)
		}
	}
	// Lossless (VP8L, blend after the first frame).
	frames, _, err = decodeAnimatedWebP(mediaTestdata(t, "anim_lossless.webp"), 96, 96, fitCover, defaultAnimLimits)
	if err != nil || len(frames) != 3 {
		t.Fatalf("anim_lossless.webp: %v %d", err, len(frames))
	}
	if px(frames[2].Img, 48, 10)[3] != 0xFF {
		t.Fatal("lossless frame not opaque")
	}
	// A still file is not animated.
	if _, _, err := decodeAnimatedWebP(mediaTestdata(t, "still.webp"), 10, 10, fitContain, defaultAnimLimits); !errors.Is(err, ErrNotAnimated) {
		t.Fatalf("still: %v", err)
	}
	if _, _, err := decodeAnimatedWebP([]byte("GIF89a"), 10, 10, fitContain, defaultAnimLimits); !errors.Is(err, ErrNotAnimated) {
		t.Fatalf("gif: %v", err)
	}
}

func TestDecodeAnimatedWebPCompose(t *testing.T) {
	redBits := vp8lOf(t, mediaTestdata(t, "red4.webp"))
	blueBits := vp8lOf(t, mediaTestdata(t, "blue4a.webp")) // blue at alpha 0.5
	R := [4]byte{255, 0, 0, 255}
	clearPx := [4]byte{}

	// Canvas 8×4: red at (0,0), then half-transparent blue over it (blend)
	// at the same place, then blue replacing (no-blend) at (4,0) with
	// dispose, then a frame elsewhere: the disposed area is clear again.
	data := buildAnim(8, 4, 2,
		anmf{x: 0, y: 0, w: 4, h: 4, ms: 50, bits: redBits},
		anmf{x: 0, y: 0, w: 4, h: 4, ms: 5, bits: blueBits},
		anmf{x: 4, y: 0, w: 4, h: 4, ms: 0, noBlend: true, dispose: true, bits: blueBits},
		anmf{x: 0, y: 0, w: 4, h: 4, ms: 70, noBlend: true, bits: redBits},
	)
	frames, loops, err := decodeAnimatedWebP(data, 8, 4, fitContain, defaultAnimLimits)
	if err != nil || len(frames) != 4 || loops != 2 {
		t.Fatalf("compose: %v %d frames, loops %d", err, len(frames), loops)
	}
	if want := []time.Duration{50 * time.Millisecond, 100 * time.Millisecond, 100 * time.Millisecond, 70 * time.Millisecond}; frames[0].Delay != want[0] ||
		frames[1].Delay != want[1] || frames[2].Delay != want[2] || frames[3].Delay != want[3] {
		t.Fatalf("delays %v %v %v %v", frames[0].Delay, frames[1].Delay, frames[2].Delay, frames[3].Delay)
	}
	if got := px(frames[0].Img, 1, 1); !near(got, R, 2) {
		t.Fatalf("frame 0 = %v", got)
	}
	if got := px(frames[0].Img, 6, 1); got != clearPx {
		t.Fatalf("frame 0 right = %v", got)
	}
	// Blend: blue@0.5 over red → (~128, 0, ~128, 255).
	if got := px(frames[1].Img, 1, 1); !near(got, [4]byte{128, 0, 128, 255}, 4) {
		t.Fatalf("blend = %v", got)
	}
	// No-blend: the rectangle is replaced by premultiplied blue@0.5.
	if got := px(frames[2].Img, 6, 1); !near(got, [4]byte{0, 0, 128, 128}, 3) {
		t.Fatalf("no-blend = %v", got)
	}
	// Dispose cleared the right half; the no-blend red replaced the left.
	if got := px(frames[3].Img, 6, 1); got != clearPx {
		t.Fatalf("dispose = %v", got)
	}
	if got := px(frames[3].Img, 1, 1); !near(got, R, 2) {
		t.Fatalf("no-blend red = %v", got)
	}

	// The first frame alone (static fallback via decodeBytes).
	d, err := decodeBytes(data, 8, 4, fitContain, defaultLimits)
	if err != nil || !near(px(d, 1, 1), R, 2) || px(d, 6, 1) != clearPx {
		t.Fatalf("first frame: %v", err)
	}
}

func TestDecodeAnimatedWebPLimits(t *testing.T) {
	redBits := vp8lOf(t, mediaTestdata(t, "red4.webp"))
	f := anmf{x: 0, y: 0, w: 4, h: 4, ms: 100, bits: redBits}
	many := make([]anmf, 5)
	for i := range many {
		many[i] = f
	}
	data := buildAnim(4, 4, 0, many...)
	if _, _, err := decodeAnimatedWebP(data, 4, 4, fitContain, animLimits{MaxFrames: 4, MaxBytes: 1 << 20}); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("frame limit: %v", err)
	}
	if fr, _, err := decodeAnimatedWebP(data, 4, 4, fitContain, animLimits{MaxFrames: 5, MaxBytes: 1 << 20}); err != nil || len(fr) != 5 {
		t.Fatalf("at the limit: %v", err)
	}
	// Byte budget: 5 frames × 4×4×4 = 320 bytes.
	if _, _, err := decodeAnimatedWebP(data, 4, 4, fitContain, animLimits{MaxFrames: 10, MaxBytes: 319}); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("byte limit: %v", err)
	}
	// Canvas over the canvas budget.
	big := buildAnim(1000, 1000, 0, f)
	if _, _, err := decodeAnimatedWebP(big, 4, 4, fitCover, animLimits{MaxFrames: 10, MaxBytes: 1 << 20}); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("canvas budget: %v", err)
	}
	// Canvas side over MaxSide.
	huge := buildAnim(1<<24, 1, 0, f)
	if _, _, err := decodeAnimatedWebP(huge, 4, 4, fitCover, defaultAnimLimits); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("canvas side: %v", err)
	}
	if _, err := decodeBytes(huge, 4, 4, fitCover, defaultLimits); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("first frame canvas side: %v", err)
	}
	// File over MaxFileBytes.
	tooBig := append(append([]byte{}, data...), make([]byte, defaultLimits.MaxFileBytes)...)
	if _, _, err := decodeAnimatedWebP(tooBig, 4, 4, fitCover, defaultAnimLimits); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("file size: %v", err)
	}
	// Bad box.
	if _, _, err := decodeAnimatedWebP(data, 0, 4, fitCover, defaultAnimLimits); !errors.Is(err, ErrUnsupportedImage) {
		t.Fatalf("box: %v", err)
	}
}

func TestDecodeAnimatedWebPMalformed(t *testing.T) {
	redBits := vp8lOf(t, mediaTestdata(t, "red4.webp"))
	good := anmf{x: 0, y: 0, w: 4, h: 4, ms: 100, bits: redBits}
	cases := map[string][]byte{
		"frame outside canvas": buildAnim(4, 4, 0, anmf{x: 2, y: 0, w: 4, h: 4, bits: redBits}),
		"frame size mismatch":  buildAnim(8, 8, 0, anmf{x: 0, y: 0, w: 5, h: 4, bits: redBits}),
		"no frames":            buildAnim(4, 4, 0),
		"short ANMF":           buildAnim(4, 4, 0, anmf{raw: make([]byte, 10)}),
		"no bitstream":         buildAnim(4, 4, 0, anmf{raw: append(make([]byte, 16), riffChunk("XXXX", []byte{1, 2})...)}),
		"bad sub-chunk":        buildAnim(4, 4, 0, anmf{raw: append(make([]byte, 16), 'V', 'P', '8', 'L', 0xFF, 0xFF, 0, 0)}),
		"garbage bitstream":    buildAnim(4, 4, 0, anmf{x: 0, y: 0, w: 4, h: 4, bits: []byte{0x2f, 1, 2, 3, 4, 5, 6, 7}}),
		"empty bitstream":      buildAnim(4, 4, 0, anmf{x: 0, y: 0, w: 4, h: 4, bits: []byte{}}),
	}
	// Truncated first ANMF: the chunk claims more than the file holds.
	whole := buildAnim(4, 4, 0, good)
	cases["truncated ANMF"] = whole[:len(whole)-6]
	// VP8X shorter than 10 bytes.
	short := append([]byte{}, whole...)
	binary.LittleEndian.PutUint32(short[16:], 4)
	cases["short VP8X"] = short
	// RIFF size smaller than the header.
	tiny := append([]byte{}, whole...)
	binary.LittleEndian.PutUint32(tiny[4:], 1)
	cases["riff size"] = tiny
	for name, data := range cases {
		if _, _, err := decodeAnimatedWebP(data, 8, 8, fitContain, defaultAnimLimits); !errors.Is(err, ErrUnsupportedImage) {
			t.Errorf("%s: %v", name, err)
		}
	}

	// A truncated tail after whole frames keeps the whole ones.
	two := buildAnim(4, 4, 0, good, good)
	if fr, _, err := decodeAnimatedWebP(two[:len(two)-10], 4, 4, fitContain, defaultAnimLimits); err != nil || len(fr) != 1 {
		t.Fatalf("truncated tail: %v %d", err, len(fr))
	}
	// A RIFF size larger than the data is clamped.
	over := append([]byte{}, whole...)
	binary.LittleEndian.PutUint32(over[4:], 1<<30)
	if fr, _, err := decodeAnimatedWebP(over, 4, 4, fitContain, defaultAnimLimits); err != nil || len(fr) != 1 {
		t.Fatalf("riff size clamp: %v", err)
	}
	// Unknown chunks are skipped, up to a limit.
	withJunk := buildAnim(4, 4, 0, good)
	junk := bytes.Repeat(riffChunk("JUNK", nil), maxWebPChunks+1)
	riffSize := func(b []byte) []byte { binary.LittleEndian.PutUint32(b[4:], uint32(len(b)-8)); return b }
	okJunk := riffSize(append(append([]byte{}, withJunk...), riffChunk("EXIF", []byte{1})...))
	if fr, _, err := decodeAnimatedWebP(okJunk, 4, 4, fitContain, defaultAnimLimits); err != nil || len(fr) != 1 {
		t.Fatalf("one junk chunk: %v", err)
	}
	tooMuch := riffSize(append(append([]byte{}, withJunk...), junk...))
	if _, _, err := decodeAnimatedWebP(tooMuch, 4, 4, fitContain, defaultAnimLimits); !errors.Is(err, ErrUnsupportedImage) {
		t.Fatalf("junk limit: %v", err)
	}
	// A frame with an ALPH chunk before a VP8L bitstream is invalid for
	// x/image/webp; an ALPH + lossy VP8 frame is re-wrapped under VP8X
	// (covered by anim.webp).
	alphL := anmf{raw: func() []byte {
		p := make([]byte, 16)
		put24(p[6:], 3)
		put24(p[9:], 3)
		p = append(p, riffChunk("ALPH", []byte{0})...)
		return append(p, riffChunk("VP8L", redBits)...)
	}()}
	if fr, _, err := decodeAnimatedWebP(buildAnim(4, 4, 0, alphL), 4, 4, fitContain, defaultAnimLimits); err != nil || len(fr) != 1 {
		t.Fatalf("ALPH before VP8L: %v", err)
	}
}

func TestStillWebPOddChunks(t *testing.T) {
	// An odd-length bitstream gets a pad byte; the RIFF size counts it.
	s := stillWebP("VP8 ", []byte{1, 2, 3}, []byte{9}, 2, 2)
	if string(s[12:16]) != "VP8X" || len(s)%2 != 0 || int(binary.LittleEndian.Uint32(s[4:]))+8 != len(s) {
		t.Fatalf("still %q", s)
	}
	if isAnimatedWebP(s) {
		t.Fatal("re-wrapped still flagged animated")
	}
}

func FuzzDecodeAnimatedWebP(f *testing.F) {
	for _, name := range []string{"anim.webp", "anim_lossless.webp", "still.webp", "red4.webp"} {
		f.Add(mediaTestdata(f, name))
	}
	red := vp8lOf(f, mediaTestdata(f, "red4.webp"))
	f.Add(buildAnim(8, 4, 1, anmf{w: 4, h: 4, bits: red}, anmf{x: 4, w: 4, h: 4, dispose: true, noBlend: true, bits: red}))
	lim := animLimits{MaxFrames: 16, MaxBytes: 1 << 20}
	small := decodeLimits{MaxFileBytes: 1 << 20, MaxSourcePixels: 1 << 16, MaxSide: 1024}
	f.Fuzz(func(t *testing.T, data []byte) {
		frames, loops, err := decodeAnimatedWebP(data, 32, 32, fitContain, lim)
		if err == nil {
			if len(frames) == 0 || len(frames) > lim.MaxFrames || loops < 0 {
				t.Fatalf("%d frames, loops %d", len(frames), loops)
			}
			for _, fr := range frames {
				if fr.Img.W < 1 || fr.Img.W > 32 || fr.Img.H < 1 || fr.Img.H > 32 || len(fr.Img.Pix) != fr.Img.Stride*fr.Img.H || fr.Delay < minFrameDelay {
					t.Fatalf("bad frame %d×%d stride %d len %d delay %v", fr.Img.W, fr.Img.H, fr.Img.Stride, len(fr.Img.Pix), fr.Delay)
				}
			}
		} else if !errors.Is(err, ErrUnsupportedImage) && !errors.Is(err, ErrTooLarge) && !errors.Is(err, ErrNotAnimated) {
			t.Fatalf("unexpected error %v", err)
		}
		d, err := decodeBytes(data, 16, 16, fitCover, small)
		if err == nil && (d.W != 16 || d.H != 16 || len(d.Pix) != 16*16*4) {
			t.Fatalf("still %d×%d", d.W, d.H)
		}
	})
}

func TestWebPHelpersEdges(t *testing.T) {
	if _, err := riffBody([]byte("RIFX\x00\x00\x00\x00WEBP")); !errors.Is(err, ErrNotAnimated) {
		t.Fatalf("riff: %v", err)
	}
	if _, _, _, err := nextChunk([]byte("VP8")); !errors.Is(err, ErrUnsupportedImage) {
		t.Fatalf("short chunk: %v", err)
	}
	if _, err := parseWebPAnim([]byte("RIFF\x04\x00\x00\x00WEBP"), 0, 0, defaultLimits); !errors.Is(err, ErrNotAnimated) {
		t.Fatalf("still header: %v", err)
	}
	// A bitstream whose header decodes but whose body is cut: the frame
	// decode fails after the config check, also for the first-frame path.
	redBits := vp8lOf(t, mediaTestdata(t, "red4.webp"))
	cut := buildAnim(4, 4, 0, anmf{w: 4, h: 4, bits: redBits[:6]})
	if _, _, err := decodeAnimatedWebP(cut, 4, 4, fitContain, defaultAnimLimits); !errors.Is(err, ErrUnsupportedImage) {
		t.Fatalf("cut frame: %v", err)
	}
	if _, err := decodeBytes(cut, 4, 4, fitContain, defaultLimits); !errors.Is(err, ErrUnsupportedImage) {
		t.Fatalf("cut first frame: %v", err)
	}
	// An animation whose VP8X is not the first chunk is malformed.
	whole := buildAnim(4, 4, 0, anmf{w: 4, h: 4, bits: redBits})
	moved := append([]byte{}, whole...)
	copy(moved[12:16], "VP8Y")
	moved[20] = vp8xAnimationBit
	if isAnimatedWebP(moved) {
		t.Fatal("renamed VP8X counted as animated")
	}
}
