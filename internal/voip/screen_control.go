package voip

import (
	"context"
	"errors"
	"log"
	"slices"
	"time"

	meowcaller "github.com/purpshell/meowcaller"
	"go.mau.fi/whatsmeow/types"

	"github.com/lugvitc/whats4linux/internal/screencast"
)

// Our own screen. Its picture takes the place of the camera's on the one video
// stream we have, by means of a cameraRun: so it goes out by the same rules,
// and never both at once. Only SetScreen starts it, for the call of that moment,
// and what is shown was picked by the user right then.

var (
	// ErrScreenShared is returned when the camera is turned on while the
	// screen is shown in its place.
	ErrScreenShared = errors.New("voip: the screen is shared instead of the camera")
	// ErrShareStopped is returned by a SetScreen(true) that was still running
	// when sharing was stopped again.
	ErrShareStopped = errors.New("voip: sharing was stopped meanwhile")
)

// Seams (tests replace them).
var (
	chooseScreenFn  = chooseScreen
	announceShareFn = announceShare
)

// announceShare tells the others that our video shows our screen from now on,
// or no longer. change numbers these messages within a call, from 1.
//
// The message (version 2) goes with our plan to stay on the camera's stream:
// a receiver keeps the stream and only shows it larger and unmirrored. Another
// stream belongs to version 3, which the library does not have. Without the
// message the screen would still arrive, as if it were the camera's picture;
// return nil here to have that.
func announceShare(c *meowcaller.Call, on bool, change uint32) error {
	if on {
		return c.StartScreenShare(&change)
	}
	return c.StopScreenShare()
}

// screenSource is what the user picked to show.
type screenSource interface {
	Open(ctx context.Context) (cameraCapture, error)
	Ended() <-chan struct{} // the system takes it back
	Close()
}

type castSource struct{ *screencast.Source }

func (s castSource) Open(ctx context.Context) (cameraCapture, error) {
	c, err := s.Source.Open(ctx)
	if err != nil {
		return nil, err // not a nil Capture in an interface
	}
	return c, nil
}

func chooseScreen(ctx context.Context, agreed bool) (screenSource, error) {
	s, err := screencast.Choose(ctx, agreed)
	if err != nil {
		return nil, err
	}
	return castSource{s}, nil
}

// screenShare is one period in which the user wants to share the screen, from
// asking them what to show until it is stopped, fails, or the call ends.
type screenShare struct {
	call   *meowcaller.Call
	source screenSource // once it was picked
	ctx    context.Context
	stop   context.CancelCauseFunc

	// Guarded by Manager.mu.
	replaced  bool // the camera's place was taken
	announced bool

	settled   chan struct{} // closed once the outcome is known
	err       error         // the outcome, nil when the picture goes out
	isSettled bool          // runScreen only
	released  chan struct{} // closed when nothing is filmed any more
	over      chan struct{} // closed when the others know, too
}

func (s *screenShare) settle(err error) {
	if !s.isSettled {
		s.isSettled = true
		s.err = err
		close(s.settled)
	}
}

// SetScreen starts or stops sharing the screen in the call id.
//
// Starting asks the user what to show and returns once the picture goes out,
// or why it does not: the errors of screencast.Choose, which also explains
// agreed, and those of SetCamera, as a voice call has to become a video call
// first. Stopping never waits for a running start: it ends it, and when it
// returns nothing is filmed. Then the camera is on again if it was before.
func (m *Manager) SetScreen(id string, on, agreed bool) error {
	if m == nil {
		return errors.New("voip is not ready")
	}
	m.mu.Lock()
	call, s := m.namedLocked(id), m.screen
	if call == nil {
		m.mu.Unlock()
		return ErrNoActiveCall
	}
	if !on {
		if s != nil {
			s.stop(ErrShareStopped)
		}
		m.mu.Unlock()
		if s != nil {
			<-s.released
		}
		return nil
	}
	if s == nil || s.ctx.Err() != nil {
		if err := m.canShareLocked(call); err != nil {
			m.mu.Unlock()
			return err
		}
		var before <-chan struct{}
		if s != nil {
			before = s.over
		}
		s = &screenShare{call: call, settled: make(chan struct{}), released: make(chan struct{}), over: make(chan struct{})}
		s.ctx, s.stop = context.WithCancelCause(context.Background())
		m.screen = s
		go m.runScreen(s, agreed, before)
	}
	m.mu.Unlock()
	<-s.settled
	return s.err
}

func (m *Manager) canShareLocked(call *meowcaller.Call) error {
	switch {
	case m.media != call || !m.mediaReady: // not connected
		return ErrNoActiveCall
	case m.group != nil && !m.video:
		return ErrGroupVoice
	}
	return nil
}

// runScreen does all the work of s, after what is left of the share before it.
// That can take as long as the network does: nobody who stops s waits for it.
func (m *Manager) runScreen(s *screenShare, agreed bool, before <-chan struct{}) {
	if before != nil {
		select {
		case <-before:
		case <-s.ctx.Done():
		}
	}
	err := m.shareScreen(s, agreed)
	s.stop(err)
	s.settle(err)
	close(s.released)
	log.Printf("voip: our screen is not shared: %v", err)
	if before != nil {
		<-before // the others hear of each in its order
	}

	m.mu.Lock()
	told := s.announced && m.call == s.call
	if told {
		m.shareChanges++
	}
	change := m.shareChanges
	m.mu.Unlock()
	if told && !callEndedFn(s.call) {
		m.wireMu.Lock()
		if err := announceShareFn(s.call, false, change); err != nil {
			log.Printf("voip: announce that our screen is not shared: %v", err)
		}
		m.wireMu.Unlock()
	}
	m.giveBackCamera(s)
	close(s.over)
	m.notifyAsync()
}

// giveBackCamera leaves our video as it was before s.
func (m *Manager) giveBackCamera(s *screenShare) {
	m.mu.Lock()
	if m.screen == s {
		m.screen = nil
	}
	camera := s.replaced && m.call == s.call && m.cameraReturnsLocked()
	if s.replaced {
		m.cameraAfter = false
	}
	if camera {
		m.wantCameraLocked(s.call)
	}
	m.mu.Unlock()
	if s.replaced && !camera {
		m.tellCameraOff(s.call)
	}
}

// shareScreen has the user pick something and shows it until it is stopped or
// something fails. It never returns nil, and only when nothing is filmed.
func (m *Manager) shareScreen(s *screenShare, agreed bool) error {
	if err := context.Cause(s.ctx); err != nil {
		return err
	}
	src, err := chooseScreenFn(s.ctx, agreed)
	if err != nil {
		return err
	}
	defer src.Close()
	s.source = src
	run := m.takeCameraPlace(s)
	if run == nil {
		return context.Cause(s.ctx)
	}
	settled, ended, stopped := run.settled, src.Ended(), s.ctx.Done()
	for {
		select {
		case <-settled:
			settled = nil
			if run.err == nil {
				s.settle(nil)
			}
		case <-ended:
			ended = nil
			run.stop(screencast.ErrEnded)
		case <-stopped:
			stopped = nil
			run.stop(context.Cause(s.ctx))
		case <-run.released:
			return context.Cause(run.ctx)
		}
	}
}

// takeCameraPlace turns the camera off and starts a cameraRun with the screen
// in its place; nil when s was stopped meanwhile.
func (m *Manager) takeCameraPlace(s *screenShare) *cameraRun {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s.ctx.Err() != nil {
		return nil
	}
	s.replaced = true
	if m.cameraWantedLocked() {
		m.cameraAfter = true
		m.camera.stop(ErrCameraOff)
	}
	return m.startRunLocked(s.call, s)
}

// openVideo starts what the pictures of run come from.
func (m *Manager) openVideo(ctx context.Context, run *cameraRun) (cameraCapture, error) {
	if run.share != nil {
		return run.share.source.Open(ctx)
	}
	return openCameraFn(ctx, m.deviceFor(run))
}

func (r *cameraRun) frameDur() time.Duration {
	if r.share != nil {
		return screencast.FrameDuration
	}
	return cameraFrameDur
}

func (r *cameraRun) what() string {
	if r.share != nil {
		return "shared screen"
	}
	return "camera"
}

// tellShare announces that the pictures of run, if it is one, show our screen.
// m.wireMu is held. The picture arrives without it too, so failing is no reason
// to give up.
func (m *Manager) tellShare(run *cameraRun) {
	if run.share == nil {
		return
	}
	m.mu.Lock()
	m.shareChanges++
	change := m.shareChanges
	run.share.announced = true
	m.mu.Unlock()
	if err := announceShareFn(run.call, true, change); err != nil {
		log.Printf("voip: announce that our screen is shared: %v", err)
	}
}

// cameraBehindScreenLocked answers SetCamera while the screen has the camera's
// place: then the camera can only be kept from coming back afterwards.
func (m *Manager) cameraBehindScreenLocked(on bool) (behind bool, err error) {
	if !on {
		m.cameraAfter = false
	}
	if !m.cameraWantedLocked() || m.camera.share == nil {
		return false, nil
	}
	if on {
		return true, ErrScreenShared
	}
	return true, nil
}

// liveLocked says what our video shows at the moment.
func (m *Manager) liveLocked() (camera, screen bool) {
	if m.cameraLive == nil {
		return false, false
	}
	return m.cameraLive.share == nil, m.cameraLive.share != nil
}

// cameraStartsLocked reports whether the camera will be on in a moment, also
// while the others are still told that the screen in its place is gone.
func (m *Manager) cameraStartsLocked() bool {
	switch {
	case m.cameraLive != nil:
		return false
	case m.cameraWantedLocked():
		return m.camera.share == nil
	}
	return m.cameraReturnsLocked()
}

// cameraReturnsLocked reports whether the camera comes back after the screen. If
// it is a voice call for the others by then, or they refused the screen, they
// are not to be asked for video again.
func (m *Manager) cameraReturnsLocked() bool {
	return m.cameraAfter && m.video && (m.group != nil || m.videoCallLocked())
}

// clearScreenLocked forgets all about shared screens and stops ours. The caller
// waits for it without m.mu.
func (m *Manager) clearScreenLocked() *screenShare {
	s := m.screen
	if s != nil {
		s.stop(ErrNoActiveCall)
	}
	m.screen, m.cameraAfter, m.shareChanges, m.peerShares = nil, false, 0, nil
	return s
}

func (s *screenShare) wait() {
	if s != nil {
		<-s.released
	}
}

// onScreenShare follows who else shares their screen. The library reports our
// own share too.
func (m *Manager) onScreenShare(call *meowcaller.Call, st meowcaller.ScreenShareState) {
	jid := st.Participant.ToNonAD()
	if jid.IsEmpty() || m.isSelf(jid) {
		return
	}
	m.mu.Lock()
	changed := m.call == call && m.peerShares[jid] != st.Active
	switch {
	case !changed:
	case st.Active:
		if m.peerShares == nil {
			m.peerShares = map[types.JID]bool{}
		}
		m.peerShares[jid] = true
	default:
		delete(m.peerShares, jid)
	}
	m.mu.Unlock()
	if changed {
		log.Printf("voip: call %s screen share of somebody else: %v", call.ID(), st.Active)
		m.notify()
	}
}

// markSharesLocked sets Sharing of those who do.
func (m *Manager) markSharesLocked(people []Person) {
	for jid := range m.peerShares {
		if i := personIndex(people, jid.String()); i >= 0 {
			people[i].Sharing = people[i].State == PersonJoined
		}
	}
}

// forgetSharesLocked: whoever left does not share any more, also when they come
// back.
func (m *Manager) forgetSharesLocked(people []Person) {
	for jid := range m.peerShares {
		if i := personIndex(people, jid.String()); i < 0 || people[i].State == PersonLeft {
			delete(m.peerShares, jid)
		}
	}
}

func personIndex(people []Person, jid string) int {
	return slices.IndexFunc(people, func(p Person) bool { return p.JID == jid || p.Phone == jid })
}
