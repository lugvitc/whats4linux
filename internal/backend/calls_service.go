package backend

import (
	"context"
	"fmt"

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
// (the enumeration finishes in the background and is discarded).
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
	type result struct {
		d   voip.AudioDevices
		err error
	}
	ch := make(chan result, 1) // buffered: an abandoned enumeration never blocks
	list := listAudioDevices
	go func() {
		d, err := list()
		ch <- result{d, err}
	}()
	select {
	case <-ctx.Done():
		return model.AudioDevices{}, ctx.Err()
	case r := <-ch:
		if r.err != nil {
			return model.AudioDevices{}, fmt.Errorf("backend: list audio devices: %w", r.err)
		}
		if v := b.vp(); v != nil {
			info := v.Info()
			r.d.InputID, r.d.OutputID = info.InputID, info.OutputID
		}
		return audioDevicesFrom(r.d), nil
	}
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
