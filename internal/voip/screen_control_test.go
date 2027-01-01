package voip

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	meowcaller "github.com/purpshell/meowcaller"
	"github.com/purpshell/meowcaller/signaling"
	"go.mau.fi/whatsmeow/types"

	"github.com/lugvitc/whats4linux/internal/screencast"
)

// screenTestSeams stands in for the system's dialog and what it leads to.
type screenTestSeams struct {
	*voipTestSeams
	mu      sync.Mutex
	pick    func(ctx context.Context, agreed bool) error // what the user does; nil: picks at once
	asked   []bool                                       // agreed, of every question
	sources []*screenTestSource
	openErr error
	tellErr error
}

type screenTestSource struct {
	s      *screenTestSeams
	ended  chan struct{}
	closed bool
	cam    *voipTestCamera
	opened chan struct{}
}

func (src *screenTestSource) Open(context.Context) (cameraCapture, error) {
	src.s.mu.Lock()
	defer src.s.mu.Unlock()
	if src.s.openErr != nil {
		return nil, src.s.openErr
	}
	src.cam = src.s.newCamera()
	close(src.opened)
	return src.cam, nil
}
func (src *screenTestSource) Ended() <-chan struct{} { return src.ended }
func (src *screenTestSource) Close() {
	src.s.mu.Lock()
	defer src.s.mu.Unlock()
	if src.cam != nil && !src.cam.isClosed() {
		panic("the permission is given back while it is used")
	}
	src.closed = true
}

func screenTestInstall(t *testing.T) *screenTestSeams {
	t.Helper()
	s := &screenTestSeams{voipTestSeams: voipTestInstall(t)}
	pChoose, pTell := chooseScreenFn, announceShareFn
	t.Cleanup(func() {
		chooseScreenFn, announceShareFn = pChoose, pTell
		s.mu.Lock()
		defer s.mu.Unlock()
		for i, src := range s.sources {
			if !src.closed {
				t.Errorf("the permission %d was not given back", i)
			}
		}
		if _, now := s.opens(); now != 0 {
			t.Errorf("%d devices left open", now)
		}
		if s.camerasMax > 1 {
			t.Error("camera and screen at the same time")
		}
	})
	chooseScreenFn = func(ctx context.Context, agreed bool) (screenSource, error) {
		s.mu.Lock()
		s.asked = append(s.asked, agreed)
		pick := s.pick
		s.mu.Unlock()
		if pick != nil {
			if err := pick(ctx, agreed); err != nil {
				return nil, err
			}
		}
		src := &screenTestSource{s: s, ended: make(chan struct{}), opened: make(chan struct{})}
		s.mu.Lock()
		s.sources = append(s.sources, src)
		s.mu.Unlock()
		return src, nil
	}
	announceShareFn = func(_ *meowcaller.Call, on bool, change uint32) error {
		s.mu.Lock()
		err := s.tellErr
		s.mu.Unlock()
		what := "unshare"
		if on {
			what = "share"
		}
		s.voipTestSeams.mu.Lock()
		s.wire = append(s.wire, fmt.Sprintf("%s %d", what, change))
		s.voipTestSeams.mu.Unlock()
		return err
	}
	return s
}

func (s *screenTestSeams) questions() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.asked)
}

// screen waits until source i is filmed.
func (s *screenTestSeams) screen(t *testing.T, i int) *screenTestSource {
	t.Helper()
	voipTestWait(t, "a screen was picked", func() bool { s.mu.Lock(); defer s.mu.Unlock(); return len(s.sources) > i })
	s.mu.Lock()
	src := s.sources[i]
	s.mu.Unlock()
	select {
	case <-src.opened:
	case <-time.After(5 * time.Second):
		t.Fatal("the screen is not filmed")
	}
	return src
}

func (s *screenTestSeams) set(fn func()) { s.mu.Lock(); fn(); s.mu.Unlock() }

func setScreen(m *Manager, on bool) <-chan error {
	done := make(chan error, 1)
	go func() { done <- m.SetScreen("", on, false) }()
	return done
}

// screenTestShared shares the screen in call, whatever comes before.
func screenTestShared(t *testing.T, s *screenTestSeams, m *Manager) *screenTestSource {
	t.Helper()
	s.mu.Lock()
	n := len(s.sources)
	s.mu.Unlock()
	done := setScreen(m, true)
	src := s.screen(t, n)
	src.cam.push("screen")
	wantResult(t, "sharing", done, nil)
	wantShown(t, m, false, true)
	return src
}

func wantShown(t *testing.T, m *Manager, camera, screen bool) {
	t.Helper()
	voipTestWait(t, fmt.Sprintf("camera %v, screen %v", camera, screen), func() bool {
		i := m.Info()
		return i.CameraOn == camera && i.Sharing == screen
	})
	if m.Info().CameraError {
		t.Error("the camera is said to be broken")
	}
}

func (s *screenTestSeams) wantWire(t *testing.T, want ...string) {
	t.Helper()
	voipTestWait(t, fmt.Sprintf("the others are told %v", want), func() bool { return len(s.told()) >= len(want) })
	if got := s.told(); !slices.Equal(got, want) {
		t.Fatalf("the others were told %v, want %v", got, want)
	}
}

func TestShareReplacesCamera(t *testing.T) {
	s := screenTestInstall(t)
	m, _ := cameraTestConnected(t, s.voipTestSeams, true)
	src := screenTestShared(t, s, m)
	if !s.camera(t, 0).isClosed() {
		t.Error("the camera is still open")
	}
	src.cam.push("more")
	voipTestWait(t, "pictures of the screen", func() bool { s.voipTestSeams.mu.Lock(); defer s.voipTestSeams.mu.Unlock(); return len(s.sent) == 3 })
	s.voipTestSeams.mu.Lock()
	if string(s.sent[1]) != "screen" || s.sentDur[1] != screencast.FrameDuration || s.sentDur[0] != cameraFrameDur {
		t.Errorf("sent %q for %v", s.sent, s.sentDur)
	}
	s.voipTestSeams.mu.Unlock()
	s.wantWire(t, "share 1")

	if err := m.SetScreen("", true, false); err != nil || s.questions() != 1 {
		t.Errorf("sharing what is shared: %v, %d questions", err, s.questions())
	}
	if err := m.SetScreen("", false, false); err != nil {
		t.Fatal(err)
	}
	if !src.cam.isClosed() {
		t.Error("the screen is still filmed")
	}
	s.wantWire(t, "share 1", "unshare 2")
	// The camera was on, so it comes on again.
	voipTestWait(t, "the camera opens again", func() bool { n, _ := s.opens(); return n == 3 })
	s.camera(t, 2).push("me")
	wantShown(t, m, true, false)

	// The numbers go on in the same call.
	screenTestShared(t, s, m)
	if err := m.SetScreen("", false, false); err != nil {
		t.Fatal(err)
	}
	s.wantWire(t, "share 1", "unshare 2", "share 3", "unshare 4")
}

func TestShareWithTheCameraOff(t *testing.T) {
	s := screenTestInstall(t)
	m, _ := cameraTestConnected(t, s.voipTestSeams, true)
	if err := m.SetCamera("", false); err != nil {
		t.Fatal(err)
	}
	s.wantWire(t, "disable")
	screenTestShared(t, s, m)
	s.wantWire(t, "disable", "enable", "share 1")
	if err := m.SetScreen("", false, false); err != nil {
		t.Fatal(err)
	}
	s.wantWire(t, "disable", "enable", "share 1", "unshare 2", "disable")
	if n, _ := s.opens(); n != 2 {
		t.Errorf("%d devices were opened", n)
	}
	wantShown(t, m, false, false)
	if err := m.SetScreen("", false, false); err != nil { // nothing to stop
		t.Error(err)
	}
}

// While the user looks at the system's dialog nothing changes, and when they
// close it nothing has.
func TestShareDeclined(t *testing.T) {
	s := screenTestInstall(t)
	m, _ := cameraTestConnected(t, s.voipTestSeams, true)
	answer := make(chan error)
	s.set(func() {
		s.pick = func(ctx context.Context, _ bool) error {
			select {
			case err := <-answer:
				return err
			case <-ctx.Done():
				return context.Cause(ctx)
			}
		}
	})
	for _, want := range []error{screencast.ErrDeclined, screencast.ErrNoPlugin, screencast.ErrAskUser} {
		done := setScreen(m, true)
		n := s.questions()
		voipTestWait(t, "the dialog", func() bool { return s.questions() > n || s.questions() == n && n > 0 })
		wantShown(t, m, true, false)
		answer <- want
		wantResult(t, want.Error(), done, want)
	}
	wantShown(t, m, true, false)
	if got := s.told(); len(got) != 0 {
		t.Errorf("the others were told %v", got)
	}
	if n, now := s.opens(); n != 1 || now != 1 {
		t.Errorf("%d devices opened, %d open", n, now)
	}
	// Once agreed, that is passed on.
	s.set(func() { s.pick = nil })
	done := make(chan error, 1)
	go func() { done <- m.SetScreen("", true, true) }()
	s.screen(t, 0).cam.push("screen")
	wantResult(t, "agreed", done, nil)
	if s.set(func() {}); !slices.Equal(s.asked, []bool{false, false, false, true}) {
		t.Errorf("agreed %v", s.asked)
	}
}

func TestShareStoppedWhileChoosing(t *testing.T) {
	s := screenTestInstall(t)
	m, call := cameraTestConnected(t, s.voipTestSeams, false)
	s.set(func() { s.pick = func(ctx context.Context, _ bool) error { <-ctx.Done(); return context.Cause(ctx) } })
	done := setScreen(m, true)
	voipTestWait(t, "the dialog", func() bool { return s.questions() == 1 })
	if err := m.SetScreen("", false, false); err != nil {
		t.Fatal(err)
	}
	wantResult(t, "stopped", done, ErrShareStopped)

	done = setScreen(m, true)
	voipTestWait(t, "the dialog", func() bool { return s.questions() == 2 })
	m.endCall(call)
	wantResult(t, "the call ended", done, ErrNoActiveCall)
}

func TestSharePickedTooLate(t *testing.T) {
	s := screenTestInstall(t)
	m, _ := cameraTestConnected(t, s.voipTestSeams, true)
	s.set(func() { s.pick = func(ctx context.Context, _ bool) error { <-ctx.Done(); return nil } })
	done := setScreen(m, true)
	voipTestWait(t, "the dialog", func() bool { return s.questions() == 1 })
	if err := m.SetScreen("", false, false); err != nil {
		t.Fatal(err)
	}
	wantResult(t, "stopped", done, ErrShareStopped)
	wantShown(t, m, true, false)
	if n, _ := s.opens(); n != 1 {
		t.Errorf("%d devices opened", n)
	}
}

func TestShareNeedsAConnectedCall(t *testing.T) {
	s := screenTestInstall(t)
	if err := (*Manager)(nil).SetScreen("", true, false); err == nil {
		t.Error("without a manager")
	}
	for _, on := range []bool{true, false} {
		if err := (&Manager{}).SetScreen("", on, false); err != ErrNoActiveCall {
			t.Errorf("without a call: %v", err)
		}
	}
	m, _ := cameraTestCall(t, s.voipTestSeams, "incoming", true)
	if err := m.SetScreen("", true, false); err != ErrNoActiveCall {
		t.Errorf("while it rings: %v", err)
	}
	if err := m.Answer(""); err != nil {
		t.Fatal(err)
	}
	if err := m.SetScreen("", true, false); err != ErrNoActiveCall {
		t.Errorf("before it is connected: %v", err)
	}
	if s.questions() != 0 {
		t.Error("the user was asked in vain")
	}
}

// A voice call becomes a video call first, once the user has picked something.
func TestShareInAVoiceCall(t *testing.T) {
	s := screenTestInstall(t)
	m, call := cameraTestConnected(t, s.voipTestSeams, false)
	done := setScreen(m, true)
	s.wantWire(t, "start")
	if n, _ := s.opens(); n != 0 {
		t.Error("filmed before the other side agreed")
	}
	if err := m.SetCamera("", true); err != ErrScreenShared {
		t.Errorf("camera meanwhile: %v", err)
	}
	m.onVideoState(call, meowcaller.VideoState{Raw: signaling.VideoStateUpgradeAccept})
	s.screen(t, 0).cam.push("screen")
	wantResult(t, "sharing", done, nil)
	s.wantWire(t, "start", "share 1")
	if !m.Info().Video {
		t.Error("still a voice call")
	}
	if err := m.SetScreen("", false, false); err != nil {
		t.Fatal(err)
	}
	s.wantWire(t, "start", "share 1", "unshare 2", "disable")
}

func TestShareDeclinedByTheOtherSide(t *testing.T) {
	s := screenTestInstall(t)
	m, call := cameraTestConnected(t, s.voipTestSeams, false)
	done := setScreen(m, true)
	s.wantWire(t, "start")
	m.onVideoState(call, meowcaller.VideoState{Raw: signaling.VideoStateUpgradeReject})
	wantResult(t, "declined", done, ErrVideoDeclined)
	s.wantWire(t, "start", "stop")
	wantShown(t, m, false, false)
	if n, _ := s.opens(); n != 0 {
		t.Error("the screen was filmed")
	}
}

// The other side makes it a voice call again: they are not asked for video once
// more because our camera was on before.
func TestShareEndsWithTheVideo(t *testing.T) {
	s := screenTestInstall(t)
	m, call := cameraTestConnected(t, s.voipTestSeams, false)
	on := setCamera(m, true)
	s.wantWire(t, "start")
	m.onVideoState(call, meowcaller.VideoState{Raw: signaling.VideoStateUpgradeAccept})
	voipTestWait(t, "camera open", func() bool { n, _ := s.opens(); return n == 1 })
	s.camera(t, 0).push("me")
	wantResult(t, "camera", on, nil)
	screenTestShared(t, s, m)
	m.onVideoState(call, meowcaller.VideoState{Raw: signaling.VideoStateUpgradeCancel})
	s.wantWire(t, "start", "share 1", "unshare 2", "stop")
	wantShown(t, m, false, false)
	if n, _ := s.opens(); n != 2 {
		t.Errorf("%d devices opened", n)
	}
}

func TestShareInAGroupCall(t *testing.T) {
	g := groupTestInstall(t)
	m := groupTestManager()
	call := g.ring(t, m, "1@lid", "connected", "2@lid", "connected")
	if err := m.Answer(""); err != nil {
		t.Fatal(err)
	}
	m.mediaFlows(call)
	if err := m.SetScreen("", true, false); err != ErrGroupVoice {
		t.Errorf("group voice call: %v", err)
	}
}

func TestShareInAGroupVideoCall(t *testing.T) {
	s := screenTestInstall(t)
	m, call := cameraTestConnected(t, s.voipTestSeams, true)
	m.onGroupState(call, groupTestState(1, "1@lid", "connected", "2@lid", "connected"))
	screenTestShared(t, s, m)
	if err := m.SetScreen("", false, false); err != nil {
		t.Fatal(err)
	}
	s.wantWire(t, "share 1", "unshare 2")
}

// Whatever ends it, nothing is left and the camera is as it was.
func TestShareEndsByItself(t *testing.T) {
	for name, tc := range map[string]struct {
		end func(*screenTestSource)
	}{
		"the system takes it back": {func(src *screenTestSource) { close(src.ended) }},
		"the program dies":         {func(src *screenTestSource) { src.cam.fail(errors.New("signal: killed")) }},
		"nothing more comes":       {func(src *screenTestSource) { src.cam.fail(nil) }},
		"both at once":             {func(src *screenTestSource) { src.cam.fail(nil); close(src.ended) }},
	} {
		t.Run(name, func(t *testing.T) {
			s := screenTestInstall(t)
			m, _ := cameraTestConnected(t, s.voipTestSeams, true)
			tc.end(screenTestShared(t, s, m))
			s.wantWire(t, "share 1", "unshare 2")
			voipTestWait(t, "the camera opens again", func() bool { n, _ := s.opens(); return n == 3 })
			s.camera(t, 2).push("me")
			wantShown(t, m, true, false)
			if err := m.SetScreen("", false, false); err != nil {
				t.Error(err)
			}
		})
	}
}

func TestShareEndsBeforeItsFirstPicture(t *testing.T) {
	s := screenTestInstall(t)
	m, _ := cameraTestConnected(t, s.voipTestSeams, false)
	m.mu.Lock()
	m.video = true
	m.mu.Unlock()
	done := setScreen(m, true)
	close(s.screen(t, 0).ended)
	wantResult(t, "ended", done, screencast.ErrEnded)

	s.set(func() { s.openErr = errors.New("no ffmpeg") })
	wantResult(t, "cannot be opened", setScreen(m, true), s.openErr)
	if got := s.told(); len(got) != 0 {
		t.Errorf("the others were told %v", got)
	}
	wantShown(t, m, false, false)
}

func TestShareWithoutPictures(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := screenTestInstall(t)
		m, _ := cameraTestConnected(t, s.voipTestSeams, false)
		m.mu.Lock()
		m.video = true
		m.mu.Unlock()
		start := time.Now()
		if err := m.SetScreen("", true, false); err != errNoPicture || time.Since(start) != cameraStartTimeout {
			t.Fatalf("%v after %v", err, time.Since(start))
		}
		m.SetScreen("", false, false)
	})
}

// The message is a courtesy: without it the picture arrives all the same.
func TestShareCannotBeAnnounced(t *testing.T) {
	s := screenTestInstall(t)
	m, _ := cameraTestConnected(t, s.voipTestSeams, true)
	s.set(func() { s.tellErr = errors.New("offline") })
	screenTestShared(t, s, m)
	if err := m.SetScreen("", false, false); err != nil {
		t.Fatal(err)
	}
	s.wantWire(t, "share 1", "unshare 2")
}

// But when our video cannot be announced, nothing goes out.
func TestShareVideoCannotBeAnnounced(t *testing.T) {
	s := screenTestInstall(t)
	m, _ := cameraTestConnected(t, s.voipTestSeams, false)
	m.mu.Lock()
	m.video = true
	m.mu.Unlock()
	offline := errors.New("offline")
	s.voipTestSeams.mu.Lock()
	s.wireErr["enable"] = offline
	s.voipTestSeams.mu.Unlock()
	done := setScreen(m, true)
	s.screen(t, 0).cam.push("screen")
	wantResult(t, "offline", done, offline)
	s.wantWire(t, "enable")
}

func TestCameraWhileSharing(t *testing.T) {
	s := screenTestInstall(t)
	m, _ := cameraTestConnected(t, s.voipTestSeams, true)
	screenTestShared(t, s, m)
	if err := m.SetCamera("", true); err != ErrScreenShared {
		t.Errorf("on: %v", err)
	}
	if err := m.SetCamera("", false); err != nil {
		t.Errorf("off: %v", err)
	}
	wantShown(t, m, false, true) // that is no reason to stop sharing
	if err := m.SetScreen("", false, false); err != nil {
		t.Fatal(err)
	}
	s.wantWire(t, "share 1", "unshare 2", "disable")
	if n, _ := s.opens(); n != 2 {
		t.Error("the camera came on although it was turned off")
	}
	// Later the camera works as ever.
	done := setCamera(m, true)
	voipTestWait(t, "camera open", func() bool { n, _ := s.opens(); return n == 3 })
	s.camera(t, 2).push("me")
	wantResult(t, "camera", done, nil)
	wantShown(t, m, true, false)
}

// A camera that is still starting when something is picked comes back, too.
func TestShareWhileTheCameraStarts(t *testing.T) {
	s := screenTestInstall(t)
	m, _ := cameraTestConnected(t, s.voipTestSeams, false)
	m.mu.Lock()
	m.video = true
	m.mu.Unlock()
	on := setCamera(m, true)
	voipTestWait(t, "camera open", func() bool { n, _ := s.opens(); return n == 1 })
	screenTestShared(t, s, m)
	wantResult(t, "camera", on, ErrCameraOff)
	if err := m.SetScreen("", false, false); err != nil {
		t.Fatal(err)
	}
	voipTestWait(t, "the camera opens again", func() bool { n, _ := s.opens(); return n == 3 })
}

func TestShareEndsWithTheCall(t *testing.T) {
	s := screenTestInstall(t)
	m, call := cameraTestConnected(t, s.voipTestSeams, true)
	src := screenTestShared(t, s, m)
	m.onScreenShare(call, meowcaller.ScreenShareState{Participant: types.NewJID("1", types.HiddenUserServer), Active: true})
	m.endCall(call)
	if _, now := s.opens(); now != 0 || !src.cam.isClosed() {
		t.Error("the screen is still filmed after the call")
	}
	m.mu.Lock()
	if m.screen != nil || m.cameraAfter || m.shareChanges != 0 || m.peerShares != nil {
		t.Error("the next call would know of it")
	}
	m.mu.Unlock()
	time.Sleep(20 * time.Millisecond)
	s.wantWire(t, "share 1") // there is nobody left to tell
	if n, _ := s.opens(); n != 2 {
		t.Error("the camera came on again")
	}
}

// All of it at once, in any order: nothing hangs, nothing is left open and the
// camera and the screen are never open together (screenTestInstall looks).
func TestShareRace(t *testing.T) {
	s := screenTestInstall(t)
	m, call := cameraTestConnected(t, s.voipTestSeams, true)
	stopPump := make(chan struct{})
	pumped := make(chan struct{})
	go func() {
		defer close(pumped)
		for {
			select {
			case <-stopPump:
				return
			case <-time.After(100 * time.Microsecond):
			}
			s.voipTestSeams.mu.Lock()
			cams := slices.Clone(s.cameras)
			s.voipTestSeams.mu.Unlock()
			select {
			case cams[len(cams)-1].frames <- []byte("x"):
			default:
			}
		}
	}()
	var wg sync.WaitGroup
	for i := range 6 {
		wg.Go(func() {
			for n := range 15 {
				switch (i + n) % 5 {
				case 0:
					_ = m.SetScreen("", true, false)
				case 1:
					_ = m.SetScreen("", false, false)
				case 2:
					_ = m.SetCamera("", n%2 == 0)
				case 3:
					s.mu.Lock()
					if n := len(s.sources); n > 0 {
						if src := s.sources[n-1]; !src.closed {
							select {
							case <-src.ended:
							default:
								close(src.ended)
							}
						}
					}
					s.mu.Unlock()
				case 4:
					_ = m.Info()
				}
			}
		})
	}
	wg.Wait()
	if err := m.SetScreen("", false, false); err != nil {
		t.Error(err)
	}
	m.endCall(call)
	close(stopPump)
	<-pumped
	// Every start was taken back, in this order.
	told := slices.DeleteFunc(s.told(), func(w string) bool { return w == "enable" || w == "disable" })
	for i, w := range told {
		want := fmt.Sprintf("share %d", i+1)
		if i%2 == 1 {
			want = "un" + want
		}
		if w != want {
			t.Fatalf("told %v", told)
		}
	}
}

func TestPeerShares(t *testing.T) {
	s := screenTestInstall(t)
	m, call := cameraTestConnected(t, s.voipTestSeams, true)
	me, peer := types.NewJID("9", types.HiddenUserServer), types.NewJID("1", types.HiddenUserServer)
	m.self = func() []types.JID { return []types.JID{me} }
	say := func(who types.JID, on bool) {
		m.onScreenShare(call, meowcaller.ScreenShareState{Participant: who, Active: on})
	}
	say(me, true)
	say(types.EmptyJID, true)
	m.onScreenShare(&meowcaller.Call{}, meowcaller.ScreenShareState{Participant: peer, Active: true})
	say(peer, false)
	if m.Info().PeerSharing {
		t.Error("nobody shares yet")
	}
	say(types.JID{User: "1", Device: 5, Server: types.HiddenUserServer}, true)
	say(peer, true)
	if i := m.Info(); !i.PeerSharing || i.Sharing {
		t.Errorf("%+v", i)
	}
	say(peer, false)
	if m.Info().PeerSharing {
		t.Error("still shares")
	}
}

func TestPersonShares(t *testing.T) {
	_, m, call := groupTestVideoCall(t, "1@lid", "connected", "2@lid", "connected")
	sharing := func() (out []string) {
		if m.Info().PeerSharing {
			t.Error("a group call says who it is")
		}
		for _, p := range m.Info().Group.People {
			if p.Sharing {
				out = append(out, p.JID)
			}
		}
		return out
	}
	one, two := types.NewJID("1", types.HiddenUserServer), types.NewJID("2", types.HiddenUserServer)
	m.onScreenShare(call, meowcaller.ScreenShareState{Participant: one, Active: true})
	m.onScreenShare(call, meowcaller.ScreenShareState{Participant: two, Active: true})
	m.onScreenShare(call, meowcaller.ScreenShareState{Participant: types.NewJID("7", types.HiddenUserServer), Active: true})
	if got := sharing(); !slices.Equal(got, []string{"1@lid", "2@lid"}) {
		t.Errorf("sharing: %v", got)
	}
	m.onScreenShare(call, meowcaller.ScreenShareState{Participant: two})
	m.onGroupState(call, groupTestState(2, "1@lid", "disconnected", "2@lid", "connected"))
	m.onGroupState(call, groupTestState(3, "1@lid", "connected", "2@lid", "connected"))
	if got := sharing(); len(got) != 0 {
		t.Errorf("after they left and came back: %v", got)
	}
	m.mu.Lock()
	if len(m.peerShares) != 0 {
		t.Errorf("remembers %v", m.peerShares)
	}
	m.mu.Unlock()
}

// The real thing, on a computer without a portal and with a display that does
// not exist.
func TestScreenSource(t *testing.T) {
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "autolaunch:")
	t.Setenv("DISPLAY", "")
	t.Setenv("WAYLAND_DISPLAY", "")
	t.Setenv("XDG_SESSION_TYPE", "")
	if src, err := chooseScreen(context.Background(), true); !errors.Is(err, screencast.ErrUnsupported) || src != nil {
		t.Fatalf("%v, %v", src, err)
	}
	t.Setenv("DISPLAY", ":98765")
	src, err := chooseScreen(context.Background(), true)
	if err != nil {
		t.Skip(err)
	}
	defer src.Close()
	c, err := src.Open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for range c.Frames() {
		t.Error("a picture of nothing")
	}
	if c.Close() == nil {
		t.Error("nothing to report")
	}
	t.Setenv("PATH", t.TempDir())
	if c, err := src.Open(context.Background()); err == nil || c != nil {
		t.Errorf("%v, %v", c, err)
	}
}
