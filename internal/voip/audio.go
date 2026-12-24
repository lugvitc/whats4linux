package voip

import (
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"runtime"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/gen2brain/malgo"
	meowcaller "github.com/purpshell/meowcaller"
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

func ListAudioDevices() (AudioDevices, error) {
	ctx, err := malgo.InitContext(nil, malgo.ContextConfig{}, nil)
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
	return malgo.DeviceID{}, fmt.Errorf("audio device %s not found", id)
}

func openMic(deviceID string) (meowcaller.AudioSource, error) {
	ctx, err := malgo.InitContext(nil, malgo.ContextConfig{}, nil)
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

	// One frame, overwritten by the newest capture: the player consumes one
	// frame every 60 ms, so a deeper queue that fills while media is still
	// connecting would permanently add that queue's worth of delay.
	src := &micSource{frames: make(chan []float32, 1), done: make(chan struct{}), pinner: &pinner}
	onData := func(_, in []byte, _ uint32) {
		src.capture(in)
	}

	dev, err := malgo.InitDevice(ctx.Context, cfg, malgo.DeviceCallbacks{Data: onData})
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

type micSource struct {
	ctx    *malgo.AllocatedContext
	dev    *malgo.Device
	frames chan []float32
	done   chan struct{}
	pinner *runtime.Pinner
	once   sync.Once

	mu    sync.Mutex
	muted bool
	acc   []float32
}

// capture converts one capture buffer into frames. While muted the input
// is replaced with silence instead of speech so stale audio is never
// queued, yet ReadFrame keeps advancing and the media send loop keeps the
// relay alive.
func (m *micSource) capture(in []byte) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := 0; i+3 < len(in); i += 4 {
		var sample float32
		if !m.muted {
			sample = math.Float32frombits(binary.LittleEndian.Uint32(in[i:]))
		}
		m.acc = append(m.acc, sample)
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
	for drained := false; !drained; {
		select {
		case <-m.frames:
		default:
			drained = true
		}
	}
	if !muted {
		return
	}
	m.pushFrame(make([]float32, meowcaller.FrameSamples))
}

func (m *micSource) ReadFrame() ([]float32, error) {
	select {
	case frame := <-m.frames:
		return frame, nil
	case <-m.done:
		return nil, io.EOF
	}
}

func (m *micSource) Close() error {
	m.once.Do(func() {
		close(m.done) // unblock ReadFrame so a Player switching away is not stuck
		_ = m.dev.Stop()
		m.dev.Uninit()
		_ = m.ctx.Uninit()
		m.ctx.Free()
		if m.pinner != nil {
			m.pinner.Unpin()
		}
	})
	return nil
}

func openSpeaker(deviceID string) (meowcaller.AudioSink, error) {
	ctx, err := malgo.InitContext(nil, malgo.ContextConfig{}, nil)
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
		need := int(count)
		n := s.ring.read(out, need)
		clear(out[n*4 : need*4])
	}

	dev, err := malgo.InitDevice(ctx.Context, cfg, malgo.DeviceCallbacks{Data: onData})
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
	ctx    *malgo.AllocatedContext
	dev    *malgo.Device
	pinner *runtime.Pinner
	ring   pcmRing
	closed atomic.Bool
	once   sync.Once
}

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
		_ = s.dev.Stop()
		s.dev.Uninit()
		_ = s.ctx.Uninit()
		s.ctx.Free()
		if s.pinner != nil {
			s.pinner.Unpin()
		}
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
