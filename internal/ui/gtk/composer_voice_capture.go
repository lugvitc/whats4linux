package gtkui

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"runtime"
	"sync/atomic"
	"unsafe"

	"github.com/gen2brain/malgo"
)

// startVoiceCapture keeps the encoder's frame channel open while replacing
// microphones. A failed switch leaves the current microphone recording.
func startVoiceCapture(ctx context.Context, deviceID string, r *voiceRecording, frames chan<- []byte, onSelected func(string, error)) (func(), error) {
	audio, err := malgo.InitContext(nil, malgo.ContextConfig{}, nil)
	if err != nil {
		return nil, err
	}
	type input struct {
		dev     *malgo.Device
		pin     runtime.Pinner
		closing atomic.Bool
	}
	open := func(id string) (*input, error) {
		cfg := malgo.DefaultDeviceConfig(malgo.Capture)
		cfg.Capture.Format = malgo.FormatS16
		cfg.Capture.Channels = 1
		cfg.SampleRate = 48000
		cfg.Alsa.NoMMap = 1
		in := new(input)
		if id != "" {
			infos, err := audio.Devices(malgo.Capture)
			if err != nil {
				return nil, err
			}
			found := false
			for _, info := range infos {
				if info.ID.String() == id {
					deviceID := info.ID
					in.pin.Pin(&deviceID)
					cfg.Capture.DeviceID = unsafe.Pointer(&deviceID)
					found = true
					break
				}
			}
			if !found {
				return nil, fmt.Errorf("audio input device not found")
			}
		}
		dev, err := malgo.InitDevice(audio.Context, cfg, malgo.DeviceCallbacks{
			Data: func(_, data []byte, _ uint32) {
				if r.paused.Load() || in.closing.Load() {
					return
				}
				r.samples.Add(uint64(len(data) / 2))
				var peak uint32
				for i := 0; i+1 < len(data); i += 2 {
					n := int(int16(binary.LittleEndian.Uint16(data[i:])))
					if n < 0 {
						n = -n
					}
					if uint32(n) > peak {
						peak = uint32(n)
					}
				}
				r.level.Store(peak)
				select {
				case frames <- bytes.Clone(data):
				default:
					r.cancel()
				}
			},
			Stop: func() {
				if !in.closing.Load() {
					r.cancel()
				}
			},
		})
		if err != nil {
			in.pin.Unpin()
			return nil, err
		}
		in.dev = dev
		if err := dev.Start(); err != nil {
			in.closing.Store(true)
			dev.Uninit()
			in.pin.Unpin()
			return nil, err
		}
		return in, nil
	}
	closeInput := func(in *input) {
		in.closing.Store(true)
		_ = in.dev.Stop()
		in.dev.Uninit()
		in.pin.Unpin()
	}
	current, err := open(deviceID)
	if err != nil {
		_ = audio.Uninit()
		audio.Free()
		return nil, err
	}
	captureCtx, captureCancel := context.WithCancel(ctx)
	selectedID := deviceID
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer audio.Free()
		defer audio.Uninit()
		defer func() { closeInput(current) }()
		for {
			select {
			case <-captureCtx.Done():
				return
			case id := <-r.switchDevice:
				if id == selectedID {
					if onSelected != nil {
						onSelected(id, nil)
					}
					continue
				}
				next, err := open(id)
				if err == nil {
					closeInput(current)
					current = next
					selectedID = id
				}
				if onSelected != nil {
					onSelected(id, err)
				}
			}
		}
	}()
	return func() { captureCancel(); <-done }, nil
}
