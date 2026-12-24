package fake

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

var _ model.CallService = (*Backend)(nil)
var _ model.CallVideoService = (*Backend)(nil)

// callBusyLocked reports whether a call is in progress. Caller holds b.mu.
func (b *Backend) callBusyLocked() bool {
	return b.call.State != model.CallStateIdle && b.call.State != model.CallStateEnded
}

// setCallLocked moves the call to state st and emits EventCall. Caller
// holds b.mu.
func (b *Backend) setCallLocked(st string) {
	b.call.State = st
	switch {
	case st == model.CallStateActive && b.call.Video:
		b.call.VideoActive = true
	case st == model.CallStateEnded:
		b.call.VideoActive = false
	}
	cp := b.call
	b.emitLocked(model.Event{Type: model.EventCall, Call: &cp})
}

// walkCallLocked moves call id through states, one per StatusStep, while
// it stays current: a step to idle needs the call ended, any other step a
// call in progress. Caller holds b.mu.
func (b *Backend) walkCallLocked(id string, states ...string) {
	b.wg.Add(1)
	go func() {
		defer b.wg.Done()
		t := time.NewTimer(b.opts.StatusStep)
		defer t.Stop()
		for i, st := range states {
			if i > 0 {
				t.Reset(b.opts.StatusStep)
			}
			select {
			case <-b.done:
				return
			case <-t.C:
			}
			b.mu.Lock()
			ok := b.call.ID == id && !b.closed && b.callBusyLocked()
			if st == model.CallStateIdle {
				ok = b.call.ID == id && !b.closed && b.call.State == model.CallStateEnded
			}
			if ok {
				b.setCallLocked(st)
			}
			b.mu.Unlock()
			if !ok {
				return
			}
		}
	}()
}

// PlaceCall calls a user: calling, then ringing, then active (one
// StatusStep apart). Group JIDs are ErrUnsupported; another call in
// progress or a blocked peer is ErrNotAllowed; offline (netLocked) an
// error matching model.ErrOffline.
func (b *Backend) PlaceCall(ctx context.Context, target string) error {
	return b.placeCall(ctx, target, false)
}

// PlaceVideoCall starts a video call; errors match PlaceCall.
func (b *Backend) PlaceVideoCall(ctx context.Context, target string) error {
	return b.placeCall(ctx, target, true)
}

func (b *Backend) placeCall(ctx context.Context, target string, video bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.HasSuffix(target, "@g.us") {
		return fmt.Errorf("fake: group calls: %w", model.ErrUnsupported)
	}
	if !userJID(target) || target == selfJID {
		return fmt.Errorf("fake: call target %q: %w", target, model.ErrInvalid)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.netLocked(); err != nil {
		return err
	}
	if b.callBusyLocked() {
		return fmt.Errorf("fake: a call is in progress: %w", model.ErrNotAllowed)
	}
	if b.x.blocked[target] {
		return fmt.Errorf("fake: %q is blocked: %w", target, model.ErrNotAllowed)
	}
	b.newCallLocked(target, model.CallOutgoing, video)
	b.setCallLocked(model.CallStateCalling)
	b.walkCallLocked(b.call.ID, model.CallStateRinging, model.CallStateActive)
	return nil
}

// newCallLocked starts a call record with peer. Caller holds b.mu.
func (b *Backend) newCallLocked(peer, dir string, video bool) {
	b.nextCall++
	b.call = model.Call{
		ID: fmt.Sprintf("fake-call-%d", b.nextCall), PeerJID: peer, ChatJID: peer,
		Name: b.contactNameLocked(peer), Direction: dir,
		InputID: b.x.audio.InputID, OutputID: b.x.audio.OutputID,
		Video: video, VideoActive: video,
	}
}

// SimulateIncomingCall makes peerJID ring us (EventCall, State ringing).
// It is ignored while a call is in progress or after Close.
func (b *Backend) SimulateIncomingCall(peerJID string) {
	b.simulateIncomingCall(peerJID, false)
}

// SimulateIncomingVideoCall makes peerJID ring us with a video call.
func (b *Backend) SimulateIncomingVideoCall(peerJID string) {
	b.simulateIncomingCall(peerJID, true)
}

func (b *Backend) simulateIncomingCall(peerJID string, video bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.callBusyLocked() {
		return
	}
	b.newCallLocked(peerJID, model.CallIncoming, video)
	b.setCallLocked(model.CallStateRinging)
}

// ringingLocked checks for a connection (netLocked: closed, not logged
// in or offline) and a ringing incoming call. Caller holds b.mu.
func (b *Backend) ringingLocked() error {
	if err := b.netLocked(); err != nil {
		return err
	}
	if b.call.Direction != model.CallIncoming || b.call.State != model.CallStateRinging {
		return fmt.Errorf("fake: no incoming call is ringing: %w", model.ErrNotAllowed)
	}
	return nil
}

// AnswerCall accepts the ringing incoming call: connecting, then active.
func (b *Backend) AnswerCall() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.ringingLocked(); err != nil {
		return err
	}
	b.setCallLocked(model.CallStateConnecting)
	b.walkCallLocked(b.call.ID, model.CallStateActive)
	return nil
}

// RejectCall declines the ringing incoming call: ended, then idle.
func (b *Backend) RejectCall() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.ringingLocked(); err != nil {
		return err
	}
	b.setCallLocked(model.CallStateEnded)
	b.walkCallLocked(b.call.ID, model.CallStateIdle)
	return nil
}

// HangUp ends the current call: ended, then idle (no-op without one).
func (b *Backend) HangUp() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return ErrClosed
	}
	if !b.callBusyLocked() {
		return nil
	}
	b.setCallLocked(model.CallStateEnded)
	b.walkCallLocked(b.call.ID, model.CallStateIdle)
	return nil
}

// CurrentCall returns the current (or last) call; State "idle" without one.
func (b *Backend) CurrentCall() model.Call {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.call
}

// SetCallMuted mutes or unmutes the active call's microphone (EventCall).
func (b *Backend) SetCallMuted(muted bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return ErrClosed
	}
	if !b.callBusyLocked() {
		return fmt.Errorf("fake: no active call: %w", model.ErrNotAllowed)
	}
	if b.call.Muted == muted {
		return nil
	}
	b.call.Muted = muted
	b.setCallLocked(b.call.State)
	return nil
}

// SetCallCamera turns our camera on or off in the current call (EventCall).
func (b *Backend) SetCallCamera(on bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return ErrClosed
	}
	if !b.callBusyLocked() {
		return fmt.Errorf("fake: no active call: %w", model.ErrNotAllowed)
	}
	if b.call.CameraOn == on {
		return nil
	}
	b.call.CameraOn = on
	b.setCallLocked(b.call.State)
	return nil
}

// CallVideo returns a synthetic frame for an active video call, so the UI
// can be exercised without a real peer.
func (b *Backend) CallVideo() (model.VideoFrame, uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.call.State != model.CallStateActive || !b.call.Video || !b.call.VideoActive {
		return model.VideoFrame{}, 0
	}
	if b.videoCall != b.call.ID || b.videoSeq == 0 {
		b.videoFrame = fakeVideoFrame()
		b.videoSeq++
		b.videoCall = b.call.ID
	}
	return model.VideoFrame{Data: b.videoFrame.Data, Width: b.videoFrame.Width, Height: b.videoFrame.Height}, b.videoSeq
}

func fakeVideoFrame() model.VideoFrame {
	const w, h = 160, 120
	data := make([]byte, w*h*4)
	for y := range h {
		for x := range w {
			i := (y*w + x) * 4
			data[i] = byte(x * 255 / w)
			data[i+1] = byte(y * 255 / h)
			data[i+2] = 128
			data[i+3] = 255
		}
	}
	return model.VideoFrame{Data: data, Width: w, Height: h}
}

// ListAudioDevices returns the sound devices and the selection (a copy).
func (b *Backend) ListAudioDevices(ctx context.Context) (model.AudioDevices, error) {
	if err := ctx.Err(); err != nil {
		return model.AudioDevices{}, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return model.AudioDevices{}, ErrClosed
	}
	d := b.x.audio
	d.Inputs, d.Outputs = slices.Clone(d.Inputs), slices.Clone(d.Outputs)
	return d, nil
}

// SetAudioInput selects an input ("" = system default; unknown IDs are
// ErrNotFound). A call in progress switches too (EventCall).
func (b *Backend) SetAudioInput(id string) error {
	return b.setAudio(id, true)
}

// SetAudioOutput selects an output like SetAudioInput.
func (b *Backend) SetAudioOutput(id string) error {
	return b.setAudio(id, false)
}

func (b *Backend) setAudio(id string, input bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return ErrClosed
	}
	devs := b.x.audio.Outputs
	if input {
		devs = b.x.audio.Inputs
	}
	if id != "" && !slices.ContainsFunc(devs, func(d model.AudioDevice) bool { return d.ID == id }) {
		return fmt.Errorf("fake: unknown audio device %q: %w", id, model.ErrNotFound)
	}
	if input {
		b.x.audio.InputID = id
	} else {
		b.x.audio.OutputID = id
	}
	if b.callBusyLocked() {
		b.call.InputID, b.call.OutputID = b.x.audio.InputID, b.x.audio.OutputID
		b.setCallLocked(b.call.State)
	}
	return nil
}
