package fake

import (
	"errors"
	"fmt"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// Shared screens in a simulated call, by the real backend's rules: the system's
// dialog takes one StatusStep, our screen takes the camera's place and gives it
// back (it is on again a StatusStep later), and a voice call becomes a video call
// only if the peer agrees.

var (
	_ model.CallScreenService      = (*Backend)(nil)
	_ model.CallWholeScreenService = (*Backend)(nil)
)

var errScreenShared = errors.New("fake: the screen is shared instead of the camera")

// screenState is the part of the Backend about our screen (guarded by its mu).
type screenState struct {
	screen       *cameraRun // the user is looking at the system's dialog
	noScreen     bool       // SimulateScreenRefused
	screenErr    error      // SimulateScreenError
	askForScreen bool       // SimulateNoScreenDialog
	cameraAfter  bool       // the camera was on before we shared
}

// SimulateScreenRefused has the user close the system's dialog without picking
// anything, from now on.
func (b *Backend) SimulateScreenRefused(on bool) {
	b.mu.Lock()
	b.noScreen = on
	b.mu.Unlock()
}

// SimulateScreenError has sharing fail with err from now on; nil: no longer.
func (b *Backend) SimulateScreenError(err error) {
	b.mu.Lock()
	b.screenErr = err
	b.mu.Unlock()
}

// SimulateNoScreenDialog makes this a system that asks nobody: SetCallScreen
// answers model.ErrAskForScreen.
func (b *Backend) SimulateNoScreenDialog(on bool) {
	b.mu.Lock()
	b.askForScreen = on
	b.mu.Unlock()
}

// SimulateScreenShare has somebody else in the active call start or stop
// sharing their screen: a CallPerson.ID, or "" in a call between two.
func (b *Backend) SimulateScreenShare(personID string, on bool) {
	if personID != "" {
		b.changePerson(personID, func(p *model.CallPerson) { p.Sharing = on && p.State == model.CallPersonJoined })
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.call.State != model.CallStateActive || b.call.Group != nil || b.call.PeerSharing == on {
		return
	}
	b.call.PeerSharing = on
	b.setCallLocked(b.call.State)
}

// SimulateScreenEnded stops sharing from the system's own controls.
func (b *Backend) SimulateScreenEnded() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.stopScreenLocked()
}

// CanShareScreen implements model.CallWholeScreenService.
func (b *Backend) CanShareScreen() bool { return true }

// SetCallScreen implements model.CallScreenService.
func (b *Backend) SetCallScreen(callID string, on bool) error {
	return b.setCallScreen(callID, on, false)
}

// ShareWholeScreen implements model.CallWholeScreenService.
func (b *Backend) ShareWholeScreen(callID string) error { return b.setCallScreen(callID, true, true) }

func (b *Backend) setCallScreen(callID string, on, agreed bool) error {
	b.mu.Lock()
	switch {
	case b.closed:
		b.mu.Unlock()
		return ErrClosed
	case !b.namedLocked(callID) || b.call.State != model.CallStateActive:
		b.mu.Unlock()
		return errCallOver
	case !on:
		defer b.mu.Unlock()
		b.dropScreenLocked(model.ErrScreenCancelled)
		b.stopScreenLocked()
		return nil
	case b.call.Sharing:
		b.mu.Unlock()
		return nil
	case b.call.Group != nil && !b.call.Video:
		b.mu.Unlock()
		return fmt.Errorf("fake: video in a group voice call: %w", model.ErrUnsupported)
	case b.askForScreen && !agreed:
		b.mu.Unlock()
		return model.ErrAskForScreen
	}
	run := b.screen
	if run == nil {
		run = &cameraRun{done: make(chan struct{})}
		b.screen = run
		b.wg.Add(1)
		go b.pickScreen(run)
	}
	b.mu.Unlock()
	select {
	case <-run.done:
		return run.err
	case <-b.done:
		return ErrClosed
	}
}

// pickScreen is the user in front of the system's dialog.
func (b *Backend) pickScreen(run *cameraRun) {
	defer b.wg.Done()
	select {
	case <-b.done:
		return
	case <-time.After(b.opts.StatusStep):
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.screen != run || b.closed {
		return // stopped, or the call ended
	}
	switch {
	case b.noScreen:
		b.dropScreenLocked(model.ErrScreenCancelled)
	case b.screenErr != nil:
		b.dropScreenLocked(b.screenErr)
	case !b.call.Video && b.noSwitch:
		b.dropScreenLocked(errSwitchDeclined)
	default:
		b.cameraAfter = b.call.CameraOn || b.camera != nil
		b.closeCameraLocked(errCameraOff)
		b.call.Video, b.call.Sharing = true, true
		b.setCallLocked(b.call.State)
		b.dropScreenLocked(nil)
	}
}

// dropScreenLocked ends the running attempt to share, if any, with err. Caller
// holds b.mu.
func (b *Backend) dropScreenLocked(err error) {
	if run := b.screen; run != nil {
		b.screen = nil
		run.err = err
		close(run.done)
	}
}

// stopScreenLocked gives the camera its place back. Caller holds b.mu.
func (b *Backend) stopScreenLocked() {
	if !b.call.Sharing {
		return
	}
	b.call.Sharing = false
	if b.cameraAfter {
		b.cameraAfter = false
		b.wantCameraLocked()
		b.openCameraLocked()
	}
	b.setCallLocked(b.call.State)
}

// screenOverLocked: the call ended. Caller holds b.mu.
func (b *Backend) screenOverLocked() {
	b.dropScreenLocked(errCallOver)
	b.call.Sharing, b.call.PeerSharing = false, false
}

// cameraBehindScreenLocked answers SetCallCamera while the screen has the
// camera's place. Caller holds b.mu.
func (b *Backend) cameraBehindScreenLocked(on bool) (behind bool, err error) {
	if !b.call.Sharing {
		return false, nil
	}
	if on {
		return true, errScreenShared
	}
	b.cameraAfter = false
	return true, nil
}
