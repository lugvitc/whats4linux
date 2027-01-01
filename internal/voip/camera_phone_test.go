package voip

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	meowcaller "github.com/purpshell/meowcaller"
	"github.com/purpshell/meowcaller/signaling"
)

// testPhone is the other side of a call between two as WhatsApp plays it, and
// the library between it and us. Its rules are those of whatsapp-rust
// (wacore/src/voip_control/registry.rs, apply_peer_video_state): each camera
// has a state, the call is a video call while one of the two counts as on, and
// in a voice call video has to be asked for. Our tests used to play the other
// side with our own ideas of it, so that both were wrong together.
type testPhone struct {
	s    *voipTestSeams
	m    *Manager
	call *meowcaller.Call

	mu         sync.Mutex
	mine, ours int         // the phone's camera and ours as the phone sees them; 4: on, it waits for a picture
	asks       *time.Timer // the phone's own request waits for an answer
	answer     []int       // what it says to a request: accept and camera on by default
	heard      []int       // all we said
	gate       bool        // the library's: our request waits for an answer
	offAt      time.Time   // when the phone turned its camera off
	crossed    bool        // that met our "on" halfway, which the phone ignored
	began      time.Time
	trace      []string // all that arrived and every tap, for the failures
	toPhone    phoneWire
	toUs       phoneWire
}

const (
	phoneDelay = 40 * time.Millisecond // each way
	phoneWaits = 5 * time.Second       // for the answer to a request of its own
)

// phoneWire keeps the order, and each state is on its way for phoneDelay.
type phoneWire chan phoneWord

type phoneWord struct {
	state   int
	arrives time.Time
}

func (w phoneWire) send(state int) { w <- phoneWord{state, time.Now().Add(phoneDelay)} }

// phoneOff: a camera in this state does not count.
func phoneOff(st int) bool { return slices.Contains([]int{0, 5, 6, 7, 8, 9, 20}, st) }

// newTestPhone is a call that carries media, with both cameras on if video.
func newTestPhone(t *testing.T, video bool) *testPhone {
	t.Helper()
	prev := acceptVideoFn
	t.Cleanup(func() { acceptVideoFn = prev })
	s := voipTestInstall(t)
	s.openCamera = func(context.Context) (cameraCapture, error) {
		cam := s.newCamera()
		cam.push("picture")
		return cam, nil
	}
	p := &testPhone{s: s, began: time.Now(), toPhone: make(phoneWire, 100), toUs: make(phoneWire, 100),
		answer: []int{signaling.VideoStateUpgradeAccept, signaling.VideoStateEnabled}}
	if video {
		p.mine, p.ours = 1, 1
	}
	s.onWire = func(kind string) {
		st := map[string]int{"start": 11, "stop": 6, "enable": 1}[kind]
		p.mu.Lock()
		p.gate = st == 11
		p.mu.Unlock()
		p.toPhone.send(st)
	}
	acceptVideoFn = func(*meowcaller.Call) error {
		s.mu.Lock()
		sending := s.sending
		s.mu.Unlock()
		if !sending {
			p.toPhone.send(6)
		}
		p.toPhone.send(4)
		return nil
	}
	p.m, p.call = cameraTestCall(t, s, "incoming", video)
	over := make(chan struct{})
	t.Cleanup(func() { close(over) })
	deliver := func(from phoneWire, to func(int)) {
		for {
			select {
			case w := <-from:
				time.Sleep(time.Until(w.arrives))
				to(w.state)
			case <-over:
				return
			}
		}
	}
	go func() { // the pictures of the phone
		for tick := time.NewTicker(200 * time.Millisecond); ; {
			select {
			case <-tick.C:
				p.mu.Lock()
				on := p.mine == 1
				p.mu.Unlock()
				if on {
					p.m.setFrame(p.call, VideoFrame{Width: 2, Height: 2, Data: make([]byte, 16)})
				}
			case <-over:
				return
			}
		}
	}()
	go deliver(p.toPhone, p.hears)
	go deliver(p.toUs, p.reachesUs)
	if err := p.m.Answer(""); err != nil {
		t.Fatal(err)
	}
	p.m.mediaFlows(p.call)
	p.settle()
	return p
}

// notes what happened; p.mu is held.
func (p *testPhone) note(what string, a ...any) {
	p.trace = append(p.trace, fmt.Sprint(time.Since(p.began).Milliseconds(), " ", fmt.Sprintf(what, a...), fmt.Sprintf(" (%d, %d)", p.ours, p.mine)))
}

// settle waits until everything that was said has had its effect.
func (p *testPhone) settle() { time.Sleep(time.Second); synctest.Wait() }

// hears: st of ours arrives at the phone.
func (p *testPhone) hears(st int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.heard = append(p.heard, st)
	defer func() { p.note("phone hears %d", st) }()
	crossed := p.crossed
	p.crossed = false
	switch st {
	case 11:
		switch {
		case p.asks != nil: // both ask
			p.noLongerAsks()
			p.mine, p.ours = 1, 4
			p.toUs.send(4)
			p.toUs.send(1)
		case !phoneOff(p.mine): // "we send video already": no answer
		default:
			for _, a := range p.answer {
				p.toUs.send(a)
				switch a {
				case 1, 6:
					p.mine = a
				case 4:
					p.ours = 4
				}
			}
		}
	case 4:
		if p.asks != nil {
			p.noLongerAsks()
			p.mine, p.ours = 1, 4
			p.toUs.send(1)
		}
	case 1:
		if p.asks != nil {
			p.noLongerAsks()
			p.mine = 1
		}
		if phoneOff(p.mine) && phoneOff(p.ours) { // a voice call: nobody was asked
			p.crossed = crossed || time.Since(p.offAt) <= 2*phoneDelay
			return
		}
		p.ours = 1
	case 6:
		p.ours = 6
	case 0, 8, 9, 20: // no video any more, on either side
		p.noLongerAsks()
		p.mine, p.ours = 0, 0
	}
}

func (p *testPhone) noLongerAsks() {
	if p.asks != nil {
		p.asks.Stop()
		p.asks = nil
	}
}

// reachesUs: st of the phone arrives; the library does its part first.
func (p *testPhone) reachesUs(st int) {
	p.s.mu.Lock()
	p.mu.Lock()
	p.note("we hear %d", st)
	gate, announce := p.gate, false
	switch st {
	case 4:
		if p.s.sending {
			p.gate, announce = false, true
		}
	case 1:
		p.gate = false
	case 5, 8:
		if gate {
			p.gate, p.s.sending = false, false
		}
	}
	p.mu.Unlock()
	p.s.mu.Unlock()
	if announce {
		p.toPhone.send(1)
	}
	p.m.onVideoState(p.call, meowcaller.VideoState{Raw: st, Active: st == 1, Upgrade: st == 11 || st == 3})
}

// camera is a tap on the camera button of the phone.
func (p *testPhone) camera(on bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	defer func() { p.note("tap on the phone: %v", on) }()
	switch {
	case on && (p.mine == 1 || p.asks != nil), !on && p.asks == nil && phoneOff(p.mine):
	case on && phoneOff(p.ours): // a voice call
		p.toUs.send(11)
		p.asks = time.AfterFunc(phoneWaits, func() {
			p.mu.Lock()
			defer p.mu.Unlock()
			if p.asks != nil {
				p.asks, p.mine, p.ours, p.offAt = nil, 0, 0, time.Now()
				p.toUs.send(0) // as seen from a real one
			}
		})
	case on:
		p.mine = 1
		p.toUs.send(1)
	case p.asks != nil:
		p.noLongerAsks()
		p.mine, p.ours, p.offAt = 0, 0, time.Now()
		p.toUs.send(8)
	default:
		p.mine, p.offAt = 6, time.Now()
		p.toUs.send(6)
	}
}

// want compares what each side sees: whether our camera and the phone's are on.
func (p *testPhone) want(t *testing.T, when string, ours, phones bool) {
	t.Helper()
	p.settle()
	i := p.m.Info()
	p.mu.Lock()
	defer p.mu.Unlock()
	if i.CameraOn != ours || i.VideoActive != phones || (p.ours == 1) != ours || (p.mine == 1) != phones {
		t.Fatalf("%s: we see our camera %v, theirs %v; the phone sees ours %d, its own %d; want %v %v\n%s",
			when, i.CameraOn, i.VideoActive, p.ours, p.mine, ours, phones, strings.Join(p.trace, "\n"))
	}
}

func (p *testPhone) ourCamera(t *testing.T, on bool) {
	t.Helper()
	if err := p.m.SetCamera("", on); err != nil {
		t.Fatalf("camera %v: %v", on, err)
	}
}

func (p *testPhone) end() {
	p.m.endCall(p.call)
	p.settle() // the bubble must not end with words on their way
}

// Turning our camera off leaves theirs alone, and it can be turned on again.
func TestPhoneKeepsItsCameraWhenOursGoesOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newTestPhone(t, true)
		p.want(t, "at first", true, true)
		for n := range 3 {
			p.ourCamera(t, false)
			p.want(t, fmt.Sprint("off ", n), false, true)
			p.ourCamera(t, true)
			p.want(t, fmt.Sprint("on ", n), true, true)
		}
		if slices.Contains(p.heard, 11) {
			t.Fatalf("asked for video in a video call: %v", p.heard)
		}
		p.end()
	})
}

// With both cameras off it is a voice call for the phone: whoever turns theirs
// on first has to ask, also if it was a video call from the start.
func TestPhoneAfterBothCamerasWereOff(t *testing.T) {
	for _, video := range []bool{true, false} {
		for _, oursFirst := range []bool{true, false} {
			for _, oursOffLast := range []bool{true, false} {
				t.Run(fmt.Sprintf("video=%v/we first=%v/ours off last=%v", video, oursFirst, oursOffLast), func(t *testing.T) {
					synctest.Test(t, func(t *testing.T) {
						p := newTestPhone(t, video)
						if !video {
							p.ourCamera(t, true)
						}
						p.want(t, "at first", true, true)
						for n := range 2 {
							for _, ours := range []bool{!oursOffLast, oursOffLast} {
								if ours {
									p.ourCamera(t, false)
								} else {
									p.camera(false)
								}
								p.settle()
							}
							p.want(t, fmt.Sprint("both off ", n), false, false)
							if oursFirst {
								p.ourCamera(t, true)
								p.want(t, fmt.Sprint("ours on ", n), true, true) // it says yes with its camera on
							} else {
								p.camera(true)
								p.want(t, fmt.Sprint("the phone's on ", n), false, true)
								p.ourCamera(t, true)
								p.want(t, fmt.Sprint("ours too ", n), true, true)
							}
						}
						if i := p.m.Info(); !i.Video {
							t.Fatalf("%+v", i)
						}
						p.end()
					})
				})
			}
		}
	}
}

// The phone ends the video of both sides: our camera closes, and there is no
// last picture left.
func TestPhoneEndsVideo(t *testing.T) {
	for _, st := range []int{signaling.VideoStateDisabled, signaling.VideoStateUpgradeCancel, 9, 20} {
		synctest.Test(t, func(t *testing.T) {
			p := newTestPhone(t, true)
			h := &videoHistoryStub{}
			p.m.SetHistory(h)
			p.m.setFrame(p.call, VideoFrame{Width: 2, Height: 2, Data: make([]byte, 16)})
			p.mu.Lock()
			p.mine, p.ours = 0, 0
			p.mu.Unlock()
			p.toUs.send(st)
			p.want(t, fmt.Sprint("ended by ", st), false, false)
			if _, now := p.s.opens(); now != 0 {
				t.Fatalf("%d: %d cameras open", st, now)
			}
			if f, _ := p.m.Frame(); f.Data != nil {
				t.Fatalf("%d: the last picture is still there", st)
			}
			if i := p.m.Info(); !i.Video || i.CameraError || len(h.videoStates()) != 0 {
				t.Fatalf("%d: %+v, history %v", st, i, h.videoStates())
			}
			p.ourCamera(t, true)
			p.want(t, "ours on again", true, true)
			p.end()
		})
	}
}

// The phone asks for video although its camera was on as far as we know: what
// it did meanwhile never reached us. It waits for an answer all the same.
func TestPhoneAsksWhileItsCameraIsOnForUs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newTestPhone(t, true)
		p.ourCamera(t, false)
		p.want(t, "ours off", false, true)
		p.mu.Lock()
		p.mine = 6 // not a word to us
		p.mu.Unlock()
		p.camera(true)
		time.Sleep(phoneDelay + time.Millisecond)
		synctest.Wait()
		if p.m.Info().VideoActive {
			t.Fatal("an old picture counts as live while the phone asks")
		}
		p.want(t, "the phone's on", false, true)
		p.end()
	})
}

// However the phone says no, we know at once, and what it was stays in the history.
func TestPhoneRefusesVideo(t *testing.T) {
	for _, had := range []bool{false, true} {
		for _, no := range []int{5, 7, 8, 9, 20, 0} {
			synctest.Test(t, func(t *testing.T) {
				p := newTestPhone(t, had)
				h := &videoHistoryStub{}
				p.m.SetHistory(h)
				if had {
					p.ourCamera(t, false)
					p.camera(false)
					p.settle()
				}
				p.answer = []int{no}
				began := time.Now()
				if err := p.m.SetCamera("", true); !errors.Is(err, ErrVideoDeclined) {
					t.Fatalf("%d: %v", no, err)
				}
				if d := time.Since(began); d > time.Second {
					t.Fatalf("%d: known after %v", no, d)
				}
				p.want(t, fmt.Sprint("refused with ", no), false, false)
				if i := p.m.Info(); i.Video != had || i.CameraError {
					t.Fatalf("%d: %+v", no, i)
				}
				if v := h.videoStates(); len(v) != 0 {
					t.Fatalf("%d: history %v", no, v)
				}
				p.answer = []int{4, 1}
				p.ourCamera(t, true)
				p.want(t, "asked once more", true, true)
				p.end()
			})
		}
	}
}

// The phone says yes without its own camera, in either order of the two words.
func TestPhoneOnlyWatches(t *testing.T) {
	for _, answer := range [][]int{{6, 4}, {4, 6}} {
		synctest.Test(t, func(t *testing.T) {
			p := newTestPhone(t, false)
			p.answer = answer
			for n := range 2 {
				p.ourCamera(t, true)
				p.want(t, fmt.Sprint("on ", n), true, false)
				p.ourCamera(t, false)
				p.want(t, fmt.Sprint("off ", n), false, false)
			}
			p.end()
		})
	}
}

// A phone that shows another app pauses its camera: no picture comes, but for
// it the call is a video call, in which it answers no request.
func TestPhonePausesItsCamera(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newTestPhone(t, true)
		p.ourCamera(t, false)
		p.mu.Lock()
		p.mine = 2
		p.mu.Unlock()
		p.toUs.send(2)
		p.want(t, "paused", false, false)
		p.ourCamera(t, true)
		p.want(t, "ours on", true, false)
		if slices.Contains(p.heard, 11) {
			t.Fatalf("asked a phone that sends video: %v", p.heard)
		}
		p.end()
	})
}

// The phone's camera goes off while ours opens: by then it is a voice call, and
// saying that ours is on is not enough.
func TestPhoneCameraOffWhileOursOpens(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newTestPhone(t, true)
		p.ourCamera(t, false)
		p.want(t, "ours off", false, true)
		release := make(chan struct{})
		quick := p.s.openCamera
		p.s.openCamera = func(ctx context.Context) (cameraCapture, error) { <-release; return quick(ctx) }
		on := setCamera(p.m, true)
		synctest.Wait()
		p.camera(false)
		p.settle()
		close(release)
		p.settle()
		wantResult(t, "on", on, nil)
		p.want(t, "ours on", true, true)
		if _, now := p.s.opens(); now != 1 || p.s.camerasMax != 1 {
			t.Fatalf("%d cameras open, %d at once", now, p.s.camerasMax)
		}
		p.end()
	})
}

// The phone never says that its camera went on, but its pictures come. The ones
// of before it went off do not count.
func TestPhonePicturesSayThatItsCameraIsOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newTestPhone(t, true)
		p.camera(false)
		time.Sleep(phoneDelay)
		synctest.Wait()
		picture := func() { p.m.setFrame(p.call, VideoFrame{Width: 2, Height: 2, Data: make([]byte, 16)}) }
		for range 2 * newPictures {
			picture() // still on their way
		}
		time.Sleep(lastPictures)
		for range newPictures - 1 {
			picture()
		}
		synctest.Wait()
		if p.m.Info().VideoActive {
			t.Fatal("old pictures count as a camera that is on")
		}
		p.mu.Lock()
		p.mine = 1 // not a word to us
		p.mu.Unlock()
		p.want(t, "pictures", true, true)
		p.ourCamera(t, false)
		p.ourCamera(t, true) // which needs no question now
		p.want(t, "ours again", true, true)
		if slices.Contains(p.heard, 11) {
			t.Fatalf("asked a phone that sends video: %v", p.heard)
		}
		p.end()
	})
}

// On, off and on again before the phone has answered: the first answer is not
// one to the second request, but the phone sees us in the end.
func TestPhoneIsAskedAgainAtOnce(t *testing.T) {
	for _, answer := range [][]int{{4, 1}, {6, 4}} {
		for _, pause := range []time.Duration{0, phoneDelay / 2, phoneDelay, 2 * phoneDelay, 3 * phoneDelay} {
			synctest.Test(t, func(t *testing.T) {
				p := newTestPhone(t, false)
				p.answer = answer
				first := setCamera(p.m, true)
				synctest.Wait()
				time.Sleep(pause)
				p.ourCamera(t, false)
				<-first
				time.Sleep(pause)
				p.ourCamera(t, true)
				p.want(t, fmt.Sprint("the second time after ", pause), true, answer[1] == 1)
				p.end()
			})
		}
	}
}

// A refusal when nothing was asked leaves everything as it is, and so does a
// state that we do not know.
func TestPhoneRefusesWhatNobodyAsked(t *testing.T) {
	for _, no := range []int{signaling.VideoStateUpgradeReject, videoStateRejectByTimeout, -1, 12, 99} {
		synctest.Test(t, func(t *testing.T) {
			p := newTestPhone(t, true)
			p.toUs.send(no)
			p.want(t, fmt.Sprint(no), true, true)
			p.end()
		})
	}
}

// Both use their buttons as they like. Once they stop, each sees what the
// other one's camera does, and either camera can still be turned off and on.
// W4L_CALL_SEEDS works as for TestRandomCalls.
// One case is left, which nobody can tell from our side: our "on" and the
// phone's "off" pass each other, and the phone ignores ours.
func TestPhoneRandomCameras(t *testing.T) {
	first, last := seedsOf(t, 1, 300)
	for seed := first; seed <= last; seed++ {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := rand.New(rand.NewPCG(seed, 1))
				p := newTestPhone(t, r.IntN(2) == 0)
				if r.IntN(3) == 0 {
					p.answer = [][]int{{6, 4}, {4}, {5}, {7}, {}}[r.IntN(5)]
				}
				screen := newPhoneScreen(t, p)
				close(screen.hold)
				tap := func(what string, which any) {
					p.mu.Lock()
					defer p.mu.Unlock()
					p.note("our %s: %v", what, which)
				}
				for range 12 {
					on := r.IntN(2) == 0
					switch r.IntN(8) {
					case 0, 1, 2:
						tap("camera", on)
						setCamera(p.m, on)
					case 3:
						tap("screen", on)
						setScreen(p.m, on)
					case 4:
						id := fmt.Sprint("camera", r.IntN(3))
						tap("device", id)
						p.m.SetCameraDevice(id)
					default:
						p.camera(on)
					}
					time.Sleep([]time.Duration{0, phoneDelay / 2, phoneDelay, 3 * phoneDelay, time.Second, phoneWaits}[r.IntN(6)])
				}
				time.Sleep(videoAnswerTimeout + 2*phoneWaits)
				i := p.m.Info()
				p.mu.Lock()
				ours, mine, said, crossed := p.ours, p.mine, strings.Join(p.trace, "\n"), p.crossed
				p.mu.Unlock()
				if (i.CameraOn || i.Sharing) != (ours == 1) && !crossed || i.VideoActive != (mine == 1) || i.CameraStarting {
					t.Fatalf("we see our camera %v (starting %v), our screen %v, theirs %v; the phone sees ours %d, its own %d\n%s",
						i.CameraOn, i.CameraStarting, i.Sharing, i.VideoActive, ours, mine, said)
				}
				p.answer = []int{4, 1}
				setScreen(p.m, false)
				p.settle()
				p.ourCamera(t, false)
				p.camera(false)
				p.want(t, "then both off", false, false)
				p.ourCamera(t, true)
				p.want(t, "then ours on", true, true)
				if _, now := p.s.opens(); now != 1 || p.s.camerasMax > 1 {
					t.Fatalf("%d cameras open, %d at once", now, p.s.camerasMax)
				}
				p.end()
			})
		})
	}
}
