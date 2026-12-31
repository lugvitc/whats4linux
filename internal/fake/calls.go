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
	prev := b.call.State
	b.call.State = st
	switch {
	case st == model.CallStateActive && prev != st:
		b.videoStart = time.Now()
		if b.call.Group != nil {
			b.peopleJoinLocked()
		} else {
			b.showPeerVideoLocked()
		}
		b.openCameraLocked()
	case st == model.CallStateEnded:
		b.call.VideoActive, b.call.VideoError = false, false
		b.closeCameraLocked(errCallOver)
		b.screenOverLocked()
	}
	b.call.CameraStarting = b.camera != nil
	b.call.Second = nil
	if len(b.callers) > 0 && b.callBusyLocked() {
		s := b.callers[0].SecondCall
		b.call.Second = &s
	}
	cp := b.call
	b.emitLocked(model.Event{Type: model.EventCall, Call: &cp})
	if st == model.CallStateEnded && len(b.callers) > 0 {
		b.ringNextLocked()
	}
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
				if b.call.Group != nil {
					g := *b.call.Group // others have the old one
					g.Open = g.VoiceChat
					b.call.Group = &g
				}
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
// StatusStep apart). Group JIDs are ErrUnsupported (PlaceGroupCall); another call in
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
	if video {
		b.wantCameraLocked() // opens once the call is active
	}
	b.setCallLocked(model.CallStateCalling)
	b.walkCallLocked(b.call.ID, model.CallStateRinging, model.CallStateActive)
	return nil
}

// newCallLocked starts a call record with peer. Caller holds b.mu.
func (b *Backend) newCallLocked(peer, dir string, video bool) {
	b.nextCall++
	b.videoSeq, b.videoLast, b.videoFrame = 0, 0, model.VideoFrame{}
	b.group.pictures = 0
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

// namedLocked reports whether id is the call in progress, or "" and there is
// one. Caller holds b.mu.
func (b *Backend) namedLocked(id string) bool {
	return b.callBusyLocked() && (id == "" || id == b.call.ID)
}

// ringingLocked checks for a connection (netLocked: closed, not logged in or
// offline) and that the call id rings, or waits: then it returns the index of
// who calls, else -1. Caller holds b.mu.
func (b *Backend) ringingLocked(id string) (waits int, err error) {
	if err := b.netLocked(); err != nil {
		return -1, err
	}
	if i := slices.IndexFunc(b.callers, func(c caller) bool { return c.ID == id }); i >= 0 {
		return i, nil
	}
	if !b.namedLocked(id) || b.call.Direction != model.CallIncoming || b.call.State != model.CallStateRinging {
		return -1, fmt.Errorf("fake: that call does not ring: %w", model.ErrNotAllowed)
	}
	return -1, nil
}

// AnswerCall accepts the call id, which rings or waits: connecting, then active.
// For one that waits the current call ends, unless it is a call between two that
// only rings: then it waits in turn.
func (b *Backend) AnswerCall(id string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	waits, err := b.ringingLocked(id)
	if err != nil {
		return err
	}
	if waits >= 0 {
		b.takePlaceLocked(waits)
	}
	if b.call.Video {
		b.wantCameraLocked() // opens once the call is active
	}
	b.setCallLocked(model.CallStateConnecting)
	b.walkCallLocked(b.call.ID, model.CallStateActive)
	return nil
}

// RejectCall declines the call id, which rings or waits: ended, then idle.
func (b *Backend) RejectCall(id string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	waits, err := b.ringingLocked(id)
	if err != nil {
		return err
	}
	if waits >= 0 {
		b.takeCallerLocked(waits)
		b.setCallLocked(b.call.State)
		return nil
	}
	b.setCallLocked(model.CallStateEnded)
	b.walkCallLocked(b.call.ID, model.CallStateIdle)
	return nil
}

// HangUp ends the call id: ended, then idle ("" without one: no-op).
func (b *Backend) HangUp(id string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return ErrClosed
	}
	if !b.namedLocked(id) {
		if id == "" {
			return nil
		}
		return errCallOver
	}
	b.leaveVoiceChatLocked()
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

// SetCallMuted mutes or unmutes the microphone of the call id (EventCall).
func (b *Backend) SetCallMuted(id string, muted bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return ErrClosed
	}
	if !b.namedLocked(id) {
		return errCallOver
	}
	if b.call.Muted == muted {
		return nil
	}
	b.call.Muted = muted
	b.setCallLocked(b.call.State)
	return nil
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
	d.InputID, d.OutputID = b.usedDevicesLocked()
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
		b.devicePickedLocked(input)
		b.setCallLocked(b.call.State)
	}
	return nil
}
