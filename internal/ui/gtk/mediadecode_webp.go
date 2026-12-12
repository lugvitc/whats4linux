package gtkui

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"time"

	"golang.org/x/image/draw"
	"golang.org/x/image/webp"

	"github.com/lugvitc/whats4linux/internal/view"
)

// Animated WebP in pure Go (ruling R-M4-2): the RIFF ANIM/ANMF container
// is parsed here; each frame's VP8/VP8L (+ALPH) bitstream is re-wrapped as
// a still WebP and decoded with x/image/webp, composited on the canvas
// (blend / no-blend, dispose to background) and the composed frames are
// scaled into the box. No gdk-pixbuf loader is involved.

// animFrame is one composed, scaled frame.
type animFrame struct {
	Img   decodedImage
	Delay time.Duration // ≤ 10 ms in the file → 100 ms (browser rule)
}

// animLimits bound an animation decode: frame count and the bytes of the
// scaled frames (and of the composition canvas).
type animLimits struct {
	MaxFrames int
	MaxBytes  int64
}

var defaultAnimLimits = animLimits{MaxFrames: 120, MaxBytes: 24 << 20}

// ErrNotAnimated is returned for a still (or non-WebP) file.
var ErrNotAnimated = errors.New("media: not an animated webp")

const (
	minFrameDelay     = 10 * time.Millisecond
	defaultFrameDelay = 100 * time.Millisecond
	maxWebPChunks     = 4096 // non-frame chunks tolerated in one file
	vp8xAnimationBit  = 1 << 1
	vp8xAlphaBit      = 1 << 4
)

// webpFrame is one parsed ANMF chunk.
type webpFrame struct {
	X, Y, W, H int
	Delay      time.Duration
	Blend      bool   // alpha-blend onto the canvas (else replace the rectangle)
	Dispose    bool   // clear the rectangle to transparent after showing
	Still      []byte // the frame as a standalone still WebP
}

// webpAnim is a parsed animation.
type webpAnim struct {
	W, H   int // canvas
	Loops  int // 0 = infinite
	Frames []webpFrame
	Count  int // ANMF chunks in the file (Frames may stop early)
}

// isAnimatedWebP reports whether data is a WebP whose VP8X header has the
// animation flag.
func isAnimatedWebP(data []byte) bool {
	return len(data) >= 21 && string(data[0:4]) == "RIFF" && string(data[8:12]) == "WEBP" &&
		string(data[12:16]) == "VP8X" && data[20]&vp8xAnimationBit != 0
}

// riffBody returns the chunk area of a RIFF/WEBP file (the RIFF size is
// clamped to the data).
func riffBody(data []byte) ([]byte, error) {
	if len(data) < 12 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WEBP" {
		return nil, ErrNotAnimated
	}
	end := int64(binary.LittleEndian.Uint32(data[4:])) + 8
	if end > int64(len(data)) {
		end = int64(len(data))
	}
	if end < 12 {
		return nil, fmt.Errorf("%w: RIFF size", ErrUnsupportedImage)
	}
	return data[12:end], nil
}

// nextChunk splits the first chunk off b; the rest starts after its pad
// byte.
func nextChunk(b []byte) (id string, payload, rest []byte, err error) {
	if len(b) < 8 {
		return "", nil, nil, fmt.Errorf("%w: truncated chunk header", ErrUnsupportedImage)
	}
	n := int64(binary.LittleEndian.Uint32(b[4:]))
	if n > int64(len(b)-8) {
		return "", nil, nil, fmt.Errorf("%w: truncated %q chunk", ErrUnsupportedImage, b[0:4])
	}
	end := 8 + int(n)
	payload = b[8:end]
	if n%2 == 1 && end < len(b) {
		end++
	}
	return string(b[0:4]), payload, b[end:], nil
}

func u24(b []byte) int { return int(b[0]) | int(b[1])<<8 | int(b[2])<<16 }

// parseWebPAnim parses the container. Frames past keep are counted but not
// kept (keep ≤ 0 keeps every frame); more than maxFrames ANMF chunks fail
// with ErrTooLarge (maxFrames ≤ 0: no limit). The canvas is checked
// against lim.
func parseWebPAnim(data []byte, keep, maxFrames int, lim decodeLimits) (webpAnim, error) {
	if !isAnimatedWebP(data) {
		return webpAnim{}, ErrNotAnimated
	}
	body, err := riffBody(data)
	if err != nil {
		return webpAnim{}, err
	}
	id, vp8x, body, err := nextChunk(body)
	if err != nil {
		return webpAnim{}, err
	}
	if id != "VP8X" || len(vp8x) < 10 {
		return webpAnim{}, fmt.Errorf("%w: VP8X header", ErrUnsupportedImage)
	}
	a := webpAnim{W: u24(vp8x[4:]) + 1, H: u24(vp8x[7:]) + 1}
	if err := checkSize(a.W, a.H, lim); err != nil {
		return webpAnim{}, err
	}
	other := 0
	for len(body) > 0 {
		var payload []byte
		if id, payload, body, err = nextChunk(body); err != nil {
			if a.Count > 0 { // a truncated tail after whole frames: keep them
				break
			}
			return webpAnim{}, err
		}
		switch id {
		case "ANIM":
			if len(payload) >= 6 {
				a.Loops = int(binary.LittleEndian.Uint16(payload[4:]))
			}
		case "ANMF":
			a.Count++
			if maxFrames > 0 && a.Count > maxFrames {
				return webpAnim{}, fmt.Errorf("%w: more than %d frames", ErrTooLarge, maxFrames)
			}
			if keep > 0 && len(a.Frames) >= keep {
				continue
			}
			f, err := parseANMF(payload, a.W, a.H)
			if err != nil {
				return webpAnim{}, err
			}
			a.Frames = append(a.Frames, f)
		default:
			if other++; other > maxWebPChunks {
				return webpAnim{}, fmt.Errorf("%w: too many chunks", ErrUnsupportedImage)
			}
		}
	}
	if len(a.Frames) == 0 {
		return webpAnim{}, fmt.Errorf("%w: animation without frames", ErrUnsupportedImage)
	}
	return a, nil
}

// parseANMF parses one frame and re-wraps its bitstream as a still WebP.
func parseANMF(p []byte, canvasW, canvasH int) (webpFrame, error) {
	if len(p) < 16 {
		return webpFrame{}, fmt.Errorf("%w: short ANMF", ErrUnsupportedImage)
	}
	f := webpFrame{
		X: 2 * u24(p[0:]), Y: 2 * u24(p[3:]), W: u24(p[6:]) + 1, H: u24(p[9:]) + 1,
		Delay:   time.Duration(u24(p[12:])) * time.Millisecond,
		Blend:   p[15]&0x02 == 0,
		Dispose: p[15]&0x01 != 0,
	}
	if f.Delay <= minFrameDelay {
		f.Delay = defaultFrameDelay
	}
	if f.X+f.W > canvasW || f.Y+f.H > canvasH {
		return webpFrame{}, fmt.Errorf("%w: frame %d×%d+%d+%d outside the %d×%d canvas", ErrUnsupportedImage, f.W, f.H, f.X, f.Y, canvasW, canvasH)
	}
	var alph, bits []byte
	var bitsID string
	for rest := p[16:]; len(rest) > 0 && bits == nil; {
		id, payload, r, err := nextChunk(rest)
		if err != nil {
			return webpFrame{}, err
		}
		rest = r
		switch id {
		case "ALPH":
			alph = payload
		case "VP8 ", "VP8L":
			bitsID, bits = id, payload
		}
	}
	if bits == nil {
		return webpFrame{}, fmt.Errorf("%w: frame without a bitstream", ErrUnsupportedImage)
	}
	f.Still = stillWebP(bitsID, bits, alph, f.W, f.H)
	return f, nil
}

// stillWebP wraps a frame bitstream as a standalone still WebP: VP8L and
// plain VP8 as simple files, VP8 with ALPH under a VP8X header.
func stillWebP(id string, bits, alph []byte, w, h int) []byte {
	var body bytes.Buffer
	chunk := func(id string, b []byte) {
		body.WriteString(id)
		_ = binary.Write(&body, binary.LittleEndian, uint32(len(b))) // in-memory write cannot fail
		body.Write(b)
		if len(b)%2 == 1 {
			body.WriteByte(0)
		}
	}
	if id == "VP8 " && alph != nil {
		x := make([]byte, 10)
		x[0] = vp8xAlphaBit
		x[4], x[5], x[6] = byte(w-1), byte((w-1)>>8), byte((w-1)>>16)
		x[7], x[8], x[9] = byte(h-1), byte((h-1)>>8), byte((h-1)>>16)
		chunk("VP8X", x)
		chunk("ALPH", alph)
	}
	chunk(id, bits)
	out := make([]byte, 0, 12+body.Len())
	out = append(out, "RIFF"...)
	out = binary.LittleEndian.AppendUint32(out, uint32(4+body.Len()))
	out = append(out, "WEBP"...)
	return append(out, body.Bytes()...)
}

// decodeFrame decodes one frame's still WebP; its size must match the
// ANMF header.
func decodeFrame(f webpFrame) (img image.Image, err error) {
	defer func() {
		if r := recover(); r != nil {
			img, err = nil, fmt.Errorf("%w: decoder panic: %v", ErrUnsupportedImage, r)
		}
	}()
	cfg, err := webp.DecodeConfig(bytes.NewReader(f.Still))
	if err != nil {
		return nil, fmt.Errorf("%w: frame: %v", ErrUnsupportedImage, err)
	}
	if cfg.Width != f.W || cfg.Height != f.H {
		return nil, fmt.Errorf("%w: frame is %d×%d, header says %d×%d", ErrUnsupportedImage, cfg.Width, cfg.Height, f.W, f.H)
	}
	img, err = webp.Decode(bytes.NewReader(f.Still))
	if err != nil {
		return nil, fmt.Errorf("%w: frame: %v", ErrUnsupportedImage, err)
	}
	return img, nil
}

// composeFrame draws f onto canvas (blend or replace).
func composeFrame(canvas *image.RGBA, f webpFrame, img image.Image) {
	r := image.Rect(f.X, f.Y, f.X+f.W, f.Y+f.H)
	op := draw.Src
	if f.Blend {
		op = draw.Over
	}
	draw.Draw(canvas, r, img, img.Bounds().Min, op)
}

// firstWebPFrame is the first frame of an animated WebP composed on a
// transparent canvas (the static fallback).
func firstWebPFrame(data []byte, lim decodeLimits) (image.Image, error) {
	a, err := parseWebPAnim(data, 1, 0, lim)
	if err != nil {
		return nil, err
	}
	img, err := decodeFrame(a.Frames[0])
	if err != nil {
		return nil, err
	}
	canvas := image.NewRGBA(image.Rect(0, 0, a.W, a.H))
	composeFrame(canvas, a.Frames[0], img)
	return canvas, nil
}

// decodeAnimatedWebP parses RIFF/WEBP VP8X+ANIM+ANMF, re-wraps each frame's
// VP8/VP8L(+ALPH) as a still WebP, decodes it with x/image/webp, composites
// on the canvas (blend vs no-blend, dispose-to-background), scales each
// composed frame into the box and returns the frames and the loop count
// (0 = infinite). ErrNotAnimated for a still file; ErrTooLarge past the
// limits (the caller shows the first frame via decodeFile).
func decodeAnimatedWebP(data []byte, boxW, boxH int, fit fitMode, lim animLimits) (frames []animFrame, loops int, err error) {
	if boxW <= 0 || boxH <= 0 || boxW > maxBoxSide || boxH > maxBoxSide {
		return nil, 0, fmt.Errorf("%w: box %d×%d", ErrUnsupportedImage, boxW, boxH)
	}
	if !isAnimatedWebP(data) {
		return nil, 0, ErrNotAnimated
	}
	if int64(len(data)) > defaultLimits.MaxFileBytes {
		return nil, 0, fmt.Errorf("%w: %d bytes", ErrTooLarge, len(data))
	}
	a, err := parseWebPAnim(data, 0, lim.MaxFrames, defaultLimits)
	if err != nil {
		return nil, 0, err
	}
	ow, oh := boxW, boxH
	if fit == fitContain {
		ow, oh = view.FitInto(a.W, a.H, boxW, boxH)
	}
	if int64(len(a.Frames))*int64(ow)*int64(oh)*4 > lim.MaxBytes || int64(a.W)*int64(a.H)*4 > lim.MaxBytes {
		return nil, 0, fmt.Errorf("%w: %d frames of %d×%d", ErrTooLarge, len(a.Frames), ow, oh)
	}
	defer func() {
		if r := recover(); r != nil {
			frames, loops, err = nil, 0, fmt.Errorf("%w: compose panic: %v", ErrUnsupportedImage, r)
		}
	}()
	canvas := image.NewRGBA(image.Rect(0, 0, a.W, a.H))
	frames = make([]animFrame, 0, len(a.Frames))
	for _, f := range a.Frames {
		img, err := decodeFrame(f)
		if err != nil {
			return nil, 0, err
		}
		composeFrame(canvas, f, img)
		frames = append(frames, animFrame{Img: scaleInto(canvas, boxW, boxH, fit, 1), Delay: f.Delay})
		if f.Dispose {
			draw.Draw(canvas, image.Rect(f.X, f.Y, f.X+f.W, f.Y+f.H), image.Transparent, image.Point{}, draw.Src)
		}
	}
	return frames, a.Loops, nil
}
