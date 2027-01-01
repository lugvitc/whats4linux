//go:build !race

package gtkui

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// camOps lists b's SetCallCamera calls.
func camOps(b *callTestBackend) []string {
	var out []string
	for _, op := range b.opList() {
		if strings.HasPrefix(op, "camera:") {
			out = append(out, op)
		}
	}
	return out
}

// camCard is what the card says and offers about our camera.
func camCard(u *ui) string {
	o := callTestOverlay(u)
	line, btn := "-", "-"
	if o.cameraLine.root.Visible() {
		line = o.cameraLine.text.Text()
	}
	if o.camera.btn.Visible() {
		btn = o.camera.btn.TooltipText()
		if on := o.camera.btn.HasCSSClass("on"); on != (btn == "Turn camera off") || o.camera.on.Visible() != on || o.camera.off.Visible() == on {
			failf("button %q: on look %v, icons on %v off %v", btn, on, o.camera.on.Visible(), o.camera.off.Visible())
		}
	}
	return line + " | " + btn
}

// camWait waits until the card says want.
func camWait(name, want string) uiStep {
	var last string
	var since time.Time
	return uiStep{name, func(u *ui) bool {
		got := camCard(u)
		if got == want {
			return true
		}
		if got != last {
			last, since = got, time.Now()
		}
		if time.Since(since) > 5*time.Second {
			failf("%s: card %q, want %q", name, got, want)
		}
		return false
	}}
}

func camCall(state string, mod func(*model.Call)) model.Call {
	c := model.Call{ID: "cam", PeerJID: callTestAlice, ChatJID: callTestAlice, Direction: model.CallOutgoing, State: state}
	if mod != nil {
		mod(&c)
	}
	return c
}

func camDo(name string, f func(u *ui)) uiStep {
	return uiStep{name, func(u *ui) bool { f(u); return true }}
}

const (
	camVoiceCard = "- | Turn camera on"
	camStarting  = "Turning your camera on… | Turn camera off"
	camLiveCard  = "Your camera is on | Turn camera off"
	camOffCard   = "Your camera is off. You can turn it on. | Turn camera on"
	camFailCard  = "Couldn't use your camera | Turn camera on"
)

// camSetup is the call UI on a scripted backend with an own clock; click
// presses the camera button a second after the last click.
func camSetup(t *testing.T) (b *callTestBackend, s *callTestSeams, said *[]string, click func(u *ui)) {
	isolateExtensions(t)
	registerCallExtensions()
	s = callTestInstall(t)
	said = new([]string)
	prev := callA11yAnnounce
	t.Cleanup(func() { callA11yAnnounce = prev })
	callA11yAnnounce = func(_ gtk.Widgetter, msg string) { *said = append(*said, msg) }
	b = newCallTestBackend()
	return b, s, said, func(u *ui) {
		s.now = s.now.Add(time.Second)
		callTestOverlay(u).camera.btn.Emit("clicked")
	}
}

// The camera button turns our camera on and off; a double click counts
// once and a request that runs is not repeated.
func TestCallCameraButton(t *testing.T) {
	b, s, said, click := camSetup(t)
	gate := make(chan struct{})
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("ring", func(u *ui) { b.emit(callTestRinging("cam", callTestAlice)) }),
		camWait("ringing: no button", "- | -"),
		camDo("active", func(u *ui) { b.emit(camCall(model.CallStateActive, nil)) }),
		camWait("voice call", camVoiceCard),
		camDo("turn on", func(u *ui) {
			b.setGate("camera:true", gate)
			click(u)
			callTestOverlay(u).camera.btn.Emit("clicked") // the second half of a double click
		}),
		camWait("opening", camStarting),
		camDo("open", func(u *ui) {
			if got := camOps(b); !slices.Equal(got, []string{"camera:true"}) {
				failf("requests %q", got)
			}
			close(gate)
		}),
		camWait("on", camLiveCard),
		camDo("turn off", func(u *ui) {
			if !callTestOverlay(u).cameraLine.root.HasCSSClass("live") {
				failf("nothing marks the camera as on")
			}
			click(u)
			s.now = s.now.Add(callDoubleClick / 2)
			callTestOverlay(u).camera.btn.Emit("clicked") // must not turn it on again
		}),
		camWait("off", camVoiceCard),
		camDo("requests", func(u *ui) {
			if got := camOps(b); !slices.Equal(got, []string{"camera:true", "camera:false"}) {
				failf("requests %q", got)
			}
			want := []string{"Turning your camera on…", "Your camera is on", "Turning your camera off…"}
			if got := slices.DeleteFunc(slices.Clone(*said), func(m string) bool { return !strings.Contains(m, "camera") }); !slices.Equal(got, want) {
				failf("announced %q, want %q", got, want)
			}
			if s.tickers != 1 {
				failf("%d timers in a voice call, want the duration's", s.tickers)
			}
		}),
	)...)
}

// Off does not wait for an on that still runs, and its result is ignored:
// the engine reports the on it called off as an error.
func TestCallCameraOffWhileOpening(t *testing.T) {
	b, _, _, click := camSetup(t)
	gate := make(chan struct{})
	b.setErr("camera:true", errors.New("turned off meanwhile"))
	b.setGate("camera:true", gate)
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("active", func(u *ui) { b.emit(camCall(model.CallStateActive, nil)) }),
		camWait("voice call", camVoiceCard),
		camDo("turn on", click),
		camWait("opening", camStarting),
		camDo("turn off", click),
		uiStep{"off sent while on runs", func(u *ui) bool { return b.count("camera:false") == 1 }},
		camWait("off", camVoiceCard),
		camDo("the on returns", func(u *ui) { close(gate) }),
		uiStep{"settled", func(u *ui) bool {
			s := callCtlOf(u.c.host()).cam
			return !s.stopping && s.run == 0
		}},
		sbStepPainted(5),
		camDo("silent", func(u *ui) {
			if got := camCard(u); got != camVoiceCard || callTestToast(u) != "" {
				failf("card %q, toast %q after a request the user called off", got, callTestToast(u))
			}
		}),
	)...)
}

// On again while the off still runs waits for it: the two never race.
func TestCallCameraOnAfterOff(t *testing.T) {
	b, _, _, click := camSetup(t)
	gate := make(chan struct{})
	b.setGate("camera:false", gate)
	live := camCall(model.CallStateActive, func(c *model.Call) { c.Video, c.CameraOn = true, true })
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("active", func(u *ui) { b.emit(live) }),
		camWait("on", camLiveCard),
		camDo("turn off", click),
		camWait("closing", "Turning your camera off… | Turn camera on"),
		camDo("turn on", click),
		uiStep{"queued", func(u *ui) bool {
			if got := camOps(b); !slices.Equal(got, []string{"camera:false"}) {
				failf("requests %q while the camera closes", got)
			}
			close(gate)
			return true
		}},
		uiStep{"on after off", func(u *ui) bool {
			return slices.Equal(camOps(b), []string{"camera:false", "camera:true"}) && camCard(u) == camLiveCard
		}},
	)...)
}

// What went wrong is said once, in the card, and the call goes on.
func TestCallCameraErrors(t *testing.T) {
	broken := errors.New("no such device")
	for _, c := range []struct {
		name  string
		err   error
		card  string
		toast string
	}{
		{"device", broken, camFailCard, ""},
		{"declined", fmt.Errorf("they said no: %w", model.ErrNotAllowed), "They didn't switch to video | Turn camera on", ""},
		{"unsupported", fmt.Errorf("x: %w", model.ErrUnsupported), camVoiceCard, "Calls aren't available"},
		{"offline", fmt.Errorf("x: %w", model.ErrOffline), camVoiceCard, "You're offline"},
	} {
		t.Run(c.name, func(t *testing.T) {
			b, _, said, click := camSetup(t)
			b.setErr("camera:true", c.err)
			runUISteps(t, b, Options{}, steps(
				stepLoaded,
				camDo("active", func(u *ui) { b.emit(camCall(model.CallStateActive, nil)) }),
				camWait("voice call", camVoiceCard),
				camDo("turn on", click),
				uiStep{"answered", func(u *ui) bool { return b.count("camera:true") == 1 && callCtlOf(u.c.host()).cam.run == 0 }},
				camWait("said", c.card),
				camDo("once", func(u *ui) {
					if got := callTestToast(u); got != c.toast {
						failf("toast %q, want %q", got, c.toast)
					}
					// Later states of the call do not say it again.
					n := len(*said)
					b.emit(camCall(model.CallStateActive, func(m *model.Call) { m.Muted = true }))
					callCtlOf(u.c.host()).render()
					if len(*said) != n {
						failf("announced again: %q", (*said)[n:])
					}
					if got := callTestButtons(callTestOverlay(u)); !slices.Equal(got, []string{"Hang up"}) {
						failf("buttons %q", got)
					}
					// The next try starts clean.
					b.setErr("camera:true", nil)
					click(u)
				}),
				camWait("works now", camLiveCard),
			)...)
		})
	}

	t.Run("off", func(t *testing.T) {
		b, _, _, click := camSetup(t)
		b.setErr("camera:false", broken)
		runUISteps(t, b, Options{}, steps(
			stepLoaded,
			camDo("active", func(u *ui) {
				b.emit(camCall(model.CallStateActive, func(c *model.Call) { c.Video, c.CameraOn = true, true }))
			}),
			camWait("on", camLiveCard),
			camDo("turn off", click),
			uiStep{"said", func(u *ui) bool { return callTestToast(u) == "Couldn't turn your camera off" }},
			camWait("still on", camLiveCard),
		)...)
	})
}

// The backend's own report of a broken camera, and a result that belongs
// to an earlier call.
func TestCallCameraLateResults(t *testing.T) {
	b, _, said, click := camSetup(t)
	gate := make(chan struct{})
	b.setGate("camera:true", gate)
	b.setErr("camera:true", errors.New("late"))
	next := func(st string, mod func(*model.Call)) model.Call {
		c := camCall(st, mod)
		c.ID = "cam2"
		return c
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("active", func(u *ui) { b.emit(camCall(model.CallStateActive, nil)) }),
		camWait("voice call", camVoiceCard),
		camDo("turn on", click),
		camWait("opening", camStarting),
		camDo("another call", func(u *ui) { b.emit(next(model.CallStateActive, nil)) }),
		camWait("its card", camVoiceCard),
		camDo("the first call's result", func(u *ui) { close(gate) }),
		sbStepPainted(5),
		camDo("ignored", func(u *ui) {
			if got := camCard(u); got != camVoiceCard || callTestToast(u) != "" {
				failf("card %q, toast %q", got, callTestToast(u))
			}
			b.emit(next(model.CallStateActive, func(c *model.Call) { c.Video, c.VideoActive, c.CameraError = true, true, true }))
		}),
		camWait("broken", camFailCard),
		camDo("again", func(u *ui) {
			b.emit(next(model.CallStateActive, func(c *model.Call) { c.Video, c.CameraError = true, true }))
		}),
		sbStepPainted(3),
		camDo("announced once", func(u *ui) {
			n := 0
			for _, m := range *said {
				if m == "Couldn't use your camera" {
					n++
				}
			}
			if n != 1 {
				failf("announced %d times: %q", n, *said)
			}
			b.emit(next(model.CallStateEnded, nil))
		}),
		camWait("ended", "- | -"),
	)...)
}

// The peer switching a voice call to video shows their picture and leaves
// our camera alone; the card says that it can be turned on.
func TestCallPeerUpgradeKeepsCameraOff(t *testing.T) {
	b, s, said, _ := camSetup(t)
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("active", func(u *ui) { b.emit(camCall(model.CallStateActive, nil)) }),
		camWait("voice call", camVoiceCard),
		camDo("upgrade", func(u *ui) {
			b.setFrame(callSheetFrame(64, 36))
			b.emit(camCall(model.CallStateActive, func(c *model.Call) { c.Video, c.VideoActive = true, true }))
		}),
		camWait("offered", camOffCard),
		uiStep{"their picture", func(u *ui) bool {
			s.every(callVideoPoll)
			return callTestOverlay(u).videoPic.Visible()
		}},
		camDo("our camera stayed off", func(u *ui) {
			if got := camOps(b); len(got) != 0 {
				failf("the peer's upgrade made us ask for the camera: %q", got)
			}
			if !slices.Contains(*said, "Alice turned their camera on") || !slices.Contains(*said, "Your camera is off. You can turn it on.") {
				failf("announced %q", *said)
			}
			if callTestOverlay(u).cameraLine.root.HasCSSClass("live") {
				failf("a camera that is off is marked as on")
			}
		}),
	)...)
}

// Hanging up with the keyboard never leaves the focus on the camera
// button, where a second key press would turn the camera on; turning it
// off stays possible.
func TestCallCameraAndHangUp(t *testing.T) {
	for _, on := range []bool{false, true} {
		t.Run(fmt.Sprintf("camera on %v", on), func(t *testing.T) { testCameraAndHangUp(t, on) })
	}
}

func testCameraAndHangUp(t *testing.T, on bool) {
	b, _, _, click := camSetup(t)
	gate := make(chan struct{})
	b.setGate("hangup", gate)
	focus := func(u *ui) *gtk.Button {
		o := callTestOverlay(u)
		for _, w := range []*gtk.Button{o.hangUp, o.camera.btn, o.mute.btn, o.chevron} {
			if f := u.window.Focus(); f != nil && sameWidget(f, w) {
				return w
			}
		}
		return nil
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("active", func(u *ui) {
			b.emit(camCall(model.CallStateActive, func(c *model.Call) { c.Video, c.CameraOn = on, on }))
		}),
		camWait("in the call", map[bool]string{false: camVoiceCard, true: camLiveCard}[on]),
		camDo("hang up", func(u *ui) {
			o := callTestOverlay(u)
			o.hangUp.GrabFocus()
			o.hangUp.Emit("clicked")
			if focus(u) == nil || focus(u) == o.camera.btn {
				failf("focus on %v while hanging up", focus(u))
			}
			if o.camera.btn.Sensitive() != on {
				failf("camera button usable while hanging up: %v, camera on: %v", o.camera.btn.Sensitive(), on)
			}
			b.emit(camCall(model.CallStateActive, func(c *model.Call) { c.Video, c.CameraOn = true, true }))
		}),
		camWait("camera on", camLiveCard),
		camDo("turn it off", func(u *ui) {
			if !callTestOverlay(u).camera.btn.Sensitive() {
				failf("the camera cannot be turned off while hanging up")
			}
			click(u)
		}),
		uiStep{"off", func(u *ui) bool { return slices.Equal(camOps(b), []string{"camera:false"}) }},
		camDo("done", func(u *ui) { close(gate) }),
		uiStep{"hung up", func(u *ui) bool { return !callCtlOf(u.c.host()).busy }},
	)...)
}

// While a full page covers the card, a note above the page says that the
// camera is on and turns it off with one click.
func TestCallCameraPillOverPages(t *testing.T) {
	b, _, _, _ := camSetup(t)
	pill := func(u *ui) *callCameraPill { return callCtlOf(u.c.host()).pill }
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("camera on", func(u *ui) {
			b.emit(camCall(model.CallStateActive, func(c *model.Call) { c.Video, c.VideoActive, c.CameraOn = true, true, true }))
		}),
		camWait("on", camLiveCard),
		camDo("cover", func(u *ui) {
			if pill(u).root.Visible() {
				failf("note shown beside the card")
			}
			if callTestOverlay(u).videoTick == nil {
				failf("video not polled while the card shows")
			}
			body := gtk.NewBox(gtk.OrientationVertical, 0)
			body.Append(gtk.NewLabel("a page"))
			u.c.host().ShowPage(FullPage{ID: "cover", Body: body, Fade: true})
		}),
		uiStep{"note shown", func(u *ui) bool { return pill(u).root.Mapped() }},
		camDo("turn off", func(u *ui) {
			if got := pill(u).text.Text(); got != "Your camera is on" {
				failf("note %q", got)
			}
			if callTestOverlay(u).videoTick != nil {
				failf("video polled behind a page")
			}
			btn := sbFirst(pill(u).root, sbWithClass("call-button"))
			if !btn.GrabFocus() {
				failf("the keyboard cannot reach the button")
			}
			btn.Activate()
		}),
		uiStep{"off", func(u *ui) bool {
			return slices.Equal(camOps(b), []string{"camera:false"}) && !pill(u).root.Visible()
		}},
		camDo("uncover", func(u *ui) { u.c.host().ClosePage("cover") }),
		uiStep{"polled again", func(u *ui) bool { return callTestOverlay(u).videoTick != nil }},
	)...)
}

// The whole way on the simulated backend, whose camera follows the real
// one's rules.
func TestCallCameraWithFakeBackend(t *testing.T) {
	newB := func(t *testing.T, scenario string) *fake.Backend {
		fb, err := fake.New(fake.Options{Scenario: scenario, Seed: 1, AvatarDir: t.TempDir(), MediaDir: t.TempDir(), StatusStep: 150 * time.Millisecond})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { fb.Close() })
		return fb
	}
	seams := func(t *testing.T) {
		isolateExtensions(t)
		registerCallExtensions()
		pRing := callRingLoop
		t.Cleanup(func() { callRingLoop = pRing })
		callRingLoop = func(*Host, soundKind, string) func() { return func() {} }
	}
	act := func(b callButton) uiStep {
		return camDo("act", func(u *ui) { callCtlOf(u.c.host()).act(b) })
	}
	press := camDo("camera button", func(u *ui) { callTestOverlay(u).camera.btn.Emit("clicked") })

	t.Run("answer", func(t *testing.T) {
		seams(t)
		b := newB(t, "m6-video-call")
		runUISteps(t, b, Options{}, steps(stepLoaded,
			camWait("rings", "Answering turns your camera on | -"), act(callAnswer),
			camWait("starts", camStarting), camWait("on", camLiveCard),
			camDo("their camera", func(u *ui) { b.SimulatePeerVideo(false) }),
			uiStep{"said", func(u *ui) bool { return callTestOverlay(u).videoHint.Text() == "Their camera is off" }},
			camWait("ours still on", camLiveCard),
			press, camWait("off", camOffCard), act(callHangUp), camWait("ended", "- | -"),
		)...)
	})
	t.Run("called off before it connects", func(t *testing.T) {
		seams(t)
		b := newB(t, "m6")
		runUISteps(t, b, Options{}, steps(stepLoaded,
			camDo("place", func(u *ui) {
				placeVideoCall(u.c.host(), model.Chat{ID: fake.M6CallPeerID, Kind: model.ChatDirect})
			}),
			camWait("waits", "Your camera turns on when the call connects | Turn camera off"),
			press, camWait("off", camOffCard),
			uiStep{"connected", func(u *ui) bool { return callCtlOf(u.c.host()).call.State == model.CallStateActive }},
			sbStepPainted(30),
			camWait("still off", camOffCard),
		)...)
		if c := b.CurrentCall(); c.CameraOn {
			t.Fatalf("camera on: %+v", c)
		}
	})
	t.Run("declined", func(t *testing.T) {
		seams(t)
		b := newB(t, "m6-call")
		b.SimulateSwitchDeclined(true)
		runUISteps(t, b, Options{}, steps(stepLoaded, camWait("rings", "- | -"), act(callAnswer),
			camWait("voice", camVoiceCard),
			uiStep{"connected", func(u *ui) bool { return callCtlOf(u.c.host()).call.State == model.CallStateActive }},
			press, camWait("asks", camStarting), camWait("declined", "They didn't switch to video | Turn camera on"),
		)...)
	})
	t.Run("broken", func(t *testing.T) {
		seams(t)
		b := newB(t, "m6-video-call")
		b.SimulateCameraFailure(true)
		runUISteps(t, b, Options{}, steps(stepLoaded, camWait("rings", "Answering turns your camera on | -"), act(callAnswer),
			camWait("starts", camStarting), camWait("broken", camFailCard),
			camDo("video goes on", func(u *ui) {
				if !callTestOverlay(u).videoBox.Visible() {
					failf("their video went away with our camera")
				}
			}),
		)...)
	})
}
