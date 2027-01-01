package voip

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	meowcaller "github.com/purpshell/meowcaller"
)

// Our own camera. It opens only because the local user asked for it in this
// very call: by placing a video call, by answering a call that was offered as
// a video call, or with SetCamera. Each of these starts a cameraRun; nothing
// the other side sends does.

const (
	// videoAnswerTimeout is how long the other side has to accept our wish
	// to turn a voice call into a video call.
	videoAnswerTimeout = 30 * time.Second
	// cameraStartTimeout bounds opening the camera, from starting the
	// encoder to the first picture being announced.
	cameraStartTimeout = 10 * time.Second
)

var (
	// ErrVideoDeclined is returned when the other side refuses, or does not
	// answer, our wish to turn a voice call into a video call.
	ErrVideoDeclined = errors.New("voip: the other side did not accept video")
	// ErrCameraOff is returned by a SetCamera(true) that was still running
	// when the camera was turned off again.
	ErrCameraOff = errors.New("voip: the camera was turned off meanwhile")

	// ErrGroupVoice is returned when the camera is turned on in a group voice
	// call: WhatsApp has no way to turn that into a video call.
	ErrGroupVoice = errors.New("voip: a group voice call has no video")

	errAskForVideo  = errors.New("voip: could not ask the other side for video")
	errVoiceByNow   = errors.New("voip: it became a voice call meanwhile")
	errNotAnnounced = errors.New("voip: our video could not be announced once more")
	errNoPicture    = errors.New("no picture from the camera")
	errCameraEnded  = errors.New("the camera stream ended")
)

// Seams (tests replace them): the camera and what we tell the other side.
var (
	openCameraFn  = openCamera
	startVideoFn  = func(c *meowcaller.Call) error { return c.StartVideo() }
	stopVideoFn   = func(c *meowcaller.Call) error { return c.StopVideo() }
	enableVideoFn = func(c *meowcaller.Call) error { return c.SetVideoEnabled(true) }
	sendVideoFn   = func(c *meowcaller.Call, au []byte, d time.Duration) error { return c.SendVideoWithDuration(au, d) }
	callSendingFn = func(c *meowcaller.Call) bool { return c.IsSendingVideo() }
)

// cameraRun is one period in which the local user wants the camera on, from
// asking for it until it is turned off, fails, or the call ends. A single
// goroutine (runCamera) does all its work in order; stop ends it at any point.
type cameraRun struct {
	call *meowcaller.Call
	ctx  context.Context
	stop context.CancelCauseFunc
	// asked: we requested video for it; agreed: the other side said yes
	// (Manager.mu).
	asked, agreed bool
	// opened: a device was chosen for it; next: the run with another device
	// that took its place (Manager.mu).
	opened bool
	next   *cameraRun
	share  *screenShare // its pictures show the screen (screen_control.go)
	// before is the released of the run before this one, which was stopped but
	// may still be closing the device; nil for the first one.
	before <-chan struct{}

	settled   chan struct{} // closed once the outcome is known
	err       error         // the outcome, nil when the camera is on
	isSettled bool          // runCamera only
	released  chan struct{} // closed when no device is open and none will be
}

// settle records the outcome of the run; later ones are ignored.
func (r *cameraRun) settle(err error) {
	if r.isSettled {
		return
	}
	r.isSettled = true
	r.err = err
	close(r.settled)
}

// SetCamera turns the local camera on or off in the call id.
//
// Turning it on returns when the outcome is known: nil once our video goes
// out, else why it does not. In a voice call, which a video call is too once
// both cameras are off, the other side is asked first and the device stays
// closed until they accept. Before the call connects it waits for that.
// Turning it off never waits for a running "on": it ends it, and when it
// returns the device is closed and stays so.
func (m *Manager) SetCamera(id string, on bool) error {
	if m == nil {
		return errors.New("voip is not ready")
	}
	m.mu.Lock()
	call := m.namedLocked(id)
	if call == nil {
		m.mu.Unlock()
		return ErrNoActiveCall
	}
	m.cameraChosen = true
	m.cameraFailed = false
	if behind, err := m.cameraBehindScreenLocked(on); behind {
		m.mu.Unlock()
		return err
	}
	if on {
		run := m.wantCameraLocked(call)
		m.mu.Unlock()
		m.notify()
		return run.outcome()
	}
	run := m.camera
	if run != nil {
		run.stop(ErrCameraOff)
	}
	m.mu.Unlock()
	if run != nil {
		<-run.released
	}
	m.tellCameraOff(call)
	m.notify()
	return nil
}

// wantCameraLocked returns the running cameraRun of call or starts one.
func (m *Manager) wantCameraLocked(call *meowcaller.Call) *cameraRun {
	if m.cameraWantedLocked() {
		return m.camera
	}
	return m.startRunLocked(call, nil)
}

// startRunLocked starts the next cameraRun; the latest one must be stopped.
func (m *Manager) startRunLocked(call *meowcaller.Call, share *screenShare) *cameraRun {
	run := &cameraRun{call: call, share: share, before: m.cameraLast, settled: make(chan struct{}), released: make(chan struct{})}
	run.ctx, run.stop = context.WithCancelCause(context.Background())
	m.camera, m.cameraLast = run, run.released
	m.cameraFailed = false
	go m.runCamera(run)
	return run
}

func (m *Manager) cameraWantedLocked() bool {
	return m.camera != nil && m.camera.ctx.Err() == nil
}

// startCallCamera turns the camera on for a call the user placed or answered
// as a video call, unless they already decided otherwise.
func (m *Manager) startCallCamera(call *meowcaller.Call) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.call == call && m.videoBase && !m.cameraChosen {
		m.wantCameraLocked(call)
	}
}

func (m *Manager) runCamera(run *cameraRun) {
	err := m.cameraSession(run)
	m.mu.Lock()
	current := m.camera == run
	stopped := run.ctx.Err() != nil // turned off, or the call ended
	if stopped {
		err = context.Cause(run.ctx)
		m.cameraFailed = m.cameraFailed || current && run.share == nil && errors.Is(err, errNotAnnounced)
	} else {
		run.stop(err)
		// The other side not wanting video is no fault of the camera.
		m.cameraFailed = current && run.share == nil && !errors.Is(err, ErrVideoDeclined) && !errors.Is(err, errAskForVideo)
	}
	run.asked = false
	if m.cameraLive == run {
		m.cameraLive = nil
	}
	m.mu.Unlock()
	run.settle(err)
	if run.before != nil {
		<-run.before
	}
	close(run.released)
	if !stopped {
		log.Printf("voip: our %s is off: %v", run.what(), err)
	}
	if current {
		if run.share == nil { // else runScreen sees to it
			m.tellCameraOff(run.call)
		}
		m.notifyAsync()
	}
}

// cameraSession waits until our video may start, opens the camera and sends
// its pictures until the run is stopped or something fails. It returns with
// the device closed and never returns nil.
func (m *Manager) cameraSession(run *cameraRun) error {
	call := run.call
	// Never before the call was answered, on either side.
	if err := m.await(run.ctx, func() bool { return m.media == call && m.mediaReady }); err != nil {
		return err
	}
	for {
		if err := m.askForVideo(run); err != nil {
			return err
		}
		if err := m.filmFor(run); !errors.Is(err, errVoiceByNow) {
			return err
		}
		if run.share != nil { // which opens only once
			return ErrVideoDeclined
		}
	}
}

// filmFor is cameraSession once it is a video call.
func (m *Manager) filmFor(run *cameraRun) error {
	if run.before != nil {
		<-run.before
	}
	if err := run.ctx.Err(); err != nil {
		return err
	}
	ctx, cancel := context.WithCancelCause(run.ctx)
	defer cancel(nil)
	starting := time.AfterFunc(cameraStartTimeout, func() { cancel(errNoPicture) })
	defer starting.Stop()
	showOwn, done := m.showOwn(run)
	defer done() // after the camera was closed
	cam, err := m.openVideo(ctx, run)
	if err != nil {
		return err
	}
	defer cam.Close()
	live, logged := false, false
	for {
		select {
		case <-ctx.Done():
			return context.Cause(ctx)
		case au, ok := <-cam.Frames():
			if !ok {
				if err := cam.Err(); err != nil {
					return err
				}
				return errCameraEnded
			}
			if !live {
				if err := m.cameraWorks(ctx, run); err != nil {
					return err
				}
				live = true
				starting.Stop()
			}
			if ctx.Err() != nil {
				return context.Cause(ctx)
			}
			if err := sendVideoFn(run.call, au, run.frameDur()); err != nil && !logged {
				logged = true
				log.Printf("voip: send %s video: %v", run.what(), err)
			}
			showOwn(au)
		}
	}
}

// askForVideo makes sure the call is a video call, asking the other side if
// it is a voice call (by now).
func (m *Manager) askForVideo(run *cameraRun) error {
	// If they are asking us at this moment, our own request is not needed.
	if err := m.await(run.ctx, func() bool { return !m.videoAccepting }); err != nil {
		return err
	}
	ask := false
	err := m.tellPeer(run.ctx, func() error { // after all that they were told before
		m.mu.Lock()
		current, video, group := m.call == run.call, m.video, m.group != nil
		ask = current && !group && !m.videoCallLocked()
		if ask {
			run.asked, run.agreed = true, false
		}
		m.mu.Unlock()
		switch {
		case !current:
			return ErrNoActiveCall
		case group && !video: // nobody would answer
			return ErrGroupVoice
		case !ask:
			return nil
		}
		return startVideoFn(run.call)
	})
	if err != nil {
		return fmt.Errorf("%w: %w", errAskForVideo, err)
	}
	if !ask {
		return nil
	}
	ctx, cancel := context.WithTimeoutCause(run.ctx, videoAnswerTimeout, ErrVideoDeclined)
	defer cancel()
	// What they say or show marks it, or a refusal stops the run.
	voice := false
	err = m.await(ctx, func() bool {
		voice = m.group != nil && !m.video // by now, and nobody would answer
		return run.agreed || m.group != nil
	})
	if err == nil && voice {
		return ErrGroupVoice
	}
	return err
}

// cameraWorks is called with the first encoded picture, so a camera that
// cannot be used is never announced: it tells the other side that our video
// is on and reports it to the user before anything is sent.
func (m *Manager) cameraWorks(ctx context.Context, run *cameraRun) error {
	err := m.tellPeer(ctx, func() error {
		sending := callSendingFn(run.call)
		m.mu.Lock()
		// The library says it after a yes, but that may have been the answer
		// to an older request. Twice does no harm.
		unannounced := run.asked || m.group == nil && !m.announced
		voice := m.group == nil && !m.videoCallLocked()
		m.mu.Unlock()
		if voice { // their camera went off while ours opened
			return errVoiceByNow
		}
		if !sending || unannounced {
			if err := m.announceCamera(run); err != nil {
				return err
			}
		}
		m.tellShare(run)
		return nil
	})
	if err != nil {
		return fmt.Errorf("announce our video: %w", err)
	}
	m.mu.Lock()
	if err := ctx.Err(); err != nil {
		m.mu.Unlock()
		return context.Cause(ctx)
	}
	if run.ctx.Err() != nil {
		m.mu.Unlock()
		return run.ctx.Err()
	}
	upgraded, hist := !m.video, m.history // else whoever said yes did it
	m.video = true
	m.videoHad = true
	m.cameraLive = run
	m.mu.Unlock()
	if vh, ok := hist.(historyVideo); ok && upgraded {
		m.saveVideo(run.call, vh)
	}
	run.settle(nil)
	log.Printf("voip: our %s is on", run.what())
	m.notifyAsync()
	return nil
}

// tellPeer runs send in the order of all announcements about our video. It
// gives up waiting (not sending) when ctx ends, so that a slow network never
// keeps the camera open.
func (m *Manager) tellPeer(ctx context.Context, send func() error) error {
	done := make(chan error, 1)
	go func() {
		m.wireMu.Lock()
		defer m.wireMu.Unlock()
		if err := ctx.Err(); err != nil {
			done <- err
			return
		}
		done <- send()
	}()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return context.Cause(ctx)
	}
}

// announceCamera says that our video is on; m.wireMu is held. It says so again if
// they asked, or ended the video, while it was being sent: then the first one may
// have counted for nothing.
func (m *Manager) announceCamera(run *cameraRun) error {
	for {
		m.mu.Lock()
		gen := m.videoUpgradeGen
		m.mu.Unlock()
		if err := enableVideoFn(run.call); err != nil {
			return err
		}
		m.mu.Lock()
		changed := m.call == run.call && m.videoUpgradeGen != gen
		m.mu.Unlock()
		if !changed {
			m.videoAnnounced(run.call, true)
			return nil
		}
		if err := context.Cause(run.ctx); err != nil {
			return err
		}
	}
}

// tellCameraOn says it once more if our camera is on: accepting their request
// does not tell them so.
func (m *Manager) tellCameraOn(call *meowcaller.Call) {
	m.wireMu.Lock()
	defer m.wireMu.Unlock()
	m.mu.Lock()
	live := m.cameraLive
	m.mu.Unlock()
	if live == nil || live.call != call || live.ctx.Err() != nil {
		return
	}
	if err := m.announceCamera(live); err != nil {
		// The library sends no more of it, and they wait for it since our yes.
		log.Printf("voip: announce our video once more: %v", err)
		live.stop(fmt.Errorf("%w: %w", errNotAnnounced, err))
		if err := stopVideoFn(call); err != nil {
			log.Printf("voip: announce that our video is off: %v", err)
		}
	}
}

// videoAnnounced notes what the other side thinks of our camera; m.wireMu is held.
func (m *Manager) videoAnnounced(call *meowcaller.Call, on bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.call == call {
		m.announced = on
	}
}

// tellCameraOff tells the other side that we send no video, if they were led
// to believe otherwise and the camera is not wanted (again) by then. It says
// "stopped", never "disabled": that ends the video of both sides, and a phone
// turns its own camera off.
func (m *Manager) tellCameraOff(call *meowcaller.Call) {
	go func() {
		m.wireMu.Lock()
		defer m.wireMu.Unlock()
		m.mu.Lock()
		// Before media flows there is nothing to correct yet; OnReady and
		// startAudio come back here.
		skip := m.call != call || m.media != call || !m.mediaReady || m.cameraWantedLocked()
		m.mu.Unlock()
		if skip || callEndedFn(call) {
			return
		}
		defer m.videoAnnounced(call, false)
		if !callSendingFn(call) {
			return
		}
		if err := stopVideoFn(call); err != nil {
			log.Printf("voip: announce that our video is off: %v", err)
		}
	}()
}

// await blocks until ok, which is called with m.mu held, is true.
func (m *Manager) await(ctx context.Context, ok func() bool) error {
	for {
		m.mu.Lock()
		if ctx.Err() != nil {
			m.mu.Unlock()
			return context.Cause(ctx)
		}
		if ok() {
			m.mu.Unlock()
			return nil
		}
		if m.changed == nil {
			m.changed = make(chan struct{})
		}
		changed := m.changed
		m.mu.Unlock()
		select {
		case <-changed:
		case <-ctx.Done():
		}
	}
}

// wakeLocked makes every await look again.
func (m *Manager) wakeLocked() {
	if m.changed != nil {
		close(m.changed)
		m.changed = nil
	}
}
