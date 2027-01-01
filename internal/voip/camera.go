package voip

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lugvitc/whats4linux/internal/misc"
)

// Camera frames are encoded by ffmpeg (zero-latency, no B-frames)
// and fed to meowcaller as Annex-B access units. 15 fps keeps CPU and
// bandwidth low while remaining smooth for a conversation.
const (
	cameraFPS      = 15
	cameraWidth    = 640
	cameraHeight   = 480
	cameraBitrate  = "600k"
	cameraFrameDur = time.Second / cameraFPS
)

// cameraCapture yields encoded H.264 access units from the local camera.
type cameraCapture interface {
	Frames() <-chan []byte
	Err() error
	Close() error
}

// cameraFFmpegArgs configures ffmpeg to read input and emit low-latency
// H.264 Annex-B, with an AUD at every access-unit boundary and a keyframe
// every second. The keyframe interval is also our answer to a receiver that
// asks for one (meowcaller's OnVideoKeyframeRequest): a running ffmpeg cannot
// be told to make a keyframe, and the next one is at most a second away.
func cameraFFmpegArgs(input []string, encoder string) []string {
	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin"}
	args = append(args, input...)
	args = append(args,
		"-vf", fmt.Sprintf(
			"fps=%d,scale=%d:%d:flags=fast_bilinear:force_original_aspect_ratio=decrease,pad=%d:%d:(ow-iw)/2:(oh-ih)/2,format=yuv420p",
			cameraFPS, cameraWidth, cameraHeight, cameraWidth, cameraHeight,
		),
		"-c:v", encoder,
		"-pix_fmt", "yuv420p",
		"-b:v", cameraBitrate,
		"-maxrate", cameraBitrate,
		"-bufsize", cameraBitrate,
		"-threads", "1",
	)
	if encoder == "libx264" {
		args = append(args,
			"-preset", "ultrafast",
			"-tune", "zerolatency",
			"-profile:v", "baseline",
			"-level", "3.0",
			"-x264-params", "keyint=15:min-keyint=15:scenecut=0:aud=1:repeat-headers=1:bframes=0:rc-lookahead=0:sync-lookahead=0",
		)
	} else { // libopenh264: no B-frames or lookahead, but no AUDs either
		args = append(args,
			"-profile:v", "constrained_baseline",
			"-g", strconv.Itoa(cameraFPS),
			"-bsf:v", "h264_metadata=aud=insert",
		)
	}
	return append(args, "-flush_packets", "1", "-f", "h264", "pipe:1")
}

// openCamera starts ffmpeg capturing the local camera with id ("": the first
// one). The capture ends, and the camera is free, once ctx ends or Close
// returns.
func openCamera(ctx context.Context, id string) (cameraCapture, error) {
	encoder, err := misc.H264Encoder(ctx)
	if err != nil {
		return nil, err
	}
	input, err := cameraInput(ctx, id)
	if err != nil {
		return nil, err
	}
	return startCapture(ctx, input, encoder)
}

// startCapture starts ffmpeg encoding input.
func startCapture(ctx context.Context, input []string, encoder string) (cameraCapture, error) {
	ctx, cancel := context.WithCancel(ctx)
	cmd := misc.FFmpegCommand(ctx, cameraFFmpegArgs(input, encoder)...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	stderr := &boundedBuffer{max: 4096}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, fmt.Errorf("start ffmpeg camera: %w", err)
	}
	c := &ffmpegCamera{
		cmd:    cmd,
		cancel: cancel,
		frames: make(chan []byte, 1),
		done:   make(chan struct{}),
		exited: make(chan struct{}),
		stderr: stderr,
	}
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		parser := &annexBReader{r: bufio.NewReaderSize(stdout, 32*1024)}
		for {
			au, err := parser.nextAU()
			if err != nil {
				if !errors.Is(err, io.EOF) && !c.closed.Load() {
					c.setErr(fmt.Errorf("read camera video: %w", err))
					// Stop ffmpeg now; waiting for Close would leave the
					// process and its FDs alive if it does not exit by itself.
					c.cancel()
				}
				return
			}
			select {
			case c.frames <- au:
			case <-c.done:
				return
			}
		}
	}()
	go func() {
		<-readDone
		waitErr := cmd.Wait()
		if waitErr != nil && !c.closed.Load() {
			msg := cameraProblem(c.stderr.String(), input)
			if msg != "" {
				c.setErr(fmt.Errorf("ffmpeg camera: %v: %s", waitErr, msg))
			} else {
				c.setErr(fmt.Errorf("ffmpeg camera: %w", waitErr))
			}
		}
		close(c.frames)
		close(c.exited)
	}()
	return c, nil
}

type ffmpegCamera struct {
	cmd    *exec.Cmd
	cancel context.CancelFunc
	frames chan []byte
	done   chan struct{}
	exited chan struct{}
	stderr *boundedBuffer
	closed atomic.Bool
	once   sync.Once
	errMu  sync.Mutex
	err    error
}

func (c *ffmpegCamera) Frames() <-chan []byte { return c.frames }

func (c *ffmpegCamera) Err() error {
	c.errMu.Lock()
	defer c.errMu.Unlock()
	return c.err
}

func (c *ffmpegCamera) setErr(err error) {
	c.errMu.Lock()
	if c.err == nil {
		c.err = err
	}
	c.errMu.Unlock()
}

func (c *ffmpegCamera) Close() error {
	c.once.Do(func() {
		c.closed.Store(true)
		close(c.done)
		c.cancel()
	})
	<-c.exited
	return c.Err()
}

// boundedBuffer keeps the last max bytes written (ffmpeg stderr diagnostics).
type boundedBuffer struct {
	mu  sync.Mutex
	buf []byte
	max int
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	if len(p) >= b.max {
		b.buf = append(b.buf[:0], p[len(p)-b.max:]...)
	} else {
		if len(b.buf)+len(p) > b.max {
			drop := len(b.buf) + len(p) - b.max
			copy(b.buf, b.buf[drop:])
			b.buf = b.buf[:len(b.buf)-drop]
		}
		b.buf = append(b.buf, p...)
	}
	b.mu.Unlock()
	return len(p), nil
}

func (b *boundedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.buf)
}

// annexBReader splits a raw Annex-B H.264 stream into access units. ffmpeg's
// x264 encoder is configured with aud=1, so each frame starts with an AUD
// NAL (type 9) whose arrival ends the previous access unit.
type annexBReader struct {
	r       io.Reader
	buf     []byte
	scratch []byte
	pending []byte // AUD that starts the next access unit
	eof     bool
}

func (p *annexBReader) readMore() error {
	if len(p.scratch) == 0 {
		p.scratch = make([]byte, 32*1024)
	}
	n, err := p.r.Read(p.scratch)
	if n > 0 {
		p.buf = append(p.buf, p.scratch[:n]...)
	}
	if err != nil {
		if errors.Is(err, io.EOF) {
			p.eof = true
			return nil
		}
		return err
	}
	return nil
}

// startCode finds an Annex-B start code (00 00 01 or 00 00 00 01).
func startCode(b []byte, from int) (idx, length int) {
	for i := from; i+2 < len(b); i++ {
		if b[i] != 0 || b[i+1] != 0 {
			continue
		}
		if b[i+2] == 1 {
			return i, 3
		}
		if i+3 < len(b) && b[i+2] == 0 && b[i+3] == 1 {
			return i, 4
		}
	}
	return -1, 0
}

func (p *annexBReader) nextNAL() ([]byte, error) {
	for {
		idx, scLen := startCode(p.buf, 0)
		if idx < 0 {
			if p.eof {
				return nil, io.EOF
			}
			if err := p.readMore(); err != nil {
				return nil, err
			}
			continue
		}
		if idx > 0 {
			p.buf = p.buf[idx:]
		}
		next, _ := startCode(p.buf, scLen)
		if next < 0 {
			if p.eof {
				nal := bytes.Clone(p.buf[scLen:])
				p.buf = nil
				if len(nal) == 0 {
					return nil, io.EOF
				}
				return nal, nil
			}
			if err := p.readMore(); err != nil {
				return nil, err
			}
			continue
		}
		nal := bytes.Clone(p.buf[scLen:next])
		p.buf = p.buf[next:]
		if len(nal) == 0 {
			continue
		}
		return nal, nil
	}
}

func (p *annexBReader) nextAU() ([]byte, error) {
	au := p.pending
	p.pending = nil
	for {
		nal, err := p.nextNAL()
		if err != nil {
			if len(au) > 0 {
				return au, nil
			}
			return nil, err
		}
		typ := nal[0] & 0x1f
		if typ == 9 && len(au) > 0 {
			next := make([]byte, 0, len(nal)+4)
			next = append(next, 0, 0, 0, 1)
			next = append(next, nal...)
			p.pending = next
			return au, nil
		}
		au = append(au, 0, 0, 0, 1)
		au = append(au, nal...)
	}
}
