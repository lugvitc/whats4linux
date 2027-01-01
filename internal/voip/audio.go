package voip

import (
	"encoding/binary"
	"errors"
	"io"
	"math"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/gen2brain/malgo"
	meowcaller "github.com/purpshell/meowcaller"

	"github.com/lugvitc/whats4linux/internal/voip/echo"
)

const numChannels = 1

type AudioDevice struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	Default bool   `json:"default"`
}

type AudioDevices struct {
	Inputs   []AudioDevice `json:"inputs"`
	Outputs  []AudioDevice `json:"outputs"`
	InputID  string        `json:"input_id"`
	OutputID string        `json:"output_id"`
}

// callAudioName is what sound servers (and their mixers) call the app's
// call audio. They remember mute and volume per application name, so with
// the app's own name a video muted in a chat also silenced the next call.
const callAudioName = "Whats4Linux calls"

// callAudioConfig names the call audio; unpin once the context is open
// (miniaudio copies the name).
func callAudioConfig() (cfg malgo.ContextConfig, unpin func()) {
	name := append([]byte(callAudioName), 0)
	pinner := &runtime.Pinner{}
	pinner.Pin(&name[0])
	cfg.Pulse.PApplicationName = &name[0]
	return cfg, pinner.Unpin
}

func openCallAudio() (*malgo.AllocatedContext, error) {
	cfg, unpin := callAudioConfig()
	defer unpin()
	return malgo.InitContext(nil, cfg, nil)
}

func ListAudioDevices() (AudioDevices, error) {
	ctx, err := openCallAudio()
	if err != nil {
		return AudioDevices{}, err
	}
	defer func() {
		_ = ctx.Uninit()
		ctx.Free()
	}()

	inputs, err := collectDevices(ctx, malgo.Capture, "input")
	if err != nil {
		return AudioDevices{}, err
	}
	outputs, err := collectDevices(ctx, malgo.Playback, "output")
	if err != nil {
		return AudioDevices{}, err
	}
	return AudioDevices{Inputs: inputs, Outputs: outputs}, nil
}

func collectDevices(ctx *malgo.AllocatedContext, kind malgo.DeviceType, label string) ([]AudioDevice, error) {
	infos, err := ctx.Devices(kind)
	if err != nil {
		return nil, err
	}
	out := make([]AudioDevice, 0, len(infos)+1)
	out = append(out, AudioDevice{ID: "", Name: "Default", Kind: label, Default: true})
	for _, info := range infos {
		out = append(out, AudioDevice{
			ID:      info.ID.String(),
			Name:    info.Name(),
			Kind:    label,
			Default: info.IsDefault != 0,
		})
	}
	return out, nil
}

var errDeviceGone = errors.New("the audio device is not there")

func lookupDeviceID(ctx *malgo.AllocatedContext, kind malgo.DeviceType, id string) (malgo.DeviceID, error) {
	if id == "" {
		return malgo.DeviceID{}, nil
	}
	infos, err := ctx.Devices(kind)
	if err != nil {
		return malgo.DeviceID{}, err
	}
	for _, info := range infos {
		if info.ID.String() == id {
			return info.ID, nil
		}
	}
	return malgo.DeviceID{}, errDeviceGone
}

func openMic(deviceID string) (meowcaller.AudioSource, error) {
	ctx, err := openCallAudio()
	if err != nil {
		return nil, err
	}

	cfg := malgo.DefaultDeviceConfig(malgo.Capture)
	cfg.Capture.Format = malgo.FormatF32
	cfg.Capture.Channels = numChannels
	cfg.SampleRate = meowcaller.SampleRate
	cfg.Alsa.NoMMap = 1
	var pinner runtime.Pinner
	id, err := lookupDeviceID(ctx, malgo.Capture, deviceID)
	if err != nil {
		_ = ctx.Uninit()
		ctx.Free()
		return nil, err
	}
	if deviceID != "" {
		pinner.Pin(&id)
		cfg.Capture.DeviceID = unsafe.Pointer(&id)
	}

	src := newMicSource()
	src.pinner = &pinner
	onData := func(_, in []byte, _ uint32) {
		src.beat()
		src.capture(in)
	}

	dev, err := malgo.InitDevice(ctx.Context, cfg, malgo.DeviceCallbacks{Data: onData, Stop: src.stop})
	if err != nil {
		pinner.Unpin()
		_ = ctx.Uninit()
		ctx.Free()
		return nil, err
	}
	if err := dev.Start(); err != nil {
		pinner.Unpin()
		dev.Uninit()
		_ = ctx.Uninit()
		ctx.Free()
		return nil, err
	}
	src.ctx = ctx
	src.dev = dev
	return src, nil
}

// The player takes one 60 ms frame every 60 ms, but sound servers deliver
// what they like: usually 10 ms at a time, up to 170 ms at once when some
// other program asked for large buffers.
const (
	// micQueueFrames holds the largest such delivery on top of a frame that
	// is still waiting, so nothing is lost while both sides run at the same
	// speed. It is also the most the queue can add to the delay (240 ms).
	micQueueFrames = 4
	// micIdle: a player that has not read for this long was not running
	// (media still connecting, a stall). Everything queued in between is
	// old, and since both sides run at the same speed it would delay the
	// whole rest of the call.
	micIdle = 200 * time.Millisecond
	// micTrimReads: a frame that was left over after every one of this many
	// reads (2 s) is no reserve for bursts but only delay.
	micTrimReads = 32
	// micUnmuteHush is how much stays silent after an unmute: the next buffer
	// of the device can hold what was said just before it.
	micUnmuteHush = meowcaller.FrameSamples
)

type micSource struct {
	heartbeat
	ctx    *malgo.AllocatedContext
	dev    *malgo.Device
	frames chan []float32
	done   chan struct{}
	pinner *runtime.Pinner
	once   sync.Once

	mu    sync.Mutex
	muted bool
	acc   []float32
	hush  int // samples still to replace with silence
	echo  *echo.Canceller
	raw   []float32 // as recorded, before echo; kept to reuse its memory

	// Used by ReadFrame only, which the player calls from one goroutine.
	lastRead time.Time
	reads    int
	spare    int // fewest frames left over in the last reads
}

func newMicSource() *micSource {
	return &micSource{frames: make(chan []float32, micQueueFrames), done: make(chan struct{})}
}

// capture converts one capture buffer into frames. While muted the input
// is replaced with silence instead of speech so stale audio is never
// queued, yet ReadFrame keeps advancing and the media send loop keeps the
// relay alive.
func (m *micSource) capture(in []byte) {
	m.mu.Lock()
	defer m.mu.Unlock()
	start := len(m.acc)
	if m.echo == nil {
		m.acc = appendSamples(m.acc, in)
	} else { // also while muted: it would forget the room
		m.raw = appendSamples(m.raw[:0], in)
		m.acc = m.echo.Process(m.acc, m.raw)
	}
	for i := start; i < len(m.acc); i++ {
		if m.hush > 0 {
			m.hush--
		} else if !m.muted {
			break
		}
		m.acc[i] = 0
	}
	for len(m.acc) >= meowcaller.FrameSamples {
		f := make([]float32, meowcaller.FrameSamples)
		copy(f, m.acc[:meowcaller.FrameSamples])
		m.acc = m.acc[meowcaller.FrameSamples:]
		m.pushFrame(f)
	}
}

// pushFrame queues f, replacing the oldest queued frame when full so the
// player always sends current audio instead of falling behind forever.
func (m *micSource) pushFrame(f []float32) {
	select {
	case m.frames <- f:
		return
	default:
	}
	select {
	case <-m.frames:
	default:
	}
	select {
	case m.frames <- f:
	default:
	}
}

// SetMuted drops already captured frames and switches capture between
// speech and silence. A silence frame is also queued so a ReadFrame that
// was already blocked wakes immediately and Player sends silence instead
// of stalling the outbound media loop.
func (m *micSource) SetMuted(muted bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.muted == muted {
		return
	}
	m.muted = muted
	m.acc = m.acc[:0]
	m.dropFrames(len(m.frames))
	if !muted {
		m.hush = micUnmuteHush
		if m.echo != nil {
			m.hush += echoHush
		}
		return
	}
	m.pushFrame(make([]float32, meowcaller.FrameSamples))
}

// useEcho has the echo of the speaker taken out from now on.
func (m *micSource) useEcho(c *echo.Canceller) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.echo = c
	m.acc = m.acc[:0]
	m.dropFrames(len(m.frames))
}

// dropFrames discards up to n of the oldest queued frames.
func (m *micSource) dropFrames(n int) {
	for range n {
		select {
		case <-m.frames:
		default:
			return
		}
	}
}

func (m *micSource) ReadFrame() ([]float32, error) {
	if time.Since(m.lastRead) > micIdle {
		m.dropFrames(len(m.frames) - 1)
		m.reads, m.spare = 0, micQueueFrames
	}
	select {
	case frame := <-m.frames:
		m.lastRead = time.Now()
		m.spare = min(m.spare, len(m.frames))
		if m.reads++; m.reads == micTrimReads {
			m.dropFrames(m.spare)
			m.reads, m.spare = 0, micQueueFrames
		}
		return frame, nil
	case <-m.done:
		return nil, io.EOF
	}
}

func (m *micSource) Close() error {
	m.once.Do(func() {
		close(m.done) // unblock ReadFrame so a Player switching away is not stuck
		release(func() { closeDevice(m.dev, m.ctx, m.pinner) })
	})
	return nil
}

func closeDevice(dev *malgo.Device, ctx *malgo.AllocatedContext, pinner *runtime.Pinner) {
	_ = dev.Stop()
	dev.Uninit()
	_ = ctx.Uninit()
	ctx.Free()
	pinner.Unpin()
}

func openSpeaker(deviceID string) (meowcaller.AudioSink, error) {
	ctx, err := openCallAudio()
	if err != nil {
		return nil, err
	}

	cfg := malgo.DefaultDeviceConfig(malgo.Playback)
	cfg.Playback.Format = malgo.FormatF32
	cfg.Playback.Channels = numChannels
	cfg.SampleRate = meowcaller.SampleRate
	var pinner runtime.Pinner
	id, err := lookupDeviceID(ctx, malgo.Playback, deviceID)
	if err != nil {
		_ = ctx.Uninit()
		ctx.Free()
		return nil, err
	}
	if deviceID != "" {
		pinner.Pin(&id)
		cfg.Playback.DeviceID = unsafe.Pointer(&id)
	}

	s := &speakerSink{ctx: ctx, pinner: &pinner, ring: newPCMRing(playoutSamples)}
	onData := func(out, _ []byte, count uint32) {
		s.beat()
		s.fill(out[:count*4])
	}

	dev, err := malgo.InitDevice(ctx.Context, cfg, malgo.DeviceCallbacks{Data: onData, Stop: s.stop})
	if err != nil {
		pinner.Unpin()
		_ = ctx.Uninit()
		ctx.Free()
		return nil, err
	}
	if err := dev.Start(); err != nil {
		pinner.Unpin()
		dev.Uninit()
		_ = ctx.Uninit()
		ctx.Free()
		return nil, err
	}
	s.dev = dev
	return s, nil
}

// ~128 ms at 16 kHz; power of two so wrap is a mask.
const playoutSamples = 2048

type speakerSink struct {
	heartbeat
	ctx    *malgo.AllocatedContext
	dev    *malgo.Device
	pinner *runtime.Pinner
	ring   pcmRing
	closed atomic.Bool
	once   sync.Once
	echo   atomic.Pointer[echo.Canceller]
	played []float32 // used by fill only, kept to reuse its memory
}

// fill gives the device what to play: silence once there is nothing left.
func (s *speakerSink) fill(out []byte) {
	n := s.ring.read(out, len(out)/4)
	clear(out[n*4:])
	if c := s.echo.Load(); c != nil {
		s.played = appendSamples(s.played[:0], out)
		c.Played(s.played)
	}
}

func (s *speakerSink) useEcho(c *echo.Canceller) { s.echo.Store(c) }

func (s *speakerSink) WriteFrame(frame []float32) error {
	if s.closed.Load() {
		return nil
	}
	s.ring.write(frame)
	return nil
}

func (s *speakerSink) Close() error {
	s.once.Do(func() {
		s.closed.Store(true)
		release(func() { closeDevice(s.dev, s.ctx, s.pinner) })
	})
	return nil
}

// pcmRing: one writer (WriteFrame), one reader (malgo). Full → drop this frame.
type pcmRing struct {
	buf     []float32
	mask    uint32
	in, out atomic.Uint32
}

func newPCMRing(n int) pcmRing {
	size := 1
	for size < n {
		size *= 2
	}
	return pcmRing{buf: make([]float32, size), mask: uint32(size - 1)}
}

func (r *pcmRing) used(in, out uint32) int {
	n := in - out
	if n > uint32(len(r.buf)) {
		return len(r.buf)
	}
	return int(n)
}

func (r *pcmRing) write(src []float32) {
	in := r.in.Load()
	if len(src) > len(r.buf)-r.used(in, r.out.Load()) {
		return
	}
	start := int(in & r.mask)
	n := copy(r.buf[start:], src)
	copy(r.buf, src[n:])
	r.in.Store(in + uint32(len(src)))
}

func (r *pcmRing) read(dst []byte, want int) int {
	out := r.out.Load()
	n := min(want, len(dst)/4, r.used(r.in.Load(), out))
	for i := range n {
		v := r.buf[(out+uint32(i))&r.mask]
		binary.LittleEndian.PutUint32(dst[i*4:], math.Float32bits(v))
	}
	r.out.Store(out + uint32(n))
	return n
}
