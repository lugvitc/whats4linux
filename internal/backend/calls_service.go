package backend

import (
	"context"
	"fmt"
	"sync"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/voip"
)

var _ model.CallService = (*Backend)(nil)

// listAudioDevices enumerates the sound devices (malgo); a seam for tests.
var listAudioDevices = voip.ListAudioDevices

// ListAudioDevices lists the sound inputs and outputs, each list starting
// with the system default (ID "", Default true). InputID/OutputID are the
// call manager's selection when it is attached ("" = system default).
//
// The enumeration runs in its own goroutine so ctx is honoured while the
// audio backend is slow: when ctx ends first, ctx.Err() is returned at once
// (the enumeration finishes in the background). Concurrent callers share
// one enumeration (single flight): only one runs at a time and every
// caller waiting for it gets its result (an independent copy). Nothing is
// cached: a call after it finished enumerates again.
//
// Errors: ErrClosed, the context's error or the audio backend's error.
// Works before login. Performs audio I/O; never call it on the GTK main
// thread.
func (b *Backend) ListAudioDevices(ctx context.Context) (model.AudioDevices, error) {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return model.AudioDevices{}, opErr
	}
	defer done()
	call := audioFlight.join(listAudioDevices)
	select {
	case <-ctx.Done():
		audioFlight.leave(call)
		return model.AudioDevices{}, ctx.Err()
	case <-call.done:
		audioFlight.leave(call)
		if call.err != nil {
			return model.AudioDevices{}, fmt.Errorf("backend: list audio devices: %w", call.err)
		}
		d := call.d // shared: only read (audioDevicesFrom copies the lists)
		if v := b.vp(); v != nil {
			info := v.Info()
			d.InputID, d.OutputID = info.InputID, info.OutputID
		}
		return audioDevicesFrom(d), nil
	}
}

// audioFlight is the device enumeration in flight (the sound system is
// one per process, so it is shared by every Backend).
var audioFlight audioSingleflight

// audioSingleflight runs at most one enumeration at a time and lets
// concurrent callers share its result.
type audioSingleflight struct {
	mu  sync.Mutex
	cur *audioCall // running; nil when none
}

// audioCall is one enumeration: d and err are set before done is closed.
type audioCall struct {
	done    chan struct{}
	d       voip.AudioDevices
	err     error
	waiters int // callers waiting (audioSingleflight.mu)
}

// join returns the enumeration in flight, starting one with list when
// none runs. A panic in list becomes the call's error.
func (f *audioSingleflight) join(list func() (voip.AudioDevices, error)) *audioCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.cur != nil {
		f.cur.waiters++
		return f.cur
	}
	c := &audioCall{done: make(chan struct{}), waiters: 1}
	f.cur = c
	go func() {
		defer func() {
			if r := recover(); r != nil {
				c.err = fmt.Errorf("audio enumeration panicked: %v", r)
			}
			f.mu.Lock()
			if f.cur == c {
				f.cur = nil // the next caller enumerates afresh
			}
			f.mu.Unlock()
			close(c.done)
		}()
		c.d, c.err = list()
	}()
	return c
}

// leave records that a caller stopped waiting for c.
func (f *audioSingleflight) leave(c *audioCall) {
	f.mu.Lock()
	c.waiters--
	f.mu.Unlock()
}

// audioDevicesFrom converts voip devices, keeping their order (the voip
// "Default" entry stays ID "" with Default true). Lists are never nil.
func audioDevicesFrom(d voip.AudioDevices) model.AudioDevices {
	conv := func(in []voip.AudioDevice) []model.AudioDevice {
		out := make([]model.AudioDevice, 0, len(in))
		for _, a := range in {
			out = append(out, model.AudioDevice{ID: a.ID, Name: validUTF8(a.Name), Default: a.Default})
		}
		return out
	}
	return model.AudioDevices{Inputs: conv(d.Inputs), Outputs: conv(d.Outputs), InputID: d.InputID, OutputID: d.OutputID}
}
