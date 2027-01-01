package voip

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	meowcaller "github.com/purpshell/meowcaller"
	"github.com/purpshell/meowcaller/signaling"
)

// phoneScreen is a screen to share, whose pictures begin once hold is closed.
type phoneScreen struct {
	p     *testPhone
	opens int
	hold  chan struct{}
	ended chan struct{}
}

func (s *phoneScreen) Open(context.Context) (cameraCapture, error) {
	s.opens++
	<-s.hold
	cam := s.p.s.newCamera()
	cam.push("screen")
	return cam, nil
}
func (s *phoneScreen) Ended() <-chan struct{} { return s.ended }
func (s *phoneScreen) Close()                 {}

func newPhoneScreen(t *testing.T, p *testPhone) *phoneScreen {
	t.Helper()
	choose, announce := chooseScreenFn, announceShareFn
	t.Cleanup(func() { chooseScreenFn, announceShareFn = choose, announce })
	s := &phoneScreen{p: p, hold: make(chan struct{}), ended: make(chan struct{})}
	chooseScreenFn = func(context.Context, bool) (screenSource, error) { return s, nil }
	announceShareFn = func(*meowcaller.Call, bool, uint32) error { return nil }
	return s
}

// bothOff is a call that had video, with both cameras off by now.
func (p *testPhone) bothOff(t *testing.T) {
	t.Helper()
	p.ourCamera(t, false)
	p.camera(false)
	p.want(t, "both off", false, false)
}

func (p *testPhone) asked() (n int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, st := range p.heard {
		if st == signaling.VideoStateUpgradeRequestV2 {
			n++
		}
	}
	return n
}

// The phone says yes and not a word about its own camera, which stays off. That
// must not count as on, or the next time it is not asked and ignores us.
func TestPhoneSaysNothingButYes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newTestPhone(t, false)
		p.answer = []int{4}
		for n := range 3 {
			p.ourCamera(t, true)
			p.want(t, fmt.Sprint("on ", n), true, false)
			p.ourCamera(t, false)
			p.want(t, fmt.Sprint("off ", n), false, false)
		}
		p.end()
	})
}

// The same yes, but it comes after we called the question off.
func TestPhoneSaysYesTooLate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newTestPhone(t, false)
		h := &videoHistoryStub{}
		p.m.SetHistory(h)
		p.answer = []int{4}
		first := setCamera(p.m, true)
		synctest.Wait()
		time.Sleep(phoneDelay / 2)
		p.ourCamera(t, false)
		wantResult(t, "the first time", first, ErrCameraOff)
		p.settle()
		if i := p.m.Info(); i.Video || len(h.videoStates()) != 0 {
			t.Fatalf("%+v, history %v", i, h.videoStates())
		}
		p.ourCamera(t, true)
		p.want(t, "the second time", true, false)
		if i := p.m.Info(); !i.Video || !slices.Equal(h.videoStates(), []bool{true}) {
			t.Fatalf("%+v, history %v", i, h.videoStates())
		}
		p.end()
	})
}

// The camera was asked for, then the screen in its place, and the phone refuses:
// it is not asked again for the camera that never was on.
func TestPhoneRefusesTheScreen(t *testing.T) {
	for _, no := range []int{5, 7, 0, -1} { // -1: not a word
		synctest.Test(t, func(t *testing.T) {
			p := newTestPhone(t, true)
			newPhoneScreen(t, p)
			p.bothOff(t)
			p.answer = nil
			camera := setCamera(p.m, true)
			p.settle()
			share := setScreen(p.m, true)
			p.settle()
			if no >= 0 {
				p.toUs.send(no)
			}
			wantResult(t, "camera", camera, ErrCameraOff)
			if err := <-share; !errors.Is(err, ErrVideoDeclined) {
				t.Fatalf("%d: %v", no, err)
			}
			n := p.asked()
			p.want(t, fmt.Sprint("refused ", no), false, false)
			if i := p.m.Info(); p.asked() != n || i.CameraStarting || i.Sharing {
				t.Fatalf("%d: asked %d times, then %d; %+v", no, n, p.asked(), i)
			}
			p.end()
		})
	}
}

// The phone's camera goes off while our screen opens: a screen cannot be opened
// twice, so that ends the sharing.
func TestPhoneCameraOffWhileTheScreenOpens(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newTestPhone(t, true)
		screen := newPhoneScreen(t, p)
		p.ourCamera(t, false)
		p.settle()
		share := setScreen(p.m, true)
		synctest.Wait()
		p.camera(false)
		p.settle()
		close(screen.hold)
		if err := <-share; !errors.Is(err, ErrVideoDeclined) || screen.opens != 1 {
			t.Fatalf("%v, opened %d times", err, screen.opens)
		}
		p.want(t, "not shared", false, false)
		if _, now := p.s.opens(); now != 0 {
			t.Fatal("still filmed")
		}
		p.end()
	})
}

// Somebody is added while the phone is asked. Nobody answers the question in a
// group call, where the camera only has to be announced.
func TestPhoneIsAskedAndItBecomesAGroupCall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newTestPhone(t, true)
		p.bothOff(t)
		p.answer = nil
		on := setCamera(p.m, true)
		p.settle()
		p.m.onGroupState(p.call, meowcaller.GroupCallState{})
		began := time.Now()
		if err := <-on; err != nil || time.Since(began) > time.Second {
			t.Fatalf("%v after %v", err, time.Since(began))
		}
		p.settle()
		if told := p.s.told(); told[len(told)-1] != "enable" || !p.m.Info().CameraOn {
			t.Fatalf("told %v", told)
		}
		p.end()
	})
}

// The phone asks and takes it back while our yes is on its way.
func TestPhoneTakesItsQuestionBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newTestPhone(t, false)
		quick, hold := acceptVideoFn, make(chan struct{})
		acceptVideoFn = func(c *meowcaller.Call) error { <-hold; return quick(c) }
		p.toUs.send(signaling.VideoStateUpgradeRequestV2)
		p.toUs.send(signaling.VideoStateStopped)
		p.settle()
		close(hold)
		p.settle()
		if i := p.m.Info(); i.Video || i.VideoActive {
			t.Fatalf("%+v", i)
		}
		p.ourCamera(t, true)
		p.want(t, "ours on", true, true)
		p.end()
	})
}

// Its "on" got lost, and it answers no question while it sends pictures: they
// are the answer.
func TestPhonePicturesAnswerOurQuestion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newTestPhone(t, true)
		p.ourCamera(t, false)
		p.camera(false)
		time.Sleep(phoneDelay + time.Millisecond)
		synctest.Wait()
		p.mu.Lock()
		p.mine = 1 // not a word to us
		p.mu.Unlock()
		on := setCamera(p.m, true)
		time.Sleep(3 * time.Second)
		wantResult(t, "on", on, nil)
		p.want(t, "on", true, true)
		p.end()
	})
}

// We say once more that our camera is on, and that fails: then the library sends
// nothing either, and the camera must not seem to be on.
func TestPhoneCannotBeToldOnceMore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newTestPhone(t, true)
		p.s.mu.Lock()
		p.s.wireErr["enable"] = errors.New("offline")
		p.s.mu.Unlock()
		p.mu.Lock()
		p.ours, p.mine = 6, 6
		p.mu.Unlock()
		p.camera(true) // so it asks
		p.settle()
		if _, now := p.s.opens(); now != 0 || p.m.Info().CameraOn || !p.m.Info().CameraError {
			t.Fatalf("%d cameras open, %+v", now, p.m.Info())
		}
		p.want(t, "off", false, true) // our yes alone made it wait for our picture
		p.s.mu.Lock()
		p.s.wireErr["enable"] = nil
		p.s.mu.Unlock()
		p.ourCamera(t, true)
		p.want(t, "on again", true, true)
		p.end()
	})
}

// A question for a call that is over by then changes nothing in the next one.
func TestAskForVideoInAnOldCall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newTestPhone(t, true)
		p.ourCamera(t, false)
		p.settle()
		run := &cameraRun{call: &meowcaller.Call{}, ctx: t.Context()}
		if err := p.m.askForVideo(run); !errors.Is(err, ErrNoActiveCall) || run.asked || !p.m.peerCamera {
			t.Fatalf("%v, asked %v", err, run.asked)
		}
		if told := strings.Join(p.s.told(), " "); strings.Contains(told, "start") {
			t.Fatal(told)
		}
		p.end()
	})
}

// "Our camera is off" cannot be sent: it is off all the same, and can go on again.
func TestPhoneCannotBeToldThatItIsOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newTestPhone(t, true)
		p.ourCamera(t, true)
		p.want(t, "on", true, true)
		p.s.mu.Lock()
		p.s.wireErr["stop"] = errors.New("offline")
		p.s.mu.Unlock()
		p.ourCamera(t, false)
		p.settle()
		if _, now := p.s.opens(); now != 0 || p.m.Info().CameraOn {
			t.Fatalf("%d cameras open, %+v", now, p.m.Info())
		}
		p.s.mu.Lock()
		p.s.wireErr["stop"] = nil
		p.s.mu.Unlock()
		p.ourCamera(t, true)
		p.want(t, "on again", true, true)
		p.end()
	})
}

func TestPictureOfAnOldCallIsNotShown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newTestPhone(t, true)
		_, before := p.m.Frame()
		p.m.setFrame(&meowcaller.Call{}, VideoFrame{})
		if _, now := p.m.Frame(); now != before {
			t.Fatal("shown")
		}
		p.end()
	})
}

// The phone asks just while our pictures change from one source to the other. It
// does not count our video as on then, whatever it was told before.
func TestPhoneAsksWhileOurSourceChanges(t *testing.T) {
	for name, change := range map[string]func(p *testPhone) <-chan error{
		"to the screen":     func(p *testPhone) <-chan error { return setScreen(p.m, true) },
		"to another camera": func(p *testPhone) <-chan error { p.m.SetCameraDevice("cam2"); return setCamera(p.m, true) },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := newTestPhone(t, true)
				screen := newPhoneScreen(t, p)
				p.ourCamera(t, true)
				p.want(t, "on", true, true)
				cam, hold := p.s.camera(t, 0), make(chan struct{})
				cam.hold = hold // the new source waits for it
				p.mu.Lock()
				p.ours, p.mine = 6, 6 // our "on" and its "off" passed each other
				p.mu.Unlock()
				changed := change(p)
				synctest.Wait()
				p.camera(true) // so it asks
				p.settle()
				close(hold)
				close(screen.hold)
				wantResult(t, name, changed, nil)
				p.settle()
				p.mu.Lock()
				defer p.mu.Unlock()
				if p.ours != 1 || p.mine != 1 {
					t.Fatalf("the phone sees ours %d, its own %d: %v", p.ours, p.mine, p.trace)
				}
			})
		})
	}
}

// Both sides ask at once, which is a yes for both, and the phone's camera goes off
// again while ours opens: ours counts already, so nobody is asked a second time.
func TestPhoneAndWeAskAtOnce(t *testing.T) {
	for _, screen := range []bool{false, true} {
		for _, slow := range []time.Duration{0, 200 * time.Millisecond} { // until our yes is sent
			t.Run(fmt.Sprint("screen ", screen, " ", slow), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					p := newTestPhone(t, false)
					quick := acceptVideoFn
					acceptVideoFn = func(c *meowcaller.Call) error { err := quick(c); time.Sleep(slow); return err }
					share, hold := newPhoneScreen(t, p), make(chan struct{})
					p.s.openCamera = func(context.Context) (cameraCapture, error) {
						<-hold
						cam := p.s.newCamera()
						cam.push("camera")
						return cam, nil
					}
					p.camera(true)
					turnOn := setCamera
					if screen {
						turnOn = setScreen
					}
					on := turnOn(p.m, true)
					p.settle()
					p.camera(false)
					p.settle()
					p.answer = nil // whoever holds the phone does not look at a second question
					close(hold)
					close(share.hold)
					wantResult(t, "on", on, nil)
					p.settle()
					p.mu.Lock()
					if p.ours != 1 || p.mine != 6 {
						t.Errorf("the phone sees ours %d, its own %d: %v", p.ours, p.mine, p.trace)
					}
					p.mu.Unlock()
					if n := p.asked(); n != 1 {
						t.Errorf("asked %d times", n)
					}
					p.end()
				})
			})
		}
	}
}

// The phone ignored our "on" and asks while that is still being sent, and the
// screen takes the camera's place right then: it has to be announced.
func TestPhoneAsksWhileWeSayOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newTestPhone(t, true)
		screen := newPhoneScreen(t, p)
		close(screen.hold)
		p.ourCamera(t, false)
		p.want(t, "off", false, true)
		quick, said := enableVideoFn, 0
		var share <-chan error
		enableVideoFn = func(c *meowcaller.Call) error {
			if said++; said > 1 {
				return quick(c)
			}
			p.s.mu.Lock()
			p.s.sending = true
			p.s.mu.Unlock()
			p.mu.Lock()
			p.ours, p.mine = 6, 6
			p.asks = time.AfterFunc(phoneWaits, func() {})
			p.mu.Unlock()
			p.reachesUs(signaling.VideoStateUpgradeRequestV2)
			share = setScreen(p.m, true)
			for taken := false; !taken; runtime.Gosched() {
				p.m.mu.Lock()
				taken = p.m.camera.share != nil
				p.m.mu.Unlock()
			}
			return nil
		}
		wantResult(t, "camera", setCamera(p.m, true), ErrCameraOff)
		wantResult(t, "screen", share, nil)
		p.settle()
		p.mu.Lock()
		if p.ours != 1 || p.mine != 1 {
			t.Errorf("the phone sees ours %d, its own %d: %v", p.ours, p.mine, p.trace)
		}
		p.mu.Unlock()
		p.end()
	})
}

// A voice call becomes a group call while the phone is asked: no video there.
func TestPhoneIsAskedAndItBecomesAGroupVoiceCall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newTestPhone(t, false)
		p.answer = nil
		on := setCamera(p.m, true)
		p.settle()
		p.m.onGroupState(p.call, meowcaller.GroupCallState{})
		began := time.Now()
		wantResult(t, "on", on, ErrGroupVoice)
		if d := time.Since(began); d > time.Second {
			t.Fatal(d)
		}
		p.end()
	})
}

// The phone asks, and our camera works before our yes is sent, or after the phone
// took its question back: with our camera on it is a video call in any case.
func TestPhoneIsAnsweredByOurCamera(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newTestPhone(t, false)
		h := &videoHistoryStub{}
		p.m.SetHistory(h)
		hold := make(chan struct{})
		acceptVideoFn = func(*meowcaller.Call) error { <-hold; return errors.New("too late") }
		p.reachesUs(signaling.VideoStateUpgradeRequestV2)
		run := &cameraRun{call: p.call, settled: make(chan struct{}), released: make(chan struct{})}
		run.ctx, run.stop = context.WithCancelCause(t.Context())
		if err := p.m.cameraWorks(run.ctx, run); err != nil {
			t.Fatal(err)
		}
		p.reachesUs(signaling.VideoStateStopped)
		close(hold)
		p.settle()
		if i := p.m.Info(); !i.Video || !i.CameraOn || !slices.Equal(h.videoStates(), []bool{true}) {
			t.Fatalf("%+v, history %v", i, h.videoStates())
		}
		p.end()
	})
}

// Both ask at once and the screen takes our camera's place before the phone's yes
// comes. The library answers that with "ours is on", so the phone is not asked for
// the screen once more.
func TestPhoneSaysYesAfterTheScreenTookOver(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newTestPhone(t, false)
		screen, hold := newPhoneScreen(t, p), make(chan struct{})
		acceptVideoFn = func(*meowcaller.Call) error { <-hold; return errors.New("too late") }
		camera := setCamera(p.m, true)
		synctest.Wait() // it is asked
		p.reachesUs(signaling.VideoStateUpgradeRequestV2)
		share := setScreen(p.m, true)
		wantResult(t, "camera", camera, ErrCameraOff)
		p.settle() // the phone's yes has come
		close(hold)
		p.camera(false)
		p.settle()
		close(screen.hold)
		wantResult(t, "screen", share, nil)
		p.settle()
		p.mu.Lock()
		if p.ours != 1 || p.mine != 6 {
			t.Errorf("the phone sees ours %d, its own %d: %v", p.ours, p.mine, p.trace)
		}
		p.mu.Unlock()
		if n := p.asked(); n != 1 {
			t.Errorf("asked %d times", n)
		}
		p.end()
	})
}
