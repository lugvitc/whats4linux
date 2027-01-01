package fake

import (
	"errors"
	"fmt"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// Both cameras of a simulated call. Ours follows the real backend's rules:
// a video call the user placed or answered opens it by itself once the call
// is active, SetCallCamera opens it at any other time, opening takes one
// StatusStep, off wins over an on that is still opening, and a voice call
// becomes a video call only if the peer agrees.

// Outcomes of a camera that did not open.
var (
	errCallOver       = fmt.Errorf("fake: no such call any more: %w", model.ErrNotAllowed)
	errSwitchDeclined = fmt.Errorf("fake: the peer declined the switch to video: %w", model.ErrNotAllowed)
	errCameraOff      = errors.New("fake: the camera was turned off meanwhile")
	errNoCamera       = errors.New("fake: no camera")
)

// Size and rate of the peer's frames unless SimulatePeerCamera changes
// them: a still picture.
const fakeVideoW, fakeVideoH = 160, 120

// fakeVideoCycle is how many different frames a moving picture has.
const fakeVideoCycle = 8

// videoState is the camera part of the Backend (guarded by its mu).
type videoState struct {
	cameras    cameraChoice
	own        ownPicture
	camera     *cameraRun // our camera is opening, or will once the call is active
	noCamera   bool       // SimulateCameraFailure
	noSwitch   bool       // SimulateSwitchDeclined
	noDecoder  bool       // SimulateVideoFailure
	peerW      int        // SimulatePeerCamera
	peerH      int
	peerFPS    int
	videoStart time.Time        // when the call became active
	videoFrame model.VideoFrame // the peer's newest frame
	videoSeq   uint64           // its number
	videoLast  int64            // the tick it was made for
}

// cameraRun is one attempt to open our camera; err is set when done closes.
type cameraRun struct {
	done    chan struct{}
	err     error
	opening bool
}

// SimulateCameraFailure makes our camera fail to open from now on.
func (b *Backend) SimulateCameraFailure(on bool) {
	b.mu.Lock()
	b.noCamera = on
	b.mu.Unlock()
}

// SimulateSwitchDeclined makes the peer refuse to switch a voice call to
// video from now on.
func (b *Backend) SimulateSwitchDeclined(on bool) {
	b.mu.Lock()
	b.noSwitch = on
	b.mu.Unlock()
}

// SimulateVideoFailure makes the peer's video impossible to show (as
// without FFmpeg), now and in later calls; false lets pictures through
// again.
func (b *Backend) SimulateVideoFailure(on bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.noDecoder = on
	if b.call.State == model.CallStateActive && b.call.VideoActive {
		b.showPeerVideoLocked()
		b.setCallLocked(b.call.State)
	}
}

// SimulatePeerCamera sets the size of the peer's frames and how many a
// second it sends (0: one still picture).
func (b *Backend) SimulatePeerCamera(w, h, fps int) {
	b.mu.Lock()
	b.peerW, b.peerH, b.peerFPS = max(w, 1), max(h, 1), max(fps, 0)
	b.mu.Unlock()
}

// SimulatePeerVideo turns the peer's camera on or off in the active call;
// on switches a voice call to video. Ours stays as it is.
func (b *Backend) SimulatePeerVideo(on bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.call.State != model.CallStateActive || b.call.VideoActive == on {
		return
	}
	b.call.Video = b.call.Video || on
	b.call.VideoActive = on
	b.showPeerVideoLocked()
	b.setCallLocked(b.call.State)
}

// showPeerVideoLocked starts a new picture of the peer, or says that it
// cannot be shown. Caller holds b.mu.
func (b *Backend) showPeerVideoLocked() {
	b.call.VideoError = b.call.VideoActive && b.noDecoder
	if b.call.VideoActive && !b.noDecoder {
		b.nextFrameLocked()
	}
}

// SetCallCamera turns our camera on or off in the call id (EventCall).
// On returns once the camera is on (nil) or is known not to be: the peer
// declined or the call ended (model.ErrNotAllowed), it was turned off
// meanwhile, or it does not work (Call.CameraError). Off returns at once.
func (b *Backend) SetCallCamera(id string, on bool) error {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return ErrClosed
	}
	if !b.namedLocked(id) {
		b.mu.Unlock()
		return errCallOver
	}
	if behind, err := b.cameraBehindScreenLocked(on); behind {
		b.mu.Unlock()
		return err
	}
	if !on {
		defer b.mu.Unlock()
		if b.closeCameraLocked(errCameraOff) {
			b.setCallLocked(b.call.State)
		}
		return nil
	}
	if b.call.CameraOn {
		b.mu.Unlock()
		return nil
	}
	if b.call.Group != nil && !b.call.Video {
		b.mu.Unlock()
		return fmt.Errorf("fake: video in a group voice call: %w", model.ErrUnsupported)
	}
	run := b.wantCameraLocked()
	if b.call.CameraError || !b.call.CameraStarting {
		b.call.CameraError = false
		b.setCallLocked(b.call.State)
	}
	if b.call.State == model.CallStateActive {
		b.openCameraLocked()
	}
	b.mu.Unlock()
	select {
	case <-run.done:
		return run.err
	case <-b.done:
		return ErrClosed
	}
}

// wantCameraLocked is the running attempt to open our camera, a new one
// if there is none. Caller holds b.mu.
func (b *Backend) wantCameraLocked() *cameraRun {
	if b.camera == nil {
		b.camera = &cameraRun{done: make(chan struct{})}
	}
	return b.camera
}

// openCameraLocked opens our camera for the pending attempt, if any: the
// outcome arrives one StatusStep later. Caller holds b.mu; the call is
// active.
func (b *Backend) openCameraLocked() {
	run := b.camera
	if run == nil || run.opening {
		return
	}
	run.opening = true
	b.wg.Add(1)
	go func() {
		defer b.wg.Done()
		select {
		case <-b.done:
			return
		case <-time.After(b.opts.StatusStep):
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.camera != run || b.closed {
			return // turned off, or the call ended
		}
		switch {
		case !b.call.Video && b.noSwitch:
			run.err = errSwitchDeclined
		case b.noCamera:
			run.err = errNoCamera
			b.call.CameraError = true
		default:
			b.call.Video, b.call.CameraOn = true, true
		}
		b.camera = nil
		b.setCallLocked(b.call.State)
		close(run.done)
	}()
}

// closeCameraLocked turns our camera off and ends a running attempt with
// err; it reports whether the call changed. Caller holds b.mu.
func (b *Backend) closeCameraLocked(err error) bool {
	if run := b.camera; run != nil {
		b.camera = nil
		run.err = err
		close(run.done)
	}
	changed := b.call.CameraOn || b.call.CameraError || b.call.CameraStarting
	b.call.CameraOn, b.call.CameraError, b.call.CameraStarting = false, false, false
	return changed
}

// CallVideo returns the peer's newest synthetic frame, so the UI can be
// exercised without a real peer. The last one stays while the peer's
// camera is off, as with the real backend.
func (b *Backend) CallVideo() (model.VideoFrame, uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.call.State != model.CallStateActive || b.videoSeq == 0 {
		return model.VideoFrame{}, 0
	}
	if b.peerFPS > 0 && b.call.VideoActive && !b.call.VideoError {
		if tick := int64(time.Since(b.videoStart) * time.Duration(b.peerFPS) / time.Second); tick > b.videoLast {
			b.videoLast = tick
			b.nextFrameLocked()
		}
	}
	return b.videoFrame, b.videoSeq
}

// nextFrameLocked makes the peer's next frame. Caller holds b.mu.
func (b *Backend) nextFrameLocked() {
	w, h := b.peerW, b.peerH
	if w == 0 || h == 0 {
		w, h = fakeVideoW, fakeVideoH
	}
	b.videoSeq++
	b.videoFrame = fakeVideoFrame(w, h, int(b.videoSeq%fakeVideoCycle))
}

// fakeVideoFrame is a colour gradient with a bar that moves with step. A
// new slice every time: a frame that was handed out never changes.
func fakeVideoFrame(w, h, step int) model.VideoFrame {
	data := make([]byte, w*h*4)
	bar := h * step / fakeVideoCycle
	thick := max(h/40, 1)
	for y := range h {
		for x := range w {
			i := (y*w + x) * 4
			data[i] = byte(x * 255 / w)
			data[i+1] = byte(y * 255 / h)
			data[i+2] = 128
			if y >= bar && y < bar+thick {
				data[i], data[i+1], data[i+2] = 255, 255, 255
			}
			data[i+3] = 255
		}
	}
	return model.VideoFrame{Data: data, Width: w, Height: h}
}
