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

// screenTestBackend shares nothing: it writes down what it was asked.
type screenTestBackend struct {
	*callTestBackend
	cannot bool
}

func (b *screenTestBackend) SetCallScreen(id string, on bool) error {
	return b.on(id, fmt.Sprintf("screen:%v", on))
}
func (b *screenTestBackend) ShareWholeScreen(id string) error { return b.on(id, "screen:whole") }
func (b *screenTestBackend) CanShareScreen() bool             { return !b.cannot }

func (b *screenTestBackend) screenOps() []string {
	return slices.DeleteFunc(b.opList(), func(op string) bool { return !strings.HasPrefix(op, "screen:") })
}

// screenCard is what the card says and offers about shared screens.
func screenCard(u *ui) string {
	o := callTestOverlay(u)
	btn, lines := "-", []string{}
	if b := o.extras.button(callScreenID); b.Visible() {
		btn = b.TooltipText()
		if on := b.HasCSSClass("on"); on != (btn == "Stop sharing your screen") {
			failf("button %q looks on: %v", btn, on)
		}
	}
	for _, l := range o.extras.labels {
		if l.Visible() {
			lines = append(lines, l.Text())
		}
	}
	return strings.Join(append(lines, btn), " | ")
}

func screenWait(name, want string) uiStep {
	since := time.Time{}
	return uiStep{name, func(u *ui) bool {
		if since.IsZero() {
			since = time.Now()
		}
		got := screenCard(u)
		if got != want && time.Since(since) > 5*time.Second {
			failf("%s: card %q, want %q", name, got, want)
		}
		return got == want
	}}
}

func screenToast(want string) uiStep {
	return uiStep{"toast " + want, func(u *ui) bool { return callTestToast(u) == want }}
}

const (
	screenIdle     = "Share screen"
	screenStarting = "Starting to share your screen… | Stop sharing your screen"
	screenShared   = "Others in the call can see your screen | Stop sharing your screen"
)

// screenSetup is camSetup with the button of this file, which click presses.
func screenSetup(t *testing.T) (b *screenTestBackend, said *[]string, click func(u *ui)) {
	cb, s, said, _ := camSetup(t)
	registerCallScreen()
	return &screenTestBackend{callTestBackend: cb}, said, func(u *ui) {
		s.now = s.now.Add(time.Second)
		callTestOverlay(u).extras.button(callScreenID).Emit("clicked")
	}
}

func screenCall(mod func(*model.Call)) model.Call { return camCall(model.CallStateActive, mod) }

func sharing(c *model.Call) { c.Video, c.Sharing = true, true }

func TestCallScreenButton(t *testing.T) {
	b, said, click := screenSetup(t)
	gate := make(chan struct{})
	b.setGate("screen:true", gate)
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("ring", func(u *ui) { b.emit(callTestRinging("cam", callTestAlice)) }),
		screenWait("ringing: no button", "-"),
		camDo("active", func(u *ui) { b.emit(screenCall(nil)) }),
		screenWait("voice call", screenIdle),
		camDo("share", func(u *ui) {
			click(u)
			callTestOverlay(u).extras.button(callScreenID).Emit("clicked") // the second half of a double click
		}),
		screenWait("the user chooses", screenStarting),
		camDo("shown", func(u *ui) { close(gate); b.emit(screenCall(sharing)) }),
		screenWait("shared", screenShared),
		camDo("the camera has no place", func(u *ui) {
			o := callTestOverlay(u)
			if o.camera.btn.Sensitive() || o.cameraLine.root.Visible() {
				failf("camera button %v, line %v", o.camera.btn.Sensitive(), o.cameraLine.root.Visible())
			}
			o.camera.btn.Emit("clicked")
			if !o.extras.labels[0].HasCSSClass("warn") {
				failf("nothing marks the line")
			}
			click(u)
		}),
		uiStep{"asked to stop", func(u *ui) bool { return slices.Equal(b.screenOps(), []string{"screen:true", "screen:false"}) }},
		sbStepPainted(5),
		screenWait("shared until the backend says otherwise", screenShared),
		camDo("over", func(u *ui) { b.emit(screenCall(func(c *model.Call) { c.Video = true })) }),
		screenWait("not shared", screenIdle),
		camDo("the camera can come back", func(u *ui) {
			if !callTestOverlay(u).camera.btn.Sensitive() || len(camOps(b.callTestBackend)) != 0 {
				failf("camera button %v, requests %q", callTestOverlay(u).camera.btn.Sensitive(), camOps(b.callTestBackend))
			}
			if got := callTestToast(u); got != "" {
				failf("toast %q", got)
			}
			for _, line := range []string{"Starting to share your screen…", "Others in the call can see your screen"} {
				if !slices.Contains(*said, line) {
					failf("not read out: %q in %q", line, *said)
				}
			}
		}),
	)...)
}

// The camera that our screen took the place of comes on again by itself. The
// card says so before it is on, and one click calls it off.
func TestCallCameraAfterScreen(t *testing.T) {
	b, said, _ := screenSetup(t)
	video := func(mod func(*model.Call)) model.Call {
		return screenCall(func(c *model.Call) {
			c.Video = true
			if mod != nil {
				mod(c)
			}
		})
	}
	back := video(func(c *model.Call) { c.CameraStarting = true })
	click := func(u *ui) {
		callCtlOf(u.c.host()).cam.clicked = time.Time{}
		callTestOverlay(u).camera.btn.Emit("clicked")
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("camera on", func(u *ui) { b.emit(video(func(c *model.Call) { c.CameraOn = true })) }),
		camWait("on", camLiveCard),
		camDo("share", func(u *ui) { b.emit(video(sharing)) }),
		screenWait("shared", screenShared),
		camDo("over", func(u *ui) { b.emit(back) }),
		camWait("it comes back", camStarting),
		camDo("marked and read out", func(u *ui) {
			if !callTestOverlay(u).cameraLine.root.HasCSSClass("live") || !slices.Contains(*said, "Turning your camera on…") {
				failf("said %q", *said)
			}
			if ops := camOps(b.callTestBackend); len(ops) != 0 {
				failf("the UI turned it on: %q", ops)
			}
			b.emit(video(func(c *model.Call) { c.CameraOn = true }))
		}),
		camWait("on again", camLiveCard),
		camDo("once more", func(u *ui) { b.emit(back) }),
		camWait("it comes back again", camStarting),
		camDo("no, thanks", click),
		camWait("called off", camOffCard),
		camDo("asked once", func(u *ui) {
			if ops := camOps(b.callTestBackend); !slices.Equal(ops, []string{"camera:false"}) {
				failf("requests %q", ops)
			}
			b.emit(video(nil))
		}),
		sbStepPainted(3),
		camWait("off", camOffCard),
	)...)
}

func TestCallScreenOffered(t *testing.T) {
	group := func(video bool) func(*model.Call) {
		return func(c *model.Call) { c.Video, c.Group = video, &model.CallGroup{JID: "1@g.us"} }
	}
	b, _, click := screenSetup(t)
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("connecting", func(u *ui) { b.emit(camCall(model.CallStateConnecting, nil)) }),
		screenWait("not yet", "-"),
		camDo("it can always be stopped", func(u *ui) { b.emit(camCall(model.CallStateConnecting, sharing)) }),
		screenWait("offered while it is on", screenShared),
		camDo("group voice call", func(u *ui) { b.emit(screenCall(group(false))) }),
		screenWait("no pictures in it", "-"),
		camDo("click all the same", click),
		camDo("group video call", func(u *ui) { b.emit(screenCall(group(true))) }),
		screenWait("offered", screenIdle),
		camDo("a system without", func(u *ui) { b.cannot = true; b.emit(screenCall(nil)) }),
		screenWait("not offered", "-"),
		camDo("nothing asked for", func(u *ui) {
			if ops := b.screenOps(); len(ops) != 0 {
				failf("requests %q", ops)
			}
		}),
	)...)

	t.Run("no capability", func(t *testing.T) {
		b, _, _, _ := camSetup(t)
		registerCallScreen()
		runUISteps(t, b, Options{}, steps(
			stepLoaded,
			camDo("active", func(u *ui) { b.emit(screenCall(nil)) }),
			camWait("shown", camVoiceCard),
			screenWait("not offered", "-"),
			camDo("click", func(u *ui) {
				ctl := callCtlOf(u.c.host())
				ctl.toggleScreen()
				ctl.stopScreen()
				ctl.askForScreen()
				if screenDialog(u) != nil {
					failf("asks for nothing")
				}
			}),
		)...)
	})
}

func TestCallScreenResults(t *testing.T) {
	odd := errors.New("broken pipe")
	for _, c := range []struct {
		name  string
		err   error
		video bool
		toast string
	}{
		{"nothing chosen", fmt.Errorf("x: %w", model.ErrScreenCancelled), false, ""},
		{"no plugin", fmt.Errorf("x: %w", model.ErrScreenPlugin), false, "To share your screen, install the PipeWire plugin for GStreamer"},
		{"no way", fmt.Errorf("x: %w", model.ErrUnsupported), false, "Your screen can't be shared on this system"},
		{"offline", fmt.Errorf("x: %w", model.ErrOffline), true, "You're offline"},
		{"they want no video", fmt.Errorf("x: %w", model.ErrNotAllowed), false, "They didn't switch to video"},
		{"not now", fmt.Errorf("x: %w", model.ErrNotAllowed), true, "Couldn't share your screen"},
		{"broken", odd, true, "Couldn't share your screen"},
	} {
		t.Run(c.name, func(t *testing.T) {
			b, _, click := screenSetup(t)
			b.setErr("screen:true", c.err)
			runUISteps(t, b, Options{}, steps(
				stepLoaded,
				camDo("active", func(u *ui) { b.emit(screenCall(func(m *model.Call) { m.Video = c.video })) }),
				screenWait("idle", screenIdle),
				camDo("share", click),
				uiStep{"answered", func(u *ui) bool { return len(b.screenOps()) == 1 && callCtlOf(u.c.host()).screen.run == 0 }},
				screenWait("not shared", screenIdle),
				screenToast(c.toast),
				camDo("the next try starts clean", func(u *ui) { b.setErr("screen:true", nil); click(u) }),
				screenWait("again", screenStarting), // until the event says more
				camDo("shown", func(u *ui) { b.emit(screenCall(sharing)) }),
				screenWait("shared", screenShared),
			)...)
		})
	}

	t.Run("stop fails", func(t *testing.T) {
		b, _, click := screenSetup(t)
		b.setErr("screen:false", odd)
		runUISteps(t, b, Options{}, steps(
			stepLoaded,
			camDo("shared", func(u *ui) { b.emit(screenCall(sharing)) }),
			screenWait("shared", screenShared),
			camDo("stop", click),
			screenToast("Couldn't stop sharing your screen"),
			screenWait("still shared", screenShared),
		)...)
	})
}

// It ends without the user's doing here: the system's own control, a program
// that dies, the others who want no more video. The end of the call is no news.
func TestCallScreenEndsByItself(t *testing.T) {
	b, _, _ := screenSetup(t)
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("shared", func(u *ui) { b.emit(screenCall(sharing)) }),
		screenWait("shared", screenShared),
		camDo("the call ends", func(u *ui) { b.emit(camCall(model.CallStateEnded, func(c *model.Call) { c.Video = true })) }),
		screenWait("ended", "-"),
		camDo("another", func(u *ui) {
			if got := callTestToast(u); got != "" {
				failf("toast %q", got)
			}
			b.emit(screenCall(func(c *model.Call) { sharing(c); c.ID = "cam2" }))
		}),
		screenWait("shared", screenShared),
		camDo("gone", func(u *ui) { b.emit(screenCall(func(c *model.Call) { c.ID = "cam2" })) }),
		screenToast("Your screen is no longer shared"),
		screenWait("not shared", screenIdle),
	)...)
}

func TestCallScreenLateResults(t *testing.T) {
	t.Run("stopped while choosing", func(t *testing.T) {
		b, _, click := screenSetup(t)
		gate := make(chan struct{})
		b.setGate("screen:true", gate)
		b.setErr("screen:true", errors.New("late"))
		runUISteps(t, b, Options{}, steps(
			stepLoaded,
			camDo("active", func(u *ui) { b.emit(screenCall(nil)) }),
			screenWait("idle", screenIdle),
			camDo("share", click),
			screenWait("choosing", screenStarting),
			camDo("not after all", click),
			screenWait("idle again", screenIdle),
			uiStep{"told", func(u *ui) bool { return slices.Equal(b.screenOps(), []string{"screen:true", "screen:false"}) }},
			camDo("share once more", click),
			screenWait("choosing again", screenStarting),
			camDo("the results", func(u *ui) { close(gate) }), // only the second one counts
			screenToast("Couldn't share your screen"),
			screenWait("idle at last", screenIdle),
		)...)
	})
	for _, how := range []string{"another call", "ended", "logout", "hanging up"} {
		t.Run(how, func(t *testing.T) {
			b, _, click := screenSetup(t)
			gate := make(chan struct{})
			b.setGate("screen:true", gate)
			b.setErr("screen:true", errors.New("late"))
			want := "-"
			runUISteps(t, b, Options{}, steps(
				stepLoaded,
				camDo("active", func(u *ui) { b.emit(screenCall(nil)) }),
				screenWait("idle", screenIdle),
				camDo("share", click),
				screenWait("choosing", screenStarting),
				camDo(how, func(u *ui) {
					ctl := callCtlOf(u.c.host())
					switch how {
					case "another call":
						want = screenIdle
						b.emit(screenCall(func(c *model.Call) { c.ID = "cam2" }))
					case "ended":
						b.emit(camCall(model.CallStateEnded, nil))
					case "logout":
						ctl.reset()
					case "hanging up":
						want = screenIdle
						ctl.busy = true
						click(u) // stops it
						click(u) // too late to start another
						ctl.busy = false
					}
				}),
				uiStep{"settled", func(u *ui) bool { return screenCard(u) == want }},
				camDo("the result", func(u *ui) { close(gate) }),
				sbStepPainted(5),
				camDo("ignored", func(u *ui) {
					if got := callTestToast(u); got != "" || screenCard(u) != want {
						failf("toast %q, card %q", got, screenCard(u))
					}
					if n := b.count("screen:true"); n != 1 {
						failf("asked to share %d times", n)
					}
				}),
			)...)
		})
	}
}

// The camera that was just opening makes room: that is no failure of it.
func TestCallScreenReplacesTheOpeningCamera(t *testing.T) {
	b, _, click := screenSetup(t)
	gate := make(chan struct{})
	b.setGate("camera:true", gate)
	b.setErr("camera:true", errors.New("the camera was turned off"))
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("active", func(u *ui) { b.emit(screenCall(nil)) }),
		screenWait("idle", screenIdle),
		camDo("both", func(u *ui) {
			callTestOverlay(u).camera.btn.Emit("clicked")
			click(u)
		}),
		screenWait("choosing", screenStarting),
		camDo("shown", func(u *ui) { b.emit(screenCall(sharing)) }),
		screenWait("shared", screenShared),
		camDo("the camera's result", func(u *ui) { close(gate) }),
		uiStep{"answered", func(u *ui) bool { return callCtlOf(u.c.host()).cam.run == 0 }},
		camDo("over", func(u *ui) { b.emit(screenCall(func(c *model.Call) { c.Video, c.CameraOn = true, true })) }),
		camWait("the camera is back", camLiveCard),
		camDo("off", func(u *ui) { b.emit(screenCall(func(c *model.Call) { c.Video = true })) }),
		camWait("nothing failed", camOffCard),
	)...)
}

func screenDialog(u *ui) *confirmDialog { return hubOf(u.c.host()).confirm }

// Where the system asks nobody, we do, every time.
func TestCallScreenAsks(t *testing.T) {
	b, _, click := screenSetup(t)
	b.setErr("screen:true", fmt.Errorf("x: %w", model.ErrAskForScreen))
	open := uiStep{"asked", func(u *ui) bool { return screenDialog(u) != nil }}
	closed := uiStep{"closed", func(u *ui) bool { return screenDialog(u) == nil }}
	asked := func(want ...string) uiStep {
		return camDo("requests", func(u *ui) {
			if got := b.screenOps(); !slices.Equal(got, want) {
				failf("requests %q, want %q", got, want)
			}
		})
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("active", func(u *ui) { b.emit(screenCall(nil)) }),
		screenWait("idle", screenIdle),
		camDo("share", click), open,
		camDo("no", func(u *ui) {
			d := screenDialog(u)
			if d.spec.Title != "Share your whole screen?" || !strings.Contains(d.spec.Body, "everything") || d.defaultButton() != d.cancel {
				failf("question %+v", d.spec)
			}
			d.cancel.Emit("clicked")
		}),
		closed, sbStepPainted(3), asked("screen:true"),
		screenWait("idle", screenIdle),

		camDo("again", click), open,
		camDo("the call ends", func(u *ui) { b.emit(camCall(model.CallStateEnded, nil)) }),
		closed, asked("screen:true", "screen:true"),

		camDo("the next call", func(u *ui) { b.emit(screenCall(func(c *model.Call) { c.ID = "cam2" })) }),
		screenWait("idle", screenIdle),
		camDo("share", click), open,
		camDo("yes", func(u *ui) { screenDialog(u).confirm.Emit("clicked") }),
		closed,
		screenWait("starting", screenStarting),
		camDo("shown", func(u *ui) { b.emit(screenCall(func(c *model.Call) { sharing(c); c.ID = "cam2" })) }),
		screenWait("shared", screenShared),
		asked("screen:true", "screen:true", "screen:true", "screen:whole"),
	)...)
}

func TestCallScreenPillOverPages(t *testing.T) {
	b, _, _ := screenSetup(t)
	pill := func(u *ui) *callCameraPill { return callCtlOf(u.c.host()).screenPill }
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("shared", func(u *ui) { b.emit(screenCall(sharing)) }),
		screenWait("shared", screenShared),
		camDo("cover", func(u *ui) {
			if pill(u).root.Visible() {
				failf("note shown beside the card")
			}
			body := gtk.NewBox(gtk.OrientationVertical, 0)
			body.Append(gtk.NewLabel("a page"))
			u.c.host().ShowPage(FullPage{ID: "cover", Body: body, Fade: true})
		}),
		uiStep{"note shown", func(u *ui) bool { return pill(u).root.Mapped() }},
		camDo("stop", func(u *ui) {
			if got := pill(u).text.Text(); got != "Others in the call can see your screen" || callCtlOf(u.c.host()).pill.root.Visible() {
				failf("note %q, the camera's too: %v", got, callCtlOf(u.c.host()).pill.root.Visible())
			}
			btn := sbFirst(pill(u).root, sbWithClass("call-button"))
			if !btn.GrabFocus() {
				failf("the keyboard cannot reach the button")
			}
			btn.Activate()
		}),
		uiStep{"told", func(u *ui) bool { return slices.Equal(b.screenOps(), []string{"screen:false"}) }},
		camDo("over", func(u *ui) { b.emit(screenCall(func(c *model.Call) { c.Video = true })) }),
		uiStep{"gone", func(u *ui) bool { return !pill(u).root.Visible() }},
	)...)
}

// A name without a space does not make the sidebar wider.
func TestCallScreenLongName(t *testing.T) {
	b, _, _ := screenSetup(t)
	width := 0
	measure := func(u *ui) int {
		w, _, _, _ := callTestOverlay(u).root.Measure(gtk.OrientationHorizontal, -1)
		return w
	}
	long := model.CallPerson{ID: "1", Name: strings.Repeat("Donaudampfschiff", 12), State: model.CallPersonJoined, Sharing: true}
	group := func(share bool) model.Call {
		return screenCall(func(c *model.Call) {
			p := long
			p.Sharing = share
			c.Video, c.Group = true, &model.CallGroup{JID: "1@g.us", People: []model.CallPerson{p}}
		})
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("group call", func(u *ui) { b.emit(group(false)) }),
		screenWait("idle", screenIdle),
		camDo("shares", func(u *ui) { width = measure(u); b.emit(group(true)) }),
		screenWait("said", long.Name+" shares their screen | Share screen"),
		camDo("no wider", func(u *ui) {
			if got := measure(u); got > width {
				failf("%d px wide, was %d", got, width)
			}
		}),
	)...)
}

// However low the window is, sharing can be stopped in it.
func TestCallScreenButtonInALowWindow(t *testing.T) {
	t.Setenv("W4L_TEST_WINDOW", "701x498")
	b := newCallSheetBackend(t)
	call := model.Call{PeerJID: fake.M6CallPeerID, ChatJID: fake.M6CallPeerID, State: model.CallStateActive, Direction: model.CallIncoming,
		Video: true, VideoActive: true, Sharing: true, PeerSharing: true}
	seen := func(u *ui) bool {
		o := callTestOverlay(u)
		btn := o.extras.button(callScreenID)
		box, ok := btn.ComputeBounds(u.window)
		return ok && btn.Mapped() && box.Y() > 0 && box.Y()+box.Height() < 498
	}
	all := steps(patient(stepLoaded, 3), stepOpenSlow(fake.M6CallPeerID))
	for i, pc := range []int{100, 80} {
		all = append(all, sbStepScale(pc)...)
		all = append(all, camDo("share", func(u *ui) {
			callSheetShow(u, b, callSheetState{call: call, frame: [2]int{1280, 720}}, fmt.Sprint("low", pc), uint64(i+1))
		}), uiStep{fmt.Sprint("on screen at ", pc), seen})
	}
	all = append(all, stepCallDevices(true)...)
	all = append(all, stepCallDevices(false)...)
	all = append(all, uiStep{"on screen again", seen}, camDo("not shared", func(u *ui) {
		call.Sharing = false
		callSheetShow(u, b, callSheetState{call: call}, "low80", 9)
		if h, _, _, _ := callTestOverlay(u).actions.Measure(gtk.OrientationVertical, -1); h != 0 {
			failf("the row keeps %d px", h)
		}
	}))
	runUISteps(t, b, Options{}, append(all, sbStepScale(100)...)...)
}

// The whole way on the simulated backend.
func TestCallScreenWithFakeBackend(t *testing.T) {
	_, _, click := screenSetup(t)
	b, err := fake.New(fake.Options{Scenario: "m6-video-call", Seed: 1, AvatarDir: t.TempDir(), MediaDir: t.TempDir(), StatusStep: 150 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	runUISteps(t, b, Options{}, steps(stepLoaded,
		screenWait("rings", "-"),
		camDo("answer", func(u *ui) { callCtlOf(u.c.host()).act(callAnswer) }),
		camWait("camera on", camLiveCard),
		camDo("nothing chosen", func(u *ui) { b.SimulateScreenRefused(true); click(u) }),
		screenWait("choosing", screenStarting), screenWait("idle", screenIdle), camWait("camera still on", camLiveCard),
		camDo("share", func(u *ui) { b.SimulateScreenRefused(false); click(u) }),
		screenWait("shared", screenShared), camWait("no camera", "- | Turn camera on"),
		camDo("they share too", func(u *ui) { b.SimulateScreenShare("", true) }),
		uiStep{"said", func(u *ui) bool { return strings.Contains(screenCard(u), " shares their screen | ") }},
		camDo("stop", func(u *ui) { b.SimulateScreenShare("", false); click(u) }),
		screenWait("idle", screenIdle), camWait("camera back", camLiveCard),
		camDo("not our dialog", func(u *ui) { b.SimulateNoScreenDialog(true); click(u) }),
		uiStep{"asked", func(u *ui) bool { return screenDialog(u) != nil }},
		camDo("yes", func(u *ui) { screenDialog(u).confirm.Emit("clicked") }),
		screenWait("shared", screenShared),
		camDo("the system's control", func(u *ui) { b.SimulateScreenEnded() }),
		screenToast("Your screen is no longer shared"),
		camDo("hang up", func(u *ui) { callCtlOf(u.c.host()).act(callHangUp) }),
		screenWait("ended", "-"),
	)...)
}
