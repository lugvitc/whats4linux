package voip

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"sync"
	"time"

	"github.com/lugvitc/whats4linux/internal/misc"
)

// Every decoded picture leaves ffmpeg in a box of this size, scaled down to
// fit it (never up) and followed by transparent pixels to the right and
// below. The box keeps the size of a frame in the pipe constant while the
// peer changes the size of its video as it likes; decodedPicture leaves the
// padding out. It covers the call window on a HiDPI screen in both formats.
const (
	videoBoxW = 640
	videoBoxH = 480
	// videoMaxPixels is the largest picture ffmpeg may decode, 1920x1088:
	// the size is up to the peer, and so would be the memory it takes.
	videoMaxPixels = 1920 * 1088
)

const (
	// The queue in front of ffmpeg rides out a stall of about a second. That
	// adds no lasting delay, as ffmpeg decodes many times faster than the
	// peer sends.
	videoQueueUnits = 30
	videoQueueBytes = 4 << 20
	// keyframeWait is how long only a keyframe may follow after a gap. If
	// none comes, a damaged picture is better than none.
	keyframeWait = 2 * time.Second
	// A decoder is stuck when that many access units over that time gave no
	// picture.
	stuckUnits = 60
	stuckAfter = 5 * time.Second
)

var errDecoderStuck = errors.New("no picture from the video stream")

// accessUnitEnd is an access unit delimiter. ffmpeg only knows that a picture
// is complete when the next one begins; the delimiter tells it at once. With
// the options in decoderArgs, a picture then comes out right after its access
// unit went in, and not one or more frames later.
var accessUnitEnd = []byte{0, 0, 0, 1, 9, 0xf0}

func decoderArgs() []string {
	return []string{
		"-nostdin", "-hide_banner", "-loglevel", "error",
		// Frame threading and large packet queues add hundreds of milliseconds
		// of latency at 30 fps: decode on one thread, avoid input buffering.
		"-flags", "low_delay", "-flags2", "fast", "-threads", "1",
		"-probesize", "32", "-analyzeduration", "0",
		// The stream comes from the peer: limit what it can ask for.
		"-max_pixels", fmt.Sprint(videoMaxPixels), "-protocol_whitelist", "pipe",
		// Fixed timestamps: those of the stream may stand still or jump.
		"-r", "30", "-f", "h264", "-i", "pipe:0",
		"-an", "-filter_threads", "1", "-vf", fmt.Sprintf(
			"scale=w='min(%[1]d,iw)':h='min(%[2]d,ih)':force_original_aspect_ratio=decrease:flags=fast_bilinear,"+
				"format=rgba,pad=%[1]d:%[2]d:0:0:color=black@0", videoBoxW, videoBoxH),
		// One picture out for each picture in, none repeated or left out. By
		// default ffmpeg copies them out on many threads, which holds back at
		// least one.
		"-fps_mode", "passthrough", "-threads", "1", "-pix_fmt", "rgba",
		"-f", "rawvideo", "-flush_packets", "1", "pipe:1",
	}
}

type ffmpegDecoder struct {
	cmd    *exec.Cmd
	cancel context.CancelFunc
	stdin  io.WriteCloser

	done      chan struct{}
	writeDone chan struct{}
	exited    chan struct{}
	once      sync.Once

	units   unitQueue
	turns   orientationQueue
	healthy watchdog
}

// newFFmpegDecoder starts ffmpeg reading H.264 from stdin and writing one box
// of RGBA pixels per picture on stdout.
func newFFmpegDecoder(onPicture func(decodedPicture)) (videoDecoder, error) {
	ctx, cancel := context.WithCancel(context.Background())
	cmd := misc.FFmpegCommand(ctx, decoderArgs()...)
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
		done:      make(chan struct{}),
		writeDone: make(chan struct{}),
		exited:    make(chan struct{}),
		units:     newUnitQueue(),
	}
	d.healthy.reset(time.Now())
	// Wait must run only after stdout reads and stdin writes have finished:
	// cmd.Wait closes the pipes and concurrent StdoutPipe reads are invalid.
	go func() {
		d.readLoop(stdout, onPicture)
		<-d.writeDone
		_ = cmd.Wait()
		close(d.exited)
	}()
	go d.writeLoop()
	return d, nil
}

// WriteVideo queues one access unit and never waits: it is called from the
// call's receive loop, which also carries the sound.
func (d *ffmpegDecoder) WriteVideo(accessUnit []byte, orientation int) error {
	select {
	case <-d.done:
		return io.ErrClosedPipe
	default:
	}
	now := time.Now()
	d.units.push(accessUnit, orientation, now)
	if d.healthy.fed(now) {
		return errDecoderStuck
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
		case <-d.units.ready:
		}
		for {
			unit, ok := d.units.pop()
			if !ok {
				break
			}
			d.turns.sent(unit.orientation)
			if _, err := d.stdin.Write(unit.data); err != nil {
				return
			}
			if _, err := d.stdin.Write(accessUnitEnd); err != nil {
				return
			}
		}
	}
}

func (d *ffmpegDecoder) readLoop(stdout io.Reader, onPicture func(decodedPicture)) {
	defer d.stop()
	box := make([]byte, videoBoxW*videoBoxH*4)
	for {
		if _, err := io.ReadFull(stdout, box); err != nil {
			return
		}
		d.healthy.reset(time.Now())
		turns := d.turns.received()
		if w, h := boxedSize(box, videoBoxW, videoBoxH); w > 0 && h > 0 {
			onPicture(decodedPicture{pix: box, stride: videoBoxW * 4, w: w, h: h, orientation: turns})
		}
	}
}

// boxedSize finds the picture in the top left corner of an RGBA box: its
// pixels are opaque, the padding is transparent.
func boxedSize(box []byte, boxW, boxH int) (w, h int) {
	for w < boxW && box[w*4+3] != 0 {
		w++
	}
	for h < boxH && box[h*boxW*4+3] != 0 {
		h++
	}
	return w, h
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

// watchdog notices a decoder that takes access units but gives no pictures.
type watchdog struct {
	mu    sync.Mutex
	since time.Time // of the last picture, or of the start
	units int       // given since then
}

func (w *watchdog) reset(now time.Time) {
	w.mu.Lock()
	w.since, w.units = now, 0
	w.mu.Unlock()
}

// fed counts one more access unit and reports whether the decoder is stuck.
func (w *watchdog) fed(now time.Time) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.units++
	return w.units >= stuckUnits && now.Sub(w.since) >= stuckAfter
}

// orientationQueue remembers the orientation of the access units inside
// ffmpeg, so that a picture is turned the way its access unit asked for. The
// two sides count, so a unit that gives no picture (ffmpeg drops damaged ones)
// would shift all later pictures; the queue notices and catches up.
type orientationQueue struct {
	mu     sync.Mutex
	units  []int
	last   int
	reads  int
	excess int // fewest units left in the queue after the last reads
}

const (
	maxUnitsInside = 8
	// When units were left over after every one of the last
	// orientationReads pictures, they gave none themselves.
	orientationReads = 15
)

func (q *orientationQueue) sent(orientation int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.units = append(q.units, orientation)
	if n := len(q.units) - maxUnitsInside; n > 0 {
		q.drop(n)
	}
}

func (q *orientationQueue) received() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.units) > 0 {
		q.drop(1)
	}
	turns := q.last
	if q.reads == 0 || len(q.units) < q.excess {
		q.excess = len(q.units)
	}
	if q.reads++; q.reads == orientationReads {
		if q.excess > 0 {
			q.drop(q.excess)
		}
		q.reads = 0
	}
	return turns
}

func (q *orientationQueue) drop(n int) {
	q.last = q.units[n-1]
	q.units = append(q.units[:0], q.units[n:]...)
}
