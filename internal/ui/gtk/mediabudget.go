package gtkui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/gif"
	"image/jpeg"
	"image/png"
	"slices"
	"sync"

	"golang.org/x/image/webp"

	"github.com/lugvitc/whats4linux/internal/imaging"
)

// Decode memory budget: every decode reserves an estimate of the memory
// it will allocate (from the file header, before decoding) in one budget
// shared by all workers. A decode whose estimate exceeds the whole budget
// is refused with ErrTooLarge (the part keeps its thumbnail); others wait
// for room, so two hostile 50 MP files never decode at once.

// decodeBudgetBytes bounds the memory of the decodes in flight.
const decodeBudgetBytes = 256 << 20

// Bytes per source pixel a decode allocates (estimates, rounded up):
// progressive JPEG keeps 16-bit coefficients of every component plus the
// YCbCr planes; 16-bit PNG decodes to 8 bytes per pixel; everything else
// to at most 4 (RGBA/NRGBA, YCbCr(+A), paletted); a GIF or animated WebP
// first frame adds a 4-byte canvas.
const (
	costJPEG            = 4
	costJPEGProgressive = 15
	costPNG             = 4
	costPNG16           = 8
	costGIF             = 1 + 4
	costWebP            = 4
	costWebPAnimFirst   = 4 + 4
	costWebPAnim        = 8 // canvas + one decoded frame (scaled frames: MaxBytes)
)

// memBudget is a first-come, first-served byte semaphore: a waiting
// request is never overtaken by later, smaller ones (a large decode cannot
// starve), and a waiter whose context ends leaves the queue.
type memBudget struct {
	mu    sync.Mutex
	max   int64
	used  int64
	queue []*budgetWaiter // FIFO
}

// budgetWaiter is one queued acquire; ready is closed when it is granted.
type budgetWaiter struct {
	n     int64
	ready chan struct{}
	done  bool // granted (guarded by memBudget.mu)
}

func newMemBudget(max int64) *memBudget {
	return &memBudget{max: max}
}

// decodeMemBudget is shared by every loader of the process.
var decodeMemBudget = newMemBudget(decodeBudgetBytes)

// acquire reserves n bytes, waiting for room; more than the whole budget
// fails with ErrTooLarge.
func (b *memBudget) acquire(n int64) error {
	return b.acquireCtx(context.Background(), n)
}

// acquireCtx is acquire that gives up (ctx.Err()) when ctx ends first.
// Requests are granted in arrival order.
func (b *memBudget) acquireCtx(ctx context.Context, n int64) error {
	n = max(n, 0)
	b.mu.Lock()
	if n > b.max {
		b.mu.Unlock()
		return fmt.Errorf("%w: decode needs ~%d MiB (budget %d MiB)", ErrTooLarge, n>>20, b.max>>20)
	}
	if len(b.queue) == 0 && b.used+n <= b.max {
		b.used += n
		b.mu.Unlock()
		return nil
	}
	w := &budgetWaiter{n: n, ready: make(chan struct{})}
	b.queue = append(b.queue, w)
	b.mu.Unlock()
	select {
	case <-w.ready:
		return nil
	case <-ctx.Done():
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if w.done { // granted meanwhile: give it back
		b.used = max(b.used-n, 0)
	} else if i := slices.Index(b.queue, w); i >= 0 {
		b.queue = slices.Delete(b.queue, i, i+1)
	}
	b.grantLocked()
	return ctx.Err()
}

// grantLocked grants queued requests in order while the head fits.
func (b *memBudget) grantLocked() {
	for len(b.queue) > 0 && b.used+b.queue[0].n <= b.max {
		w := b.queue[0]
		b.queue = b.queue[1:]
		b.used += w.n
		w.done = true
		close(w.ready)
	}
}

// release returns n bytes.
func (b *memBudget) release(n int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.used = max(b.used-max(n, 0), 0)
	b.grantLocked()
}

// inUse is the reserved total.
func (b *memBudget) inUse() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.used
}

// waiting is the number of queued requests.
func (b *memBudget) waiting() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.queue)
}

// decodeCost estimates the bytes decoding data allocates (anim: the whole
// animation, else a still or the first frame), from the header only. The
// header is checked against lim like a decode would.
func decodeCost(data []byte, anim bool, lim decodeLimits, alim animLimits) (int64, error) {
	var w, h int
	var per int64
	switch sniffFormat(data) {
	case formatJPEG:
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			return 0, fmt.Errorf("%w: %v", ErrUnsupportedImage, err)
		}
		w, h, per = cfg.Width, cfg.Height, costJPEG
		if jpegProgressive(data) {
			per = costJPEGProgressive
		}
	case formatPNG:
		cfg, err := png.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			return 0, fmt.Errorf("%w: %v", ErrUnsupportedImage, err)
		}
		w, h, per = cfg.Width, cfg.Height, costPNG
		if len(data) > 24 && data[24] == 16 { // IHDR bit depth
			per = costPNG16
		}
	case formatGIF:
		cfg, err := gif.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			return 0, fmt.Errorf("%w: %v", ErrUnsupportedImage, err)
		}
		w, h, per = cfg.Width, cfg.Height, costGIF
	case formatWebP:
		if isAnimatedWebP(data) {
			if len(data) < 30 {
				return 0, fmt.Errorf("%w: short VP8X", ErrUnsupportedImage)
			}
			w, h = u24(data[24:])+1, u24(data[27:])+1
			if anim {
				if err := checkSize(w, h, lim); err != nil {
					return 0, err
				}
				return int64(w)*int64(h)*costWebPAnim + alim.MaxBytes, nil
			}
			per = costWebPAnimFirst
			break
		}
		cfg, err := webp.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			return 0, fmt.Errorf("%w: %v", ErrUnsupportedImage, err)
		}
		w, h, per = cfg.Width, cfg.Height, costWebP
	default:
		return 0, ErrUnsupportedImage
	}
	if err := checkSize(w, h, lim); err != nil {
		return 0, err
	}
	return int64(w) * int64(h) * per, nil
}

// jpegProgressive reports whether a JPEG uses a progressive frame (SOF2,
// SOF6, SOF10 or SOF14) before its first scan.
func jpegProgressive(data []byte) bool {
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return false
	}
	for i := 2; i+4 <= len(data); {
		if data[i] != 0xFF {
			return false
		}
		m := data[i+1]
		switch {
		case m == 0xFF:
			i++
			continue
		case m == 0x01 || m >= 0xD0 && m <= 0xD7:
			i += 2
			continue
		case m == 0xC2 || m == 0xC6 || m == 0xCA || m == 0xCE:
			return true
		case m == 0xDA || m == 0xD9:
			return false
		}
		n := int(data[i+2])<<8 | int(data[i+3])
		if n < 2 {
			return false
		}
		i += 2 + n
	}
	return false
}

// jpegMemorySlack is libjpeg's fixed working memory on top of jpegCost
// (tables, colour conversion, marker buffers) allowed in a decode.
const jpegMemorySlack = 1 << 20

// jpegDecodeCost estimates a JPEG decode for k's box (decodeJPEGFor); see
// jpegCost. A CMYK/YCCK file (decoded by image/jpeg at full size) costs
// what decodeCost says for a JPEG.
func jpegDecodeCost(in jpegInput, k textureKey) (int64, error) {
	info, err := in.info()
	switch {
	case errors.Is(err, imaging.ErrUnsupported):
		return int64(info.Width) * int64(info.Height) * costJPEG, checkSize(info.Width, info.Height, defaultLimits)
	case err != nil:
		return 0, fmt.Errorf("%w: %v", ErrUnsupportedImage, err)
	}
	if err := checkSize(info.Width, info.Height, defaultLimits); err != nil {
		return 0, err
	}
	return jpegCost(info, jpegOrientation(in.meta()), k.W, k.H, k.Fit), nil
}

// jpegCost is the memory of decoding a JPEG for a box: the DCT-scaled RGBA
// (full size for a lossless file), the box's RGBA (and an oriented copy),
// libjpeg's row buffers and the whole-image coefficients a multi-scan
// file keeps (read from the headers by libjpeg, wherever the frame header
// is).
func jpegCost(info imaging.JPEGInfo, orient, boxW, boxH int, fit fitMode) int64 {
	bw, bh := max(boxW, 1), max(boxH, 1)
	minW, minH := jpegNeed(info.Width, info.Height, bw, bh, fit, orient)
	_, ow, oh := info.ScaledSize(minW, minH)
	return int64(ow)*int64(oh)*4 + int64(min(ow, bw))*int64(min(oh, bh))*4*2 + int64(info.Width)*64 + info.CoefBytes
}
