package voip

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lugvitc/whats4linux/internal/misc"
	meowcaller "github.com/purpshell/meowcaller"
)

// Camera frames are encoded by ffmpeg (libx264, zero-latency, no B-frames)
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

var (
	openCameraFn   = openCamera
	enableVideoFn  = func(c *meowcaller.Call) error { return c.SetVideoEnabled(true) }
	disableVideoFn = func(c *meowcaller.Call) error { return c.SetVideoEnabled(false) }
	sendVideoFn    = func(c *meowcaller.Call, au []byte, d time.Duration) error { return c.SendVideoWithDuration(au, d) }
	callSendingFn  = func(c *meowcaller.Call) bool { return c.IsSendingVideo() }
)

// localVideoSession owns one running camera encoder feeding a call.
type localVideoSession struct {
	cam    cameraCapture
	stop   chan struct{}
	done   chan struct{}
	closed atomic.Bool
	once   sync.Once
}

func newLocalVideoSession(cam cameraCapture) *localVideoSession {
	return &localVideoSession{cam: cam, stop: make(chan struct{}), done: make(chan struct{})}
}

func (v *localVideoSession) close() {
	if v == nil {
		return
	}
	v.once.Do(func() {
		v.closed.Store(true)
		close(v.stop)
		_ = v.cam.Close()
	})
	<-v.done
}

func (v *localVideoSession) isClosed() bool { return v.closed.Load() }

// startLocalVideo opens the camera and starts sending its video for call.
// For a mid-call upgrade (enable=true) it first announces local video to the
// peer with SetVideoEnabled once the camera is available, so a missing
// camera leaves the call receive-only instead of announcing black video.
// It is a no-op when media has not started, the call changed, or a camera is
// already running.
func (m *Manager) startLocalVideo(call *meowcaller.Call, enable bool) {
	if m == nil || call == nil {
		return
	}
	m.mu.Lock()
	if m.call != call || m.media != call || callEndedFn(call) || m.camera != nil || m.cameraStarting {
		m.mu.Unlock()
		return
	}
	if enable {
		if !m.video { // the upgrade was rolled back while accepting
			m.mu.Unlock()
			return
		}
	} else if !callSendingFn(call) {
		m.mu.Unlock()
		return
	}
	m.cameraStarting = true
	m.cameraGen++
	gen := m.cameraGen
	m.mu.Unlock()

	cam, err := openCameraFn()
	if err != nil {
		m.mu.Lock()
		if m.cameraGen == gen {
			m.cameraStarting = false
		}
		m.mu.Unlock()
		log.Printf("voip: camera unavailable: %v", err)
		return
	}

	announced := false
	if enable {
		// Re-check under the lock before announcing anything to the peer.
		m.mu.Lock()
		ok := m.call == call && m.media == call && m.cameraGen == gen && m.video && !callEndedFn(call)
		m.mu.Unlock()
		if !ok {
			_ = cam.Close()
			m.mu.Lock()
			if m.cameraGen == gen {
				m.cameraStarting = false
			}
			m.mu.Unlock()
			return
		}
		if !callSendingFn(call) {
			if err := enableVideoFn(call); err != nil {
				_ = cam.Close()
				m.mu.Lock()
				if m.cameraGen == gen {
					m.cameraStarting = false
				}
				m.mu.Unlock()
				log.Printf("voip: enable local video: %v", err)
				return
			}
			announced = true
		}
	}

	m.mu.Lock()
	valid := m.call == call && m.media == call && m.cameraGen == gen && !callEndedFn(call) &&
		(!enable || m.video)
	if !valid {
		if m.cameraGen == gen {
			m.cameraStarting = false
		}
		m.mu.Unlock()
		_ = cam.Close()
		if announced && !callEndedFn(call) {
			_ = disableVideoFn(call)
		}
		return
	}
	sess := newLocalVideoSession(cam)
	m.camera = sess
	m.cameraStarting = false
	m.mu.Unlock()

	go m.pumpCamera(call, sess)
	log.Printf("voip: camera video started for call %s", call.ID())
}

// stopLocalVideo stops the current call's camera. With disable=true (a
// cancelled upgrade) it also tells the peer our local video is off.
func (m *Manager) stopLocalVideo(call *meowcaller.Call, disable bool) {
	if m == nil {
		return
	}
	m.mu.Lock()
	var sess *localVideoSession
	if m.call == call {
		sess = m.camera
		m.camera = nil
		m.cameraStarting = false
		m.cameraGen++
	}
	m.mu.Unlock()
	if sess != nil {
		sess.close()
	}
	if disable && sess != nil && !callEndedFn(call) && callSendingFn(call) {
		_ = disableVideoFn(call)
	}
}

// cameraStopped detaches a camera session that exited on its own (device
// unplugged or ffmpeg died) and releases it, so a later start can reopen the
// camera instead of being blocked by a dead session.
func (m *Manager) cameraStopped(call *meowcaller.Call, sess *localVideoSession) {
	m.mu.Lock()
	if m.call == call && m.camera == sess {
		m.camera = nil
		m.cameraGen++
	}
	m.mu.Unlock()
	sess.close()
	m.notify()
}

// pumpCamera forwards encoded access units from the camera to meowcaller.
func (m *Manager) pumpCamera(call *meowcaller.Call, sess *localVideoSession) {
	defer m.cameraStopped(call, sess)
	defer close(sess.done)
	frames := sess.cam.Frames()
	sent := false
	logged := false
	for {
		select {
		case <-sess.stop:
			return
		case au, ok := <-frames:
			if !ok {
				if !sess.isClosed() {
					if err := sess.cam.Err(); err != nil {
						log.Printf("voip: camera stopped: %v", err)
					} else {
						log.Printf("voip: camera stream ended")
					}
				}
				return
			}
			if err := sendVideoFn(call, au, cameraFrameDur); err != nil {
				if !logged {
					logged = true
					log.Printf("voip: send camera video: %v", err)
				}
				continue
			}
			if !sent {
				sent = true
				log.Printf("voip: camera video flowing for call %s", call.ID())
			}
		}
	}
}

// cameraInputArgs builds the ffmpeg input arguments for the local camera.
func cameraInputArgs() ([]string, error) {
	switch runtime.GOOS {
	case "linux":
		return []string{
			"-f", "v4l2",
			"-video_size", fmt.Sprintf("%dx%d", cameraWidth, cameraHeight),
			"-i", linuxCameraDevice(),
		}, nil
	case "darwin":
		return []string{
			"-f", "avfoundation",
			"-framerate", strconv.Itoa(cameraFPS),
			"-video_size", fmt.Sprintf("%dx%d", cameraWidth, cameraHeight),
			"-i", "0",
		}, nil
	case "windows":
		return []string{
			"-f", "dshow",
			"-video_size", fmt.Sprintf("%dx%d", cameraWidth, cameraHeight),
			"-i", "video=default",
		}, nil
	default:
		return nil, fmt.Errorf("camera capture is not supported on %s", runtime.GOOS)
	}
}

// linuxCameraDevice picks the first V4L2 capture node (index 0). UVC webcams
// expose a second metadata node whose index is 1; choosing by index avoids
// handing that node to ffmpeg.
func linuxCameraDevice() string {
	if dev := strings.TrimSpace(os.Getenv("W4L_CAMERA_DEVICE")); dev != "" {
		return dev
	}
	links, _ := filepath.Glob("/sys/class/video4linux/video*")
	sort.Slice(links, func(i, j int) bool {
		ni, _ := strconv.Atoi(strings.TrimPrefix(filepath.Base(links[i]), "video"))
		nj, _ := strconv.Atoi(strings.TrimPrefix(filepath.Base(links[j]), "video"))
		return ni < nj
	})
	fallback := ""
	for _, link := range links {
		name := filepath.Base(link)
		dev := filepath.Join("/dev", name)
		if fallback == "" {
			fallback = dev
		}
		if idx, err := os.ReadFile(filepath.Join(link, "index")); err == nil && strings.TrimSpace(string(idx)) == "0" {
			return dev
		}
	}
	if fallback != "" {
		return fallback
	}
	return "/dev/video0"
}

// cameraFFmpegArgs configures ffmpeg to capture the local camera and emit
// low-latency H.264 Annex-B with an AUD at every access-unit boundary.
func cameraFFmpegArgs() ([]string, error) {
	input, err := cameraInputArgs()
	if err != nil {
		return nil, err
	}
	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin"}
	args = append(args, input...)
	args = append(args,
		"-vf", fmt.Sprintf(
			"fps=%d,scale=%d:%d:flags=fast_bilinear:force_original_aspect_ratio=decrease,pad=%d:%d:(ow-iw)/2:(oh-ih)/2,format=yuv420p",
			cameraFPS, cameraWidth, cameraHeight, cameraWidth, cameraHeight,
		),
		"-c:v", "libx264",
		"-preset", "ultrafast",
		"-tune", "zerolatency",
		"-profile:v", "baseline",
		"-level", "3.0",
		"-pix_fmt", "yuv420p",
		"-b:v", cameraBitrate,
		"-maxrate", cameraBitrate,
		"-bufsize", cameraBitrate,
		"-threads", "1",
		"-x264-params", "keyint=15:min-keyint=15:scenecut=0:aud=1:repeat-headers=1:bframes=0:rc-lookahead=0:sync-lookahead=0",
		"-flush_packets", "1",
		"-f", "h264", "pipe:1",
	)
	return args, nil
}

// openCamera starts ffmpeg capturing the local camera.
func openCamera() (cameraCapture, error) {
	args, err := cameraFFmpegArgs()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	cmd := misc.FFmpegCommand(ctx, args...)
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
			msg := strings.TrimSpace(c.stderr.String())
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
