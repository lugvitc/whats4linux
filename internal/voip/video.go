package voip

import (
	"encoding/binary"
	"log"
	"sync"
	"sync/atomic"
	"time"

	meowcaller "github.com/purpshell/meowcaller"
)

// Inbound video arrives from meowcaller as Annex-B H.264 access units (one
// per RTP frame). The screen needs RGBA pixels, so each call's video sink
// pipes the access units through ffmpeg (already a media dependency of the
// app) and keeps the newest decoded frame upright (CVO orientation applied).
// Outbound camera video is captured and encoded in camera.go.

// VideoFrame is one decoded, upright RGBA frame (Width*Height*4 bytes).
type VideoFrame struct {
	Data          []byte
	Width, Height int
}

// decodedPicture is what a videoDecoder hands out: rows of stride bytes, the
// picture in the first w RGBA pixels of the first h of them. pix is only
// valid during the call. orientation (clockwise quarter turns to render it
// upright) is the one its access unit arrived with.
type decodedPicture struct {
	pix         []byte
	stride      int
	w, h        int
	orientation int
}

// videoDecoder decodes Annex-B H.264 access units given to WriteVideo and
// hands the pictures to its onPicture function.
type videoDecoder interface {
	WriteVideo(accessUnit []byte, orientation int) error
	Close() error
}

// newVideoDecoderFn is a seam: tests replace the ffmpeg process.
var newVideoDecoderFn = newFFmpegDecoder

const (
	// A decoder that failed is replaced after decoderRetryMin, and later
	// each time it fails again, up to decoderRetryMax: the peer controls the
	// stream and must not be able to make us start processes in a loop.
	decoderRetryMin = time.Second
	decoderRetryMax = 30 * time.Second
	// decoderProven is how long a decoder has to run before a failure
	// counts as the first one again.
	decoderProven = 10 * time.Second
)

// videoReceiver is the meowcaller.VideoSink of one call. The decoder
// starts lazily on the first access unit, so voice calls never spawn
// ffmpeg. It also receives the RTP display orientation.
type videoReceiver struct {
	mu             sync.Mutex
	emitMu         sync.Mutex // held while emitting so Close waits for in-flight frames
	dec            videoDecoder
	gen            uint64 // bumped when a decoder is detached or replaced
	decStarted     time.Time
	retryAt        time.Time // no new decoder before
	retryAfter     time.Duration
	pictures       bool // the current decoder has delivered
	closed         atomic.Bool
	orient         atomic.Int32 // clockwise quarter turns to render upright
	rtpOrientation bool         // RTP frame metadata is authoritative
	emit           func(VideoFrame)
	trouble        func()
	newDec         func(func(decodedPicture)) (videoDecoder, error)
}

// newVideoReceiver passes upright frames to emit and calls trouble when the
// peer's video cannot be shown for now. Both come from other goroutines.
func newVideoReceiver(emit func(VideoFrame), trouble func()) *videoReceiver {
	return &videoReceiver{emit: emit, trouble: trouble, newDec: newVideoDecoderFn, retryAfter: decoderRetryMin}
}

// displayRotation converts WhatsApp's RTP media-frame-info rotation bits to
// clockwise quarter turns for rendering. The wire bits count the opposite
// direction from device_orientation: bits 1 render as 270° clockwise and
// bits 3 as 90° clockwise (matching WhatsApp Web's Rotate270/Rotate90).
func displayRotation(orientation int) int {
	o := ((orientation % 4) + 4) % 4
	return (4 - o) % 4
}

// signalingRotation converts a <video device_orientation> value to clockwise
// quarter turns. Signaling counts in the rendering direction directly
// (signaling 1 is 90° clockwise, 3 is 270° clockwise).
func signalingRotation(orientation int) int {
	return ((orientation % 4) + 4) % 4
}

// SetOrientation implements meowcaller.VideoOrientationSink with the
// standardized receiver rotation carried in RTP frame metadata. Orientation
// is snapshotted per access unit, so changing it never flushes the decoder
// or waits for a keyframe.
func (r *videoReceiver) SetOrientation(orientation int) {
	r.setOrientation(orientation, true)
}

// SetSignalingOrientation applies the peer's device_orientation as a
// fallback only when RTP frame metadata has not supplied an orientation.
func (r *videoReceiver) SetSignalingOrientation(orientation int) {
	r.setOrientation(orientation, false)
}

func (r *videoReceiver) setOrientation(orientation int, fromRTP bool) {
	var next int32
	if fromRTP {
		next = int32(displayRotation(orientation))
	} else {
		next = int32(signalingRotation(orientation))
	}
	r.mu.Lock()
	if fromRTP {
		r.rtpOrientation = true
	} else if r.rtpOrientation {
		r.mu.Unlock()
		return
	}
	r.orient.Store(next)
	r.mu.Unlock()
}

// WriteVideo feeds one Annex-B access unit to the decoder, snapshotting the
// current orientation with it so orientation changes apply in arrival order.
func (r *videoReceiver) WriteVideo(accessUnit []byte) error {
	r.mu.Lock()
	if r.closed.Load() {
		r.mu.Unlock()
		return nil
	}
	if r.dec == nil {
		// Without parameter sets a new decoder can make nothing of a stream;
		// they come with the keyframes.
		if classifyUnit(accessUnit) == unitDelta || time.Now().Before(r.retryAt) {
			r.mu.Unlock()
			return nil
		}
		gen := r.gen
		dec, err := r.newDec(func(p decodedPicture) { r.showPicture(gen, p) })
		if err != nil {
			r.failedLocked(err)
			r.mu.Unlock()
			r.trouble()
			return nil
		}
		r.dec = dec
		r.decStarted = time.Now()
		r.pictures = false
	}
	dec := r.dec
	orient := int(r.orient.Load())
	r.mu.Unlock()
	err := dec.WriteVideo(accessUnit, orient)
	if err == nil {
		return nil
	}
	r.mu.Lock()
	// A decoder detached by Close or replaced after an earlier failure
	// must not disable the current one.
	detached := r.dec == dec
	useless := false
	if detached {
		r.dec = nil
		r.gen++
		useless = !r.pictures
		r.failedLocked(err)
	}
	r.mu.Unlock()
	if detached {
		_ = dec.Close()
		// One that worked until now is likely to work again in a moment.
		if useless {
			r.trouble()
		}
	}
	return nil
}

// failedLocked schedules the next attempt after a decoder could not be
// started or failed.
func (r *videoReceiver) failedLocked(err error) {
	if r.pictures && time.Since(r.decStarted) >= decoderProven {
		r.retryAfter = decoderRetryMin
	}
	log.Printf("voip: video decoder failed, next attempt in %v: %v", r.retryAfter, err)
	r.retryAt = time.Now().Add(r.retryAfter)
	r.retryAfter = min(2*r.retryAfter, decoderRetryMax)
	r.pictures = false
}

// showPicture turns a decoded picture upright and emits it, unless the
// decoder it comes from (number gen) was replaced or the receiver closed.
func (r *videoReceiver) showPicture(gen uint64, p decodedPicture) {
	r.emitMu.Lock()
	defer r.emitMu.Unlock()
	r.mu.Lock()
	if r.closed.Load() || r.gen != gen {
		r.mu.Unlock()
		return
	}
	r.pictures = true
	r.mu.Unlock()
	r.emit(uprightFrame(p))
}

func (r *videoReceiver) Close() error {
	if !r.closed.CompareAndSwap(false, true) {
		return nil
	}
	// Wait for any in-flight emit before returning so no frame is delivered
	// after Close (or after the call's sink is detached).
	r.emitMu.Lock()
	r.mu.Lock()
	dec := r.dec
	r.dec = nil
	r.gen++
	r.mu.Unlock()
	r.emitMu.Unlock()
	if dec != nil {
		return dec.Close()
	}
	return nil
}

// uprightFrame copies the picture out of the decoder's buffer, turned by its
// orientation. The frame owns its bytes: nothing writes to them again.
func uprightFrame(p decodedPicture) VideoFrame {
	w, h := p.w, p.h
	out := make([]byte, w*h*4)
	turns := ((p.orientation % 4) + 4) % 4
	if turns == 0 {
		for y := range h {
			copy(out[y*w*4:(y+1)*w*4], p.pix[y*p.stride:])
		}
		return VideoFrame{Data: out, Width: w, Height: h}
	}
	// Pixel (x, y) goes to index start + y*down + x*right of the output.
	f := VideoFrame{Data: out, Width: w, Height: h}
	var start, right, down int
	switch turns {
	case 1: // 90 degrees clockwise: (x, y) -> (h-1-y, x)
		f.Width, f.Height = h, w
		start, right, down = h-1, h, -1
	case 2: // (x, y) -> (w-1-x, h-1-y)
		start, right, down = w*h-1, -1, -w
	default: // 270 degrees clockwise: (x, y) -> (y, w-1-x)
		f.Width, f.Height = h, w
		start, right, down = (w-1)*h, -h, 1
	}
	for y := range h {
		row := p.pix[y*p.stride : y*p.stride+w*4]
		di := (start + y*down) * 4
		for x := 0; x < len(row); x += 4 {
			binary.NativeEndian.PutUint32(out[di:], binary.NativeEndian.Uint32(row[x:]))
			di += right * 4
		}
	}
	return f
}

var _ meowcaller.VideoSink = (*videoReceiver)(nil)
var _ meowcaller.VideoOrientationSink = (*videoReceiver)(nil)
