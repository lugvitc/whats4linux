package screencast

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/lugvitc/whats4linux/internal/misc"
)

// Bit rate and keyframes. The library leaves out pictures once 15 kB of video
// wait to be sent, up to the next keyframe, so a keyframe must be gone before
// the picture after it comes: encodeBuffer keeps them near 30 kB. They come
// often because a receiver that missed something waits for the next one, and a
// running ffmpeg cannot be told to make one.
const (
	encodeRate   = "1000k"
	encodeBuffer = "250k"
	keyframeGap  = "20" // pictures, so 2 s
)

// encoderArgs has ffmpeg encode input like a camera's picture in a call: no
// B-frames, nothing held back, and a delimiter in front of every access unit.
func encoderArgs(input []string, encoder string) []string {
	args := append([]string{"-hide_banner", "-loglevel", "error"}, input...)
	args = append(args, "-an", "-c:v", encoder, "-pix_fmt", "yuv420p",
		"-b:v", encodeRate, "-maxrate", encodeRate, "-bufsize", encodeBuffer, "-threads", "1")
	if encoder == "libx264" {
		args = append(args, "-preset", "superfast", "-tune", "zerolatency", "-profile:v", "baseline", "-level", "3.1",
			"-x264-params", "keyint="+keyframeGap+":min-keyint="+keyframeGap+":scenecut=0:aud=1:repeat-headers=1:bframes=0:rc-lookahead=0:sync-lookahead=0")
	} else {
		args = append(args, "-profile:v", "constrained_baseline", "-g", keyframeGap, "-bsf:v", "h264_metadata=aud=insert")
	}
	return append(args, "-flush_packets", "1", "-f", "h264", "pipe:1")
}

// grabArgs has ffmpeg film the whole screen by itself, scaled as fit does.
func grabArgs(device, what string) []string {
	return []string{"-nostdin", "-f", device, "-framerate", fmt.Sprint(FPS), "-draw_mouse", "1", "-i", what, "-vf", shrink()}
}

func shrink() string {
	return fmt.Sprintf("scale=w='if(gt(ih,iw),min(%[2]d,iw),min(%[1]d,iw))':h='if(gt(ih,iw),min(%[1]d,ih),min(%[2]d,ih))'"+
		":force_original_aspect_ratio=decrease:force_divisible_by=2,format=yuv420p", longSide, wideSide)
}

// Capture yields the pictures as H.264 access units, the first one a keyframe.
type Capture struct {
	frames chan []byte
	cancel context.CancelFunc
	exited chan struct{} // no process is left
	err    error         // before exited is closed
}

// Frames is closed when filming ended, for whatever reason.
func (c *Capture) Frames() <-chan []byte { return c.frames }

// Err says why Frames was closed: nil when that was asked for.
func (c *Capture) Err() error {
	<-c.exited
	return c.err
}

// Close stops filming. When it returns, no process is left.
func (c *Capture) Close() error {
	c.cancel()
	return c.Err()
}

// encode starts ffmpeg on input. feed writes its standard input, if it is to
// have one, and returns why there is nothing more to write.
func encode(ctx context.Context, input []string, encoder string, feed func(context.Context, io.Writer) error) (*Capture, error) {
	ctx, cancel := context.WithCancel(ctx)
	cmd := misc.FFmpegCommand(ctx, encoderArgs(input, encoder)...)
	said := &tail{}
	cmd.Stderr = said
	cmd.WaitDelay = time.Second
	out, err := cmd.StdoutPipe()
	var in io.WriteCloser
	if err == nil && feed != nil {
		in, err = cmd.StdinPipe()
	}
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		cancel()
		return nil, fmt.Errorf("start ffmpeg: %w", err)
	}
	c := &Capture{frames: make(chan []byte, 1), cancel: cancel, exited: make(chan struct{})}
	fed := make(chan error, 1)
	go func() {
		if feed == nil {
			fed <- nil
			return
		}
		err := feed(ctx, in)
		_ = in.Close()
		fed <- err
	}()
	go func() {
		defer close(c.exited)
		defer close(c.frames)
		splitUnits(out, func(unit []byte) bool {
			select {
			case c.frames <- unit:
				return true
			case <-ctx.Done():
				return false
			}
		})
		// Only now: Wait closes the pipe that was read from.
		encodeErr := cmd.Wait()
		asked := ctx.Err() != nil
		cancel() // ends feed if ffmpeg went first
		feedErr := <-fed
		if !asked {
			c.err = why(feedErr, encodeErr, said.String())
		}
	}()
	return c, nil
}

// why puts together why filming ended by itself. Without its input ffmpeg ends
// too, and without ffmpeg nobody takes the input, so both sides may complain.
func why(feedErr, encodeErr error, said string) error {
	if encodeErr != nil {
		return errors.Join(fmt.Errorf("ffmpeg: %w: %s", encodeErr, said), feedErr)
	}
	if feedErr != nil {
		return feedErr
	}
	return ErrEnded
}

// delimiter starts every access unit; it cannot occur inside of one.
var delimiter = []byte{0, 0, 1, 9}

// splitUnits hands the access units in r to yield until that says no or r
// ends. The last one may be cut short and is left out.
func splitUnits(r io.Reader, yield func(unit []byte) bool) {
	var buf []byte
	chunk := make([]byte, 32<<10)
	from := 0 // before it is no delimiter but the one the unit starts with
	for {
		n, err := r.Read(chunk)
		buf = append(buf, chunk[:n]...)
		for {
			i := bytes.Index(buf[from:], delimiter)
			if i < 0 {
				from = max(from, len(buf)-len(delimiter)+1)
				break
			}
			end := from + i
			if end > 0 && buf[end-1] == 0 {
				end-- // a start code may have one more zero
			}
			if end > 0 && !yield(bytes.Clone(buf[:end])) {
				return
			}
			buf = append(buf[:0], buf[end:]...)
			from = len(delimiter)
		}
		if err != nil {
			return
		}
	}
}

// pace writes a picture of size bytes to w FPS times a second: a new one if r
// has one, else the last one again, as a screen on which nothing moves has none.
// It reads no faster than that and leaves nothing out, so the picture at which
// the screen comes to rest is never lost. It returns nil when ctx ends and
// closes r.
func pace(ctx context.Context, w io.Writer, r io.ReadCloser, size int) error {
	ctx, cancel := context.WithCancel(ctx)
	full, empty, over := make(chan []byte), make(chan []byte, 2), make(chan error, 1)
	empty <- make([]byte, size)
	empty <- make([]byte, size)
	go func() {
		for buf := range empty {
			if _, err := io.ReadFull(r, buf); err != nil {
				over <- err
				return
			}
			select {
			case full <- buf:
			case <-ctx.Done():
				over <- nil
				return
			}
		}
		over <- nil
	}()
	ended := false
	defer func() {
		cancel()
		close(empty)
		_ = r.Close()
		if !ended {
			<-over
		}
	}()
	tick := time.NewTicker(FrameDuration)
	defer tick.Stop()
	var shown []byte
	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-over:
			ended = true
			return err
		case <-tick.C:
		}
		select {
		case next := <-full:
			if shown != nil {
				empty <- shown
			}
			shown = next
		default:
		}
		if shown == nil {
			continue
		}
		if _, err := w.Write(shown); err != nil {
			return err
		}
	}
}

// tail keeps the end of what a program said about its trouble.
type tail struct {
	mu  sync.Mutex
	buf []byte
}

const tailSize = 2048

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if n := len(t.buf) - tailSize; n > 0 {
		t.buf = append(t.buf[:0], t.buf[n:]...)
	}
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(string(t.buf))
}

// missing logs what the system lacks and returns err.
func missing(err error, what string, args ...any) error {
	log.Printf("screen sharing: "+what, args...)
	return err
}

// findEncoder is a seam: tests replace it.
var findEncoder = misc.H264Encoder

// encoderName is the encoder of the installed ffmpeg.
func encoderName(ctx context.Context) (string, error) {
	name, err := findEncoder(ctx)
	if err != nil {
		return "", missing(ErrUnsupported, "FFmpeg cannot encode H.264: %v", err)
	}
	return name, nil
}

// wholeScreen is the Source for a system without a dialog of its own.
func wholeScreen(ctx context.Context, device, what string, agreed bool) (*Source, error) {
	encoder, err := encoderName(ctx)
	if err != nil {
		return nil, err
	}
	list, err := misc.FFmpegCommand(ctx, "-hide_banner", "-loglevel", "quiet", "-devices").Output()
	if err != nil || !strings.Contains(string(list), " "+device+" ") {
		return nil, missing(ErrUnsupported, "FFmpeg has no %s (%v)", device, err)
	}
	if !agreed {
		return nil, ErrAskUser
	}
	return &Source{open: func(ctx context.Context) (*Capture, error) {
		return encode(ctx, grabArgs(device, what), encoder, nil)
	}}, nil
}
