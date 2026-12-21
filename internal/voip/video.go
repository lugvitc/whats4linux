package voip

import (
	"context"
	"fmt"
	"io"
	"log"
	"os/exec"
	"sync"
	"sync/atomic"

	meowcaller "github.com/purpshell/meowcaller"

	"github.com/lugvitc/whats4linux/internal/misc"
)

// Inbound video arrives from meowcaller as Annex-B H.264 access units (one
// per RTP frame). The screen needs RGBA pixels, so each call's video sink
// pipes the access units through ffmpeg (already a media dependency of the
// app) and keeps the newest decoded frame upright (CVO orientation applied).
// Outbound camera video is captured and encoded in camera.go.
const (
	videoDecodeW = 320
	videoDecodeH = 240
)

// VideoFrame is one decoded, upright RGBA frame (Width*Height*4 bytes).
type VideoFrame struct {
	Data          []byte
	Width, Height int
}

// videoDecoder decodes Annex-B H.264 bytes streamed through Write and
// hands raw RGBA frames (videoDecodeW x videoDecodeH) to onFrame.
type videoDecoder interface {
	WriteVideo(accessUnit []byte) error
	Close() error
}

// newVideoDecoderFn is a seam: tests replace the ffmpeg process.
var newVideoDecoderFn = newFFmpegDecoder

// newFFmpegDecoder starts ffmpeg reading H.264 from stdin and writing raw
// RGBA frames at videoDecodeW x videoDecodeH (letterboxed) on stdout.
func newFFmpegDecoder(onFrame func([]byte)) (videoDecoder, error) {
	ctx, cancel := context.WithCancel(context.Background())
	vf := fmt.Sprintf(
		"scale=%d:%d:flags=fast_bilinear:force_original_aspect_ratio=decrease,pad=%d:%d:(ow-iw)/2:(oh-ih)/2",
		videoDecodeW, videoDecodeH, videoDecodeW, videoDecodeH,
	)
	// Frame threading and large packet queues add hundreds of milliseconds of
	// latency at 30 fps: decode on one thread, avoid input buffering, and use
	// a cheap scaler.
	cmd := misc.FFmpegCommand(ctx,
		"-nostdin", "-hide_banner", "-loglevel", "error",
		"-flags", "low_delay", "-flags2", "fast",
		"-threads", "1",
		"-probesize", "32", "-analyzeduration", "0",
		"-f", "h264", "-i", "pipe:0",
		"-an", "-vf", vf, "-pix_fmt", "rgba",
		"-f", "rawvideo", "-flush_packets", "1", "pipe:1",
	)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		cancel()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		cancel()
		return nil, err
	}
	d := &ffmpegDecoder{
		cmd:       cmd,
		cancel:    cancel,
		stdin:     stdin,
		frames:    make(chan []byte, 1),
		done:      make(chan struct{}),
		writeDone: make(chan struct{}),
		exited:    make(chan struct{}),
	}
	// Wait must run only after stdout reads and stdin writes have finished:
	// cmd.Wait closes the pipes and concurrent StdoutPipe reads are invalid.
	go func() {
		d.readLoop(stdout, onFrame)
		<-d.writeDone
		_ = cmd.Wait()
		close(d.exited)
	}()
	go d.writeLoop()
	return d, nil
}

type ffmpegDecoder struct {
	cmd       *exec.Cmd
	cancel    context.CancelFunc
	stdin     io.WriteCloser
	frames    chan []byte
	done      chan struct{}
	writeDone chan struct{}
	exited    chan struct{}
	once      sync.Once
}

// auHasIDR reports whether an Annex-B access unit contains an IDR slice.
func auHasIDR(au []byte) bool {
	for off := 0; off < len(au); {
		idx, n := startCode(au, off)
		if idx < 0 || idx+n >= len(au) {
			return false
		}
		if au[idx+n]&0x1f == 5 {
			return true
		}
		off = idx + n + 1
	}
	return false
}

// WriteVideo queues one access unit; when ffmpeg falls behind, the oldest
// non-keyframe is dropped instead of stalling the call's audio receive loop
// or letting video latency grow with a permanently full queue. A queued
// keyframe is kept (dropping it would freeze decoding until the next IDR).
func (d *ffmpegDecoder) WriteVideo(accessUnit []byte) error {
	select {
	case <-d.done:
		return io.ErrClosedPipe
	default:
	}
	if len(accessUnit) == 0 {
		return nil
	}
	select {
	case d.frames <- accessUnit:
		return nil
	default:
	}
	// Queue full: keep a keyframe over a delta frame.
	select {
	case queued := <-d.frames:
		if auHasIDR(queued) && !auHasIDR(accessUnit) {
			select {
			case d.frames <- queued:
			default:
			}
			return nil
		}
	default:
	}
	select {
	case d.frames <- accessUnit:
	default:
	}
	return nil
}

func (d *ffmpegDecoder) writeLoop() {
	defer close(d.writeDone)
	defer d.stop()
	for {
		select {
		case <-d.done:
			return
		case au := <-d.frames:
			if _, err := d.stdin.Write(au); err != nil {
				return
			}
		}
	}
}

func (d *ffmpegDecoder) readLoop(stdout io.Reader, onFrame func([]byte)) {
	defer d.stop()
	frameBytes := videoDecodeW * videoDecodeH * 4
	for {
		buf := make([]byte, frameBytes)
		if _, err := io.ReadFull(stdout, buf); err != nil {
			return
		}
		if onFrame != nil {
			onFrame(buf)
		}
	}
}

func (d *ffmpegDecoder) stop() {
	d.once.Do(func() {
		close(d.done)
		d.cancel()
		_ = d.stdin.Close()
	})
}

func (d *ffmpegDecoder) Close() error {
	d.stop()
	<-d.exited
	return nil
}

// videoReceiver is the meowcaller.VideoSink of one call. The decoder
// starts lazily on the first access unit, so voice calls never spawn
// ffmpeg. It also receives the RTP display orientation.
type videoReceiver struct {
	mu             sync.Mutex
	dec            videoDecoder
	gen            uint64 // bumped when a decoder is flushed or replaced
	failed         bool
	closed         atomic.Bool
	orient         atomic.Int32 // clockwise quarter turns to render upright
	rtpOrientation bool         // RTP frame metadata is authoritative
	emit           func(VideoFrame)
	newDec         func(func([]byte)) (videoDecoder, error)
}

func newVideoReceiver(emit func(VideoFrame)) *videoReceiver {
	return &videoReceiver{emit: emit, newDec: newVideoDecoderFn}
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
// standardized receiver rotation carried in RTP frame metadata. A change
// flushes the decoder so access units already queued with the previous
// orientation cannot be rendered with the new one.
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
	if r.orient.Load() == next {
		r.mu.Unlock()
		return
	}
	r.orient.Store(next)
	if r.closed.Load() {
		r.mu.Unlock()
		return
	}
	var old videoDecoder
	if r.dec != nil {
		old = r.dec
		r.dec = nil
		r.gen++
	}
	r.mu.Unlock()
	if old != nil {
		_ = old.Close()
	}
}

// WriteVideo feeds one Annex-B access unit to the decoder.
func (r *videoReceiver) WriteVideo(accessUnit []byte) error {
	if r.closed.Load() {
		return nil
	}
	r.mu.Lock()
	if r.closed.Load() {
		r.mu.Unlock()
		return nil
	}
	if r.failed {
		r.mu.Unlock()
		return nil
	}
	if r.dec == nil {
		orient := int(r.orient.Load())
		gen := r.gen
		dec, err := r.newDec(func(raw []byte) {
			r.mu.Lock()
			if r.closed.Load() || r.gen != gen || r.emit == nil {
				r.mu.Unlock()
				return
			}
			emit := r.emit
			r.mu.Unlock()
			data, w, h := rotateFrame(raw, videoDecodeW, videoDecodeH, orient)
			r.mu.Lock()
			stale := r.closed.Load() || r.gen != gen
			r.mu.Unlock()
			if stale {
				return
			}
			emit(VideoFrame{Data: data, Width: w, Height: h})
		})
		if err != nil {
			r.failed = true
			r.mu.Unlock()
			log.Printf("voip: video decoder unavailable: %v", err)
			return nil
		}
		r.dec = dec
	}
	dec := r.dec
	r.mu.Unlock()
	if err := dec.WriteVideo(accessUnit); err != nil {
		r.mu.Lock()
		// An error from a decoder flushed by an orientation change or
		// Close must not disable the current decoder.
		if r.dec == dec {
			r.failed = true
		}
		r.mu.Unlock()
	}
	return nil
}

func (r *videoReceiver) Close() error {
	if !r.closed.CompareAndSwap(false, true) {
		return nil
	}
	r.mu.Lock()
	dec := r.dec
	r.dec = nil
	r.gen++
	r.mu.Unlock()
	if dec != nil {
		return dec.Close()
	}
	return nil
}

// rotateFrame returns src rotated by orientation clockwise quarter turns
// (0..3), along with the resulting width and height. Orientation 0
// returns src unchanged.
func rotateFrame(src []byte, w, h, orientation int) ([]byte, int, int) {
	o := ((orientation % 4) + 4) % 4
	if o == 0 || len(src) < w*h*4 {
		return src, w, h
	}
	dst := make([]byte, len(src))
	switch o {
	case 2:
		for y := range h {
			for x := range w {
				si := (y*w + x) * 4
				di := ((h-1-y)*w + (w - 1 - x)) * 4
				dst[di], dst[di+1], dst[di+2], dst[di+3] = src[si], src[si+1], src[si+2], src[si+3]
			}
		}
		return dst, w, h
	case 1: // 90° clockwise: (x,y) -> (h-1-y, x)
		dw, dh := h, w
		for y := range h {
			for x := range w {
				si := (y*w + x) * 4
				di := (x*dw + (h - 1 - y)) * 4
				dst[di], dst[di+1], dst[di+2], dst[di+3] = src[si], src[si+1], src[si+2], src[si+3]
			}
		}
		return dst, dw, dh
	default: // 3 = 270° clockwise (90° counter-clockwise): (x,y) -> (y, w-1-x)
		dw, dh := h, w
		for y := range h {
			for x := range w {
				si := (y*w + x) * 4
				di := ((w-1-x)*dw + y) * 4
				dst[di], dst[di+1], dst[di+2], dst[di+3] = src[si], src[si+1], src[si+2], src[si+3]
			}
		}
		return dst, dw, dh
	}
}

var _ meowcaller.VideoSink = (*videoReceiver)(nil)
var _ meowcaller.VideoOrientationSink = (*videoReceiver)(nil)
