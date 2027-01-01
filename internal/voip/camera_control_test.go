package voip

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	meowcaller "github.com/purpshell/meowcaller"
	"github.com/purpshell/meowcaller/signaling"
)

func (s *voipTestSeams) camera(t *testing.T, i int) *voipTestCamera {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.cameras) <= i {
		t.Fatalf("%d cameras opened, want more than %d", len(s.cameras), i)
	}
	return s.cameras[i]
}

func (s *voipTestSeams) opens() (opened, now int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.cameras), s.camerasNow
}

func (s *voipTestSeams) told() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.wire)
}

// cameraTestCall adopts an incoming or outgoing call, offered as video or not.
func cameraTestCall(t *testing.T, s *voipTestSeams, direction string, video bool) (*Manager, *meowcaller.Call) {
	t.Helper()
	s.mu.Lock()
	s.video, s.sending = video, video // as the library starts out
	s.mu.Unlock()
	m := &Manager{}
	call := &meowcaller.Call{}
	if err := m.adopt(call, direction, "peer@s.whatsapp.net"); err != nil {
		t.Fatal(err)
	}
	voipTestEnd(t, m, call)
	return m, call
}

// cameraTestConnected is a call that was answered and carries media. A
// video call has its first camera picture out.
func cameraTestConnected(t *testing.T, s *voipTestSeams, video bool) (*Manager, *meowcaller.Call) {
	t.Helper()
	m, call := cameraTestCall(t, s, "incoming", video)
	if err := m.Answer(""); err != nil {
		t.Fatal(err)
	}
	m.mediaFlows(call)
	if video {
		voipTestWait(t, "camera open", func() bool { n, _ := s.opens(); return n == 1 })
		s.camera(t, 0).push("first")
		voipTestWait(t, "camera on", func() bool { return m.Info().CameraOn })
	}
	return m, call
}

// voipTestTheirVideo makes it a video call in which only the other side is seen.
func voipTestTheirVideo(m *Manager) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.video, m.videoActive, m.peerCamera = true, true, true
}

// setCamera runs SetCamera in the background.
func setCamera(m *Manager, on bool) <-chan error {
	done := make(chan error, 1)
	go func() { done <- m.SetCamera("", on) }()
	return done
}

func wantResult(t *testing.T, what string, done <-chan error, want error) {
	t.Helper()
	select {
	case err := <-done:
		if !errors.Is(err, want) {
			t.Fatalf("%s: %v, want %v", what, err, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("%s did not return", what)
	}
}

func wantCamera(t *testing.T, m *Manager, on, failed bool) {
	t.Helper()
	if i := m.Info(); i.CameraOn != on || i.CameraError != failed {
		t.Fatalf("camera on %v error %v, want %v %v", i.CameraOn, i.CameraError, on, failed)
	}
}

// Nothing the other side sends may open our camera in a voice call, whatever
// the stage and the order. The library even counts our video as being sent
// after an acceptance nobody asked for.
func TestPeerCannotOpenCamera(t *testing.T) {
	prev := acceptVideoFn
	t.Cleanup(func() { acceptVideoFn = prev })
	acceptVideoFn = func(*meowcaller.Call) error { return nil }
	states := []int{signaling.VideoStateDisabled, signaling.VideoStateEnabled, 2, signaling.VideoStateUpgradeRequest,
		signaling.VideoStateUpgradeAccept, signaling.VideoStateUpgradeReject, signaling.VideoStateStopped, 7,
		signaling.VideoStateUpgradeCancel, signaling.VideoStateUpgradeRequestV2}
	for _, direction := range []string{"incoming", "outgoing"} {
		for _, first := range states {
			for _, second := range states {
				for stage := range 3 {
					synctest.Test(t, func(t *testing.T) {
						s := voipTestInstall(t)
						m, call := cameraTestCall(t, s, direction, false)
						send := func(at int) {
							if at != stage {
								return
							}
							for _, st := range []int{first, second} {
								if st == signaling.VideoStateUpgradeAccept {
									s.mu.Lock()
									s.sending = true
									s.mu.Unlock()
								}
								m.onVideoState(call, meowcaller.VideoState{Raw: st, Active: st == 1, Upgrade: st == 3 || st == 11})
								synctest.Wait()
							}
						}
						send(0) // ringing
						m.startCallCamera(call)
						m.startAudio(call, false)
						send(1) // answered
						m.mediaFlows(call)
						send(2) // talking
						time.Sleep(time.Minute)
						synctest.Wait()
						opened, _ := s.opens()
						i := m.Info()
						if opened != 0 || i.CameraOn || i.CameraError || callSendingFn(call) {
							t.Errorf("%s, states %d %d at stage %d: opened %d, sending %v, %+v", direction, first, second, stage, opened, callSendingFn(call), i)
						}
						m.endCall(call)
						synctest.Wait()
					})
				}
			}
		}
	}
}

func TestPeerUpgradeIsReceiveOnly(t *testing.T) {
	prev := acceptVideoFn
	t.Cleanup(func() { acceptVideoFn = prev })
	accepted := 0
	acceptVideoFn = func(*meowcaller.Call) error { accepted++; return nil }
	synctest.Test(t, func(t *testing.T) {
		s := voipTestInstall(t)
		m, call := cameraTestConnected(t, s, false)
		m.onVideoState(call, meowcaller.VideoState{Raw: signaling.VideoStateUpgradeRequestV2, Upgrade: true})
		synctest.Wait()
		m.onVideoState(call, meowcaller.VideoState{Raw: signaling.VideoStateEnabled, Active: true})
		synctest.Wait()
		if i := m.Info(); accepted != 1 || !i.Video || !i.VideoActive || i.CameraOn || i.CameraError {
			t.Fatalf("accepted %d, %+v", accepted, i)
		}
		if told := s.told(); len(told) != 0 {
			t.Fatalf("the peer was told %v about our video", told)
		}
		// The button now turns our camera on without asking again.
		on := setCamera(m, true)
		synctest.Wait()
		s.camera(t, 0).push("a")
		wantResult(t, "camera on", on, nil)
		if told := s.told(); !slices.Equal(told, []string{"enable"}) {
			t.Fatalf("told %v", told)
		}
		m.endCall(call)
		synctest.Wait()
	})
}

func TestVideoCallOpensCameraOnceConnected(t *testing.T) {
	for _, direction := range []string{"incoming", "outgoing"} {
		synctest.Test(t, func(t *testing.T) {
			s := voipTestInstall(t)
			m, call := cameraTestCall(t, s, direction, true)
			var sentWhenOn atomic.Int64
			sentWhenOn.Store(-1)
			m.SetOnChange(func(i Info) {
				if i.CameraOn {
					s.mu.Lock()
					sentWhenOn.CompareAndSwap(-1, int64(len(s.sent)))
					s.mu.Unlock()
				}
			})
			if direction == "incoming" {
				time.Sleep(time.Minute)
				synctest.Wait()
				if n, _ := s.opens(); n != 0 {
					t.Fatal("camera open while ringing")
				}
				if err := m.Answer(""); err != nil {
					t.Fatal(err)
				}
			} else { // as place does
				m.startCallCamera(call)
				m.startAudio(call, true)
			}
			time.Sleep(30 * time.Second) // less than connectMax
			synctest.Wait()
			if n, _ := s.opens(); n != 0 {
				t.Fatal("camera open before the call connected")
			}
			m.mediaFlows(call)
			synctest.Wait()
			cam := s.camera(t, 0)
			wantCamera(t, m, false, false) // no picture yet
			cam.push("frame-1")
			cam.push("frame-2")
			synctest.Wait()
			wantCamera(t, m, true, false)
			s.mu.Lock()
			if len(s.sent) != 2 || string(s.sent[0]) != "frame-1" || string(s.sent[1]) != "frame-2" || s.sentDur[0] != cameraFrameDur {
				t.Fatalf("sent %q %v", s.sent, s.sentDur)
			}
			s.mu.Unlock()
			// The offer already announced our video.
			if told := s.told(); len(told) != 0 {
				t.Fatalf("told %v", told)
			}
			m.endCall(call)
			if _, now := s.opens(); now != 0 {
				t.Fatal("camera still open after the call ended")
			}
			synctest.Wait()
		})
	}
}

// The user is shown that the camera is on before the first picture goes out.
func TestCameraReportedBeforeFirstPicture(t *testing.T) {
	s := voipTestInstall(t)
	m, call := cameraTestCall(t, s, "outgoing", true)
	on := make(chan struct{})
	m.SetOnChange(func(i Info) {
		if i.CameraOn {
			select {
			case <-on:
			default:
				close(on)
			}
		}
	})
	prev := sendVideoFn
	var early atomic.Bool
	sendVideoFn = func(c *meowcaller.Call, au []byte, d time.Duration) error {
		if !m.Info().CameraOn {
			early.Store(true)
		}
		return prev(c, au, d)
	}
	t.Cleanup(func() { sendVideoFn = prev })
	m.startCallCamera(call)
	m.startAudio(call, true)
	m.mediaFlows(call)
	voipTestWait(t, "camera open", func() bool { n, _ := s.opens(); return n == 1 })
	s.camera(t, 0).push("a")
	<-on
	voipTestWait(t, "picture sent", func() bool { s.mu.Lock(); defer s.mu.Unlock(); return len(s.sent) == 1 })
	if early.Load() {
		t.Fatal("picture sent while Info said the camera is off")
	}
	m.endCall(call)
}

// "Off" before media flows cancels the start that a video call has pending.
func TestCameraOffBeforeConnected(t *testing.T) {
	for _, when := range []string{"ringing", "answered", "placed"} {
		synctest.Test(t, func(t *testing.T) {
			s := voipTestInstall(t)
			direction := "incoming"
			if when == "placed" {
				direction = "outgoing"
			}
			m, call := cameraTestCall(t, s, direction, true)
			off := func() {
				if err := m.SetCamera("", false); err != nil {
					t.Fatal(err)
				}
			}
			switch when {
			case "ringing":
				off()
				if err := m.Answer(""); err != nil {
					t.Fatal(err)
				}
			case "answered":
				if err := m.Answer(""); err != nil {
					t.Fatal(err)
				}
				off()
			case "placed":
				m.startCallCamera(call)
				m.startAudio(call, true)
				off()
			}
			synctest.Wait()
			if told := s.told(); len(told) != 0 {
				t.Fatalf("%s: told %v before the call connected", when, told)
			}
			m.mediaFlows(call)
			time.Sleep(time.Minute)
			synctest.Wait()
			if n, _ := s.opens(); n != 0 {
				t.Fatalf("%s: camera opened after it was turned off", when)
			}
			wantCamera(t, m, false, false)
			// The offer promised video: the peer learns that none comes.
			if told := s.told(); !slices.Equal(told, []string{"stop"}) {
				t.Fatalf("%s: told %v", when, told)
			}
			// Turning it on later works.
			on := setCamera(m, true)
			synctest.Wait()
			s.camera(t, 0).push("a")
			wantResult(t, "on", on, nil)
			m.endCall(call)
			synctest.Wait()
		})
	}
}

// In a voice call the peer is asked first; the device stays closed until
// they accept.
func TestCameraInVoiceCallAsksFirst(t *testing.T) {
	for name, answer := range map[string]meowcaller.VideoState{
		"accept": {Raw: signaling.VideoStateUpgradeAccept},
		"video":  {Raw: signaling.VideoStateEnabled, Active: true},
	} {
		want := []string{"start", "enable"}
		synctest.Test(t, func(t *testing.T) {
			s := voipTestInstall(t)
			m, call := cameraTestConnected(t, s, false)
			h := &videoHistoryStub{}
			m.SetHistory(h)
			on := setCamera(m, true)
			time.Sleep(videoAnswerTimeout - time.Second)
			synctest.Wait()
			if n, _ := s.opens(); n != 0 || !slices.Equal(s.told(), []string{"start"}) {
				t.Fatalf("%s: %d cameras, told %v", name, n, s.told())
			}
			if i := m.Info(); i.Video || i.CameraOn || i.CameraError {
				t.Fatalf("%s: while asking %+v", name, i)
			}
			m.onVideoState(call, answer)
			synctest.Wait()
			s.camera(t, 0).push("a")
			wantResult(t, "on", on, nil)
			synctest.Wait()
			if i := m.Info(); !i.Video || i.VideoActive != answer.Active || !i.CameraOn {
				t.Fatalf("%s: %+v", name, i)
			}
			if told := s.told(); !slices.Equal(told, want) {
				t.Fatalf("%s: told %v", name, told)
			}
			if v := h.videoStates(); !slices.Equal(v, []bool{true}) {
				t.Fatalf("%s: history %v", name, v)
			}
			// Off keeps it a video call, with their video.
			if err := m.SetCamera("", false); err != nil {
				t.Fatal(err)
			}
			synctest.Wait()
			if i := m.Info(); !i.Video || i.CameraOn || i.CameraError {
				t.Fatalf("%s: after off %+v", name, i)
			}
			if told := s.told(); !slices.Equal(told, append(want, "stop")) {
				t.Fatalf("%s: told %v", name, told)
			}
			m.endCall(call)
			synctest.Wait()
		})
	}
}

func TestPeerDeclinesVideo(t *testing.T) {
	for name, tc := range map[string]struct {
		answer *meowcaller.VideoState
		told   []string
	}{
		"rejects": {&meowcaller.VideoState{Raw: signaling.VideoStateUpgradeReject}, []string{"start"}},
		"cancels": {&meowcaller.VideoState{Raw: signaling.VideoStateUpgradeCancel}, []string{"start"}},
		"ignores": {nil, []string{"start", "stop"}},
	} {
		synctest.Test(t, func(t *testing.T) {
			s := voipTestInstall(t)
			m, call := cameraTestConnected(t, s, false)
			on := setCamera(m, true)
			synctest.Wait()
			began := time.Now()
			if tc.answer != nil {
				s.mu.Lock()
				s.sending = false // the library takes the request back itself
				s.mu.Unlock()
				m.onVideoState(call, *tc.answer)
			}
			if err := <-on; !errors.Is(err, ErrVideoDeclined) {
				t.Fatalf("%s: %v", name, err)
			}
			if d := time.Since(began); d > videoAnswerTimeout {
				t.Fatalf("%s: returned after %v", name, d)
			}
			synctest.Wait()
			if i := m.Info(); i.Video || i.CameraOn || i.CameraError {
				t.Fatalf("%s: %+v", name, i)
			}
			if n, _ := s.opens(); n != 0 || !slices.Equal(s.told(), tc.told) {
				t.Fatalf("%s: %d cameras, told %v", name, n, s.told())
			}
			// An acceptance that comes too late opens nothing either.
			s.mu.Lock()
			s.sending = true
			s.mu.Unlock()
			m.onVideoState(call, meowcaller.VideoState{Raw: signaling.VideoStateUpgradeAccept})
			time.Sleep(time.Minute)
			synctest.Wait()
			if n, _ := s.opens(); n != 0 || callSendingFn(call) {
				t.Fatalf("%s: late acceptance opened %d cameras, sending %v", name, n, callSendingFn(call))
			}
			// The user may ask again.
			on = setCamera(m, true)
			synctest.Wait()
			m.onVideoState(call, meowcaller.VideoState{Raw: signaling.VideoStateUpgradeAccept})
			synctest.Wait()
			s.camera(t, 0).push("a")
			wantResult(t, "second try", on, nil)
			m.endCall(call)
			synctest.Wait()
		})
	}
}

func TestAskForVideoFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := voipTestInstall(t)
		m, call := cameraTestConnected(t, s, false)
		lost := errors.New("not connected")
		s.wireErr["start"] = lost
		if err := m.SetCamera("", true); !errors.Is(err, lost) || errors.Is(err, ErrVideoDeclined) {
			t.Fatalf("on: %v", err)
		}
		wantCamera(t, m, false, false)
		if n, _ := s.opens(); n != 0 {
			t.Fatal("camera opened")
		}
		m.endCall(call)
		synctest.Wait()
	})
}

// Both sides ask at the same moment: each accepts the other's request, and
// ours, never answered, is replaced by announcing our video.
func TestBothSidesAskForVideo(t *testing.T) {
	prev := acceptVideoFn
	t.Cleanup(func() { acceptVideoFn = prev })
	acceptVideoFn = func(*meowcaller.Call) error { return nil }
	synctest.Test(t, func(t *testing.T) {
		s := voipTestInstall(t)
		m, call := cameraTestConnected(t, s, false)
		on := setCamera(m, true)
		synctest.Wait()
		m.onVideoState(call, meowcaller.VideoState{Raw: signaling.VideoStateUpgradeRequestV2, Upgrade: true})
		synctest.Wait()
		s.camera(t, 0).push("a")
		wantResult(t, "on", on, nil)
		if told := s.told(); !slices.Equal(told, []string{"start", "enable"}) {
			t.Fatalf("told %v", told)
		}
		m.endCall(call)
		synctest.Wait()
	})
}

// The peer turns the camera on, off before we said yes, and on again: they ask
// again, although the call is a video call for us by now. Whoever asks gets an
// answer, also if we think that their camera is on.
func TestPeerAsksForVideoAgain(t *testing.T) {
	prev := acceptVideoFn
	t.Cleanup(func() { acceptVideoFn = prev })
	synctest.Test(t, func(t *testing.T) {
		s := voipTestInstall(t)
		var accepted atomic.Int32
		acceptVideoFn = func(*meowcaller.Call) error { accepted.Add(1); return nil }
		m, call := cameraTestConnected(t, s, false)
		ask := meowcaller.VideoState{Raw: signaling.VideoStateUpgradeRequestV2, Upgrade: true}
		for n := int32(1); n <= 3; n++ {
			m.onVideoState(call, ask)
			synctest.Wait()
			if got := accepted.Load(); got != n {
				t.Fatalf("accepted %d of %d", got, n)
			}
			m.onVideoState(call, meowcaller.VideoState{Raw: signaling.VideoStateStopped})
		}
		m.onVideoState(call, meowcaller.VideoState{Raw: signaling.VideoStateEnabled, Active: true})
		m.onVideoState(call, ask)
		synctest.Wait()
		if got := accepted.Load(); got != 4 {
			t.Fatalf("accepted %d times", got)
		}
		if i := m.Info(); !i.Video || i.VideoActive || i.CameraOn {
			t.Fatalf("%+v", i)
		}
		m.endCall(call)
		synctest.Wait()
	})
}

// While the peer's request is being accepted, ours waits for the result.
func TestCameraOnWhileAcceptingUpgrade(t *testing.T) {
	for _, fails := range []bool{false, true} {
		prev := acceptVideoFn
		t.Cleanup(func() { acceptVideoFn = prev })
		synctest.Test(t, func(t *testing.T) {
			s := voipTestInstall(t)
			release := make(chan struct{})
			acceptVideoFn = func(*meowcaller.Call) error {
				<-release
				if fails {
					return errors.New("accept failed")
				}
				return nil
			}
			m, call := cameraTestConnected(t, s, false)
			m.onVideoState(call, meowcaller.VideoState{Raw: signaling.VideoStateUpgradeRequestV2, Upgrade: true})
			on := setCamera(m, true)
			synctest.Wait()
			if n, _ := s.opens(); n != 0 || len(s.told()) != 0 {
				t.Fatalf("%d cameras, told %v while accepting", n, s.told())
			}
			close(release)
			synctest.Wait()
			want := []string{"enable"}
			if fails {
				want = []string{"start", "enable"}
				m.onVideoState(call, meowcaller.VideoState{Raw: signaling.VideoStateUpgradeAccept})
				synctest.Wait()
			}
			s.camera(t, 0).push("a")
			wantResult(t, "on", on, nil)
			if told := s.told(); !slices.Equal(told, want) {
				t.Fatalf("told %v, want %v", told, want)
			}
			m.endCall(call)
			synctest.Wait()
		})
	}
}

// Every way a camera can fail ends in CameraError, a closed device and a peer
// who knows that no video comes; asking again starts afresh.
func TestCameraFailures(t *testing.T) {
	boom := errors.New("device busy")
	for name, tc := range map[string]struct {
		prepare func(*voipTestSeams)
		after   func(*testing.T, *voipTestSeams)
		want    error
		told    []string
	}{
		"cannot open":                   {func(s *voipTestSeams) { s.cameraErr = boom }, nil, boom, []string{"stop"}},
		"dies before the first picture": {nil, func(t *testing.T, s *voipTestSeams) { s.camera(t, 0).fail(boom) }, boom, []string{"stop"}},
		"ends before the first picture": {nil, func(t *testing.T, s *voipTestSeams) { s.camera(t, 0).fail(nil) }, errCameraEnded, []string{"stop"}},
		"no picture":                    {nil, func(*testing.T, *voipTestSeams) { time.Sleep(cameraStartTimeout) }, errNoPicture, []string{"stop"}},
		"hangs while opening": {func(s *voipTestSeams) {
			s.openCamera = func(ctx context.Context) (cameraCapture, error) { <-ctx.Done(); return nil, context.Cause(ctx) }
		}, func(*testing.T, *voipTestSeams) { time.Sleep(cameraStartTimeout) }, errNoPicture, []string{"stop"}},
		"cannot be announced": {func(s *voipTestSeams) { s.sending = false; s.wireErr["enable"] = boom },
			func(t *testing.T, s *voipTestSeams) { s.camera(t, 0).push("a") }, boom, []string{"enable"}},
	} {
		synctest.Test(t, func(t *testing.T) {
			s := voipTestInstall(t)
			m, call := cameraTestCall(t, s, "incoming", true)
			if tc.prepare != nil {
				tc.prepare(s)
			}
			if err := m.Answer(""); err != nil {
				t.Fatal(err)
			}
			m.mediaFlows(call)
			on := setCamera(m, true) // joins the start of the video call
			synctest.Wait()
			if tc.after != nil {
				tc.after(t, s)
			}
			if err := <-on; !errors.Is(err, tc.want) {
				t.Fatalf("%s: %v, want %v", name, err, tc.want)
			}
			synctest.Wait()
			wantCamera(t, m, false, true)
			if _, now := s.opens(); now != 0 {
				t.Fatalf("%s: device still open", name)
			}
			if told := s.told(); !slices.Equal(told, tc.told) {
				t.Fatalf("%s: told %v, want %v", name, told, tc.told)
			}
			// A second try clears the error at once and can work.
			s.mu.Lock()
			s.cameraErr, s.openCamera = nil, nil
			delete(s.wireErr, "enable")
			n := len(s.cameras)
			s.mu.Unlock()
			on = setCamera(m, true)
			synctest.Wait()
			wantCamera(t, m, false, false)
			s.camera(t, n).push("a")
			wantResult(t, "second try", on, nil)
			wantCamera(t, m, true, false)
			// It dies in the middle of the call.
			s.camera(t, n).fail(boom)
			synctest.Wait()
			wantCamera(t, m, false, true)
			if _, now := s.opens(); now != 0 || callSendingFn(call) {
				t.Fatalf("%s: died, but device open %d, sending %v", name, now, callSendingFn(call))
			}
			// Turning the dead camera off acknowledges the error.
			if err := m.SetCamera("", false); err != nil {
				t.Fatal(err)
			}
			wantCamera(t, m, false, false)
			m.endCall(call)
			synctest.Wait()
		})
	}
}

// "Off" and hanging up win over a running "on" at every stage, return at once
// and leave no device open.
func TestCameraOffWinsAtEveryStage(t *testing.T) {
	stages := map[string]func(t *testing.T, s *voipTestSeams) (*Manager, *meowcaller.Call, <-chan error){
		"before media": func(t *testing.T, s *voipTestSeams) (*Manager, *meowcaller.Call, <-chan error) {
			m, call := cameraTestCall(t, s, "outgoing", true)
			m.startAudio(call, true)
			return m, call, setCamera(m, true)
		},
		"asking": func(t *testing.T, s *voipTestSeams) (*Manager, *meowcaller.Call, <-chan error) {
			m, call := cameraTestConnected(t, s, false)
			return m, call, setCamera(m, true)
		},
		"opening": func(t *testing.T, s *voipTestSeams) (*Manager, *meowcaller.Call, <-chan error) {
			s.openCamera = func(ctx context.Context) (cameraCapture, error) { <-ctx.Done(); return nil, ctx.Err() }
			m, call := cameraTestCall(t, s, "incoming", true)
			_ = m.Answer("")
			m.mediaFlows(call)
			return m, call, setCamera(m, true)
		},
		"opened too late": func(t *testing.T, s *voipTestSeams) (*Manager, *meowcaller.Call, <-chan error) {
			s.openCamera = func(ctx context.Context) (cameraCapture, error) { <-ctx.Done(); return s.newCamera(), nil }
			m, call := cameraTestCall(t, s, "incoming", true)
			_ = m.Answer("")
			m.mediaFlows(call)
			return m, call, setCamera(m, true)
		},
		"waiting for a picture": func(t *testing.T, s *voipTestSeams) (*Manager, *meowcaller.Call, <-chan error) {
			m, call := cameraTestCall(t, s, "incoming", true)
			_ = m.Answer("")
			m.mediaFlows(call)
			return m, call, setCamera(m, true)
		},
	}
	for name, stage := range stages {
		for _, how := range []string{"off", "hang up"} {
			synctest.Test(t, func(t *testing.T) {
				s := voipTestInstall(t)
				m, call, on := stage(t, s)
				synctest.Wait()
				select {
				case err := <-on:
					t.Fatalf("%s: on returned early: %v", name, err)
				default:
				}
				began := time.Now()
				want := ErrCameraOff
				if how == "off" {
					if err := m.SetCamera("", false); err != nil {
						t.Fatal(err)
					}
				} else {
					want = ErrNoActiveCall
					m.endCall(call)
				}
				if _, now := s.opens(); now != 0 {
					t.Fatalf("%s, %s: device open afterwards", name, how)
				}
				if err := <-on; !errors.Is(err, want) {
					t.Fatalf("%s, %s: on returned %v, want %v", name, how, err, want)
				}
				if d := time.Since(began); d != 0 {
					t.Fatalf("%s, %s: took %v", name, how, d)
				}
				opened, _ := s.opens()
				if how == "off" {
					wantCamera(t, m, false, false)
					m.mediaFlows(call)
				}
				time.Sleep(time.Minute)
				synctest.Wait()
				if n, now := s.opens(); n != opened || now != 0 {
					t.Fatalf("%s, %s: device opened later", name, how)
				}
				if how == "off" && callSendingFn(call) {
					t.Fatalf("%s: the peer still expects our video, told %v", name, s.told())
				}
				m.endCall(call)
				synctest.Wait()
			})
		}
	}
}

// CameraOn may only turn false once the device is closed.
func TestCameraOnUntilReleased(t *testing.T) {
	s := voipTestInstall(t)
	hold := make(chan struct{})
	s.openCamera = func(context.Context) (cameraCapture, error) {
		cam := s.newCamera()
		cam.hold = hold
		return cam, nil
	}
	m, call := cameraTestConnected(t, s, true)
	off := setCamera(m, false)
	cam := s.camera(t, 0)
	<-cam.closing
	if !m.Info().CameraOn {
		t.Fatal("camera reported off while the device was still open")
	}
	// A new "on" must wait for the device to be free.
	on := setCamera(m, true)
	time.Sleep(20 * time.Millisecond)
	if n, _ := s.opens(); n != 1 {
		t.Fatalf("%d cameras while the first one closes", n)
	}
	close(hold)
	wantResult(t, "off", off, nil)
	voipTestWait(t, "second camera", func() bool { n, _ := s.opens(); return n == 2 })
	s.camera(t, 1).push("b")
	wantResult(t, "on", on, nil)
	if s.camerasMax != 1 {
		t.Fatalf("%d cameras open at once", s.camerasMax)
	}
	m.endCall(call)
}

// A network that hangs while our video is being announced must not keep the
// camera open, and the peer ends up with the right state.
func TestCameraOffWhileAnnouncing(t *testing.T) {
	s := voipTestInstall(t)
	m, call := cameraTestConnected(t, s, false)
	voipTestTheirVideo(m)
	entered, release := make(chan struct{}), make(chan struct{})
	s.onWire = func(kind string) {
		if kind == "enable" {
			close(entered)
			<-release
		}
	}
	on := setCamera(m, true)
	voipTestWait(t, "camera open", func() bool { n, _ := s.opens(); return n == 1 })
	s.camera(t, 0).push("a")
	<-entered
	wantResult(t, "off", setCamera(m, false), nil)
	wantResult(t, "on", on, ErrCameraOff)
	if _, now := s.opens(); now != 0 {
		t.Fatal("device open")
	}
	close(release)
	voipTestWait(t, "peer told", func() bool { return slices.Equal(s.told(), []string{"enable", "stop"}) })
	m.endCall(call)
}

func TestSetCameraIsIdempotent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := voipTestInstall(t)
		m, call := cameraTestConnected(t, s, false)
		voipTestTheirVideo(m)
		a, b := setCamera(m, true), setCamera(m, true)
		synctest.Wait()
		s.camera(t, 0).push("a")
		wantResult(t, "first", a, nil)
		wantResult(t, "second", b, nil)
		wantResult(t, "third", setCamera(m, true), nil)
		wantResult(t, "off", setCamera(m, false), nil)
		wantResult(t, "off again", setCamera(m, false), nil)
		synctest.Wait()
		if n, now := s.opens(); n != 1 || now != 0 {
			t.Fatalf("%d cameras, %d open", n, now)
		}
		if told := s.told(); !slices.Equal(told, []string{"enable", "stop"}) {
			t.Fatalf("told %v", told)
		}
		m.endCall(call)
		synctest.Wait()
	})
}

func TestSetCameraWithoutCall(t *testing.T) {
	s := voipTestInstall(t)
	var none *Manager
	if none.SetCamera("", true) == nil {
		t.Fatal("nil manager")
	}
	for _, on := range []bool{true, false} {
		if err := (&Manager{}).SetCamera("", on); !errors.Is(err, ErrNoActiveCall) {
			t.Fatalf("no call, %v: %v", on, err)
		}
	}
	prev := callEndedFn
	t.Cleanup(func() { callEndedFn = prev })
	m, _ := cameraTestCall(t, s, "incoming", true)
	callEndedFn = func(*meowcaller.Call) bool { return true }
	if err := m.SetCamera("", true); !errors.Is(err, ErrNoActiveCall) {
		t.Fatalf("ended call: %v", err)
	}
	if n, _ := s.opens(); n != 0 {
		t.Fatal("camera opened")
	}
}

// The peer ending the video of both sides turns our camera off. What the call
// was so far stays in the history.
func TestCameraAndPeerRollback(t *testing.T) {
	for _, base := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			s := voipTestInstall(t)
			m, call := cameraTestConnected(t, s, base)
			if !base {
				on := setCamera(m, true)
				synctest.Wait()
				m.onVideoState(call, meowcaller.VideoState{Raw: signaling.VideoStateUpgradeAccept})
				synctest.Wait()
				s.camera(t, 0).push("a")
				wantResult(t, "on", on, nil)
			}
			m.onVideoState(call, meowcaller.VideoState{Raw: signaling.VideoStateUpgradeCancel})
			synctest.Wait()
			if i := m.Info(); !i.Video || i.VideoActive || i.CameraOn || i.CameraError {
				t.Fatalf("base %v: %+v", base, i)
			}
			if _, now := s.opens(); now != 0 || callSendingFn(call) {
				t.Fatalf("base %v: %d open, sending %v", base, now, callSendingFn(call))
			}
			m.endCall(call)
			synctest.Wait()
		})
	}
}

// Hammering the button while the peer and the network do what they like: the
// device is never open twice, and a final "off" leaves it closed.
func TestCameraToggleRace(t *testing.T) {
	s := voipTestInstall(t)
	m, call := cameraTestConnected(t, s, true)
	stop := make(chan struct{})
	var feeder sync.WaitGroup
	feeder.Add(1)
	go func() { // every camera delivers pictures
		defer feeder.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			s.mu.Lock()
			cams := slices.Clone(s.cameras)
			s.mu.Unlock()
			for _, c := range cams {
				select {
				case c.frames <- []byte("x"):
				default:
				}
			}
			time.Sleep(time.Millisecond)
		}
	}()
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for n := range 25 {
				if err := m.SetCamera("", (i+n)%2 == 0); err != nil && !errors.Is(err, ErrCameraOff) {
					t.Errorf("toggle: %v", err)
				}
			}
		}()
	}
	wg.Wait()
	if err := m.SetCamera("", false); err != nil {
		t.Fatal(err)
	}
	if _, now := s.opens(); now != 0 || m.Info().CameraOn {
		t.Fatalf("after the final off: %d open, %+v", now, m.Info())
	}
	voipTestWait(t, "peer told", func() bool { return !callSendingFn(call) })
	close(stop)
	feeder.Wait()
	if s.camerasMax != 1 {
		t.Fatalf("%d cameras open at once", s.camerasMax)
	}
	m.endCall(call)
}

// A call that replaces an ended one gets the device only when it is free,
// and nothing of the first call's camera shows in the second.
func TestCameraOfNextCall(t *testing.T) {
	s := voipTestInstall(t)
	m, call := cameraTestConnected(t, s, true)
	s.camera(t, 0).fail(errors.New("unplugged"))
	voipTestWait(t, "error", func() bool { return m.Info().CameraError })
	m.endCall(call)
	next := &meowcaller.Call{}
	s.mu.Lock()
	s.video = false
	s.mu.Unlock()
	if err := m.adopt(next, "incoming", "other@s.whatsapp.net"); err != nil {
		t.Fatal(err)
	}
	wantCamera(t, m, false, false)
	if err := m.Answer(""); err != nil {
		t.Fatal(err)
	}
	m.mediaFlows(next)
	m.onVideoState(call, meowcaller.VideoState{Raw: signaling.VideoStateUpgradeAccept}) // late, old call
	time.Sleep(20 * time.Millisecond)
	if n, now := s.opens(); n != 1 || now != 0 {
		t.Fatalf("voice call after a video call: %d cameras opened, %d open", n, now)
	}
	m.endCall(next)
}

// The listener may call back into the manager, also to turn the camera off
// or to hang up, from any notification.
func TestCameraListenerReenters(t *testing.T) {
	for _, how := range []string{"off", "end"} {
		t.Run(how, func(t *testing.T) {
			s := voipTestInstall(t)
			m, call := cameraTestCall(t, s, "incoming", true)
			done := make(chan struct{})
			var once sync.Once
			m.SetOnChange(func(i Info) {
				if i.CameraOn {
					once.Do(func() {
						if how == "off" {
							_ = m.SetCamera("", false)
						} else {
							m.endCall(call)
						}
						close(done)
					})
				}
			})
			if err := m.Answer(""); err != nil {
				t.Fatal(err)
			}
			m.mediaFlows(call)
			voipTestWait(t, "camera open", func() bool { n, _ := s.opens(); return n == 1 })
			s.camera(t, 0).push("a")
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatalf("%s from the listener deadlocked", how)
			}
			if _, now := s.opens(); now != 0 {
				t.Fatalf("%s: device open", how)
			}
			m.endCall(call)
		})
	}
}

// Notifications arrive one at a time and the last one is the final state.
func TestNotificationsInOrder(t *testing.T) {
	s := voipTestInstall(t)
	m, call, _ := voipTestRinging(t)
	_ = s
	var busy atomic.Bool
	var mu sync.Mutex
	var got []string
	m.SetOnChange(func(i Info) {
		if !busy.CompareAndSwap(false, true) {
			t.Error("two notifications at once")
		}
		mu.Lock()
		got = append(got, i.InputID)
		mu.Unlock()
		busy.Store(false)
	})
	var wg sync.WaitGroup
	for i := range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = m.SetInput(fmt.Sprint(i))
		}()
	}
	wg.Wait()
	voipTestWait(t, "all notifications", func() bool { mu.Lock(); defer mu.Unlock(); return len(got) == 50 })
	if last := got[len(got)-1]; last != m.Info().InputID {
		t.Fatalf("last notification %q, state %q", last, m.Info().InputID)
	}
	m.endCall(call)
}

// Whoever turns the camera off is not kept waiting by a later "on", but only as
// long as the device takes to close.
func TestCameraOffDoesNotWaitForTheNextRun(t *testing.T) {
	s := voipTestInstall(t)
	m, _ := cameraTestConnected(t, s, true)
	first := s.camera(t, 0)
	first.hold = make(chan struct{})
	offs := []<-chan error{setCamera(m, false)}
	<-first.closing
	var ons []<-chan error
	for range 20 {
		m.mu.Lock()
		last := m.camera
		m.mu.Unlock()
		ons = append(ons, setCamera(m, true))
		voipTestWait(t, "another run", func() bool { m.mu.Lock(); defer m.mu.Unlock(); return m.camera != last })
		offs = append(offs, setCamera(m, false))
		voipTestWait(t, "stopped", func() bool { m.mu.Lock(); defer m.mu.Unlock(); return !m.cameraWantedLocked() })
	}
	on := setCamera(m, true)
	time.Sleep(20 * time.Millisecond)
	for _, off := range offs {
		if len(off) != 0 {
			t.Fatal("off returned while the device is open")
		}
	}
	close(first.hold)
	voipTestWait(t, "camera open", func() bool { n, _ := s.opens(); return n == 2 })
	s.camera(t, 1).push("me")
	wantResult(t, "on", on, nil)
	for _, off := range offs {
		wantResult(t, "off", off, nil)
	}
	for _, on := range ons {
		wantResult(t, "on, called off", on, ErrCameraOff)
	}
	wantCamera(t, m, true, false)
}
