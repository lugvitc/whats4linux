// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

// windowTestBackend is the scripted backend that can make more pictures.
type windowTestBackend struct{ *groupTestBackend }

func (b windowTestBackend) SetCallPictures(id string, n int) error {
	return b.on(id, fmt.Sprintf("pictures:%d", n))
}

func windowTestSetup(t *testing.T) (windowTestBackend, *callTestSeams) {
	b, s, _ := groupTestSetup(t, 0)
	return windowTestBackend{b}, s
}

// windowTestCall is a running group video call: as in TestCallWindowPeople,
// "a" has a camera on, "a-" none, "a!" one that breaks.
func windowTestCall(people ...string) model.Call {
	c := camCall(model.CallStateActive, func(c *model.Call) { c.Video, c.VideoActive = true, true })
	c.ChatJID, c.PeerJID, c.Name = groupTestID, groupTestID, "Friends"
	c.Group = &model.CallGroup{JID: groupTestID}
	for _, s := range people {
		c.Group.People = append(c.Group.People, model.CallPerson{ID: s[:1], JID: "4917" + s[:1] + "@s.whatsapp.net", Name: "Person " + s[:1],
			State: model.CallPersonJoined, Video: !strings.HasSuffix(s, "-"), VideoError: strings.HasSuffix(s, "!")})
	}
	return c
}

func windowTestOf(u *ui) *callWindow { return callCtlOf(u.c.host()).win }

// windowTestSays is what the window shows: "[…]" is a picture, "(…)" an avatar.
func windowTestSays(u *ui) string {
	w := windowTestOf(u)
	if w == nil {
		return "shut"
	}
	var out []string
	for _, t := range w.tiles {
		pic, face := t.pic.Visible(), gtk.BaseWidget(t.avatar.Root).Visible()
		switch s := t.under.Text(); {
		case pic && !face:
			out = append(out, "["+s+"]")
		case face && !pic:
			out = append(out, "("+s+")")
		default:
			out = append(out, fmt.Sprintf("%s: picture %v, avatar %v", s, pic, face))
		}
	}
	if w.more.Visible() {
		out = append(out, w.more.Text())
	}
	return strings.Join(out, " ")
}

func windowTestWait(s *callTestSeams, name, want string) uiStep {
	var last string
	var since time.Time
	return uiStep{name, func(u *ui) bool {
		s.every(callVideoPoll)
		got := windowTestSays(u)
		if got != last {
			last, since = got, time.Now()
		}
		if got != want && time.Since(since) > 5*time.Second {
			failf("%s: %q, want %q", name, got, want)
		}
		return got == want
	}}
}

// windowTestOpen presses the card's button, once the card shows a call.
func windowTestOpen() []uiStep {
	return steps(uiStep{"the button", func(u *ui) bool {
		btn := callTestOverlay(u).extras.button("call.window")
		if btn == nil {
			failf("the card has no button for the window")
			return false
		}
		if !btn.IsVisible() {
			return false
		}
		btn.Emit("clicked")
		return true
	}}, uiStep{"open", func(u *ui) bool { return windowTestOf(u) != nil && windowTestOf(u).seen() }})
}

func windowTestTicks(s *callTestSeams, d time.Duration) int {
	n := 0
	for _, e := range s.everies {
		if e.d == d && !e.stopped {
			n++
		}
	}
	return n
}

// The window has the pictures of a call between two instead of the card, and
// closing it gives them back.
func TestCallWindowOfTwo(t *testing.T) {
	b, s := windowTestSetup(t)
	video := func(mod func(*model.Call)) model.Call {
		return camCall(model.CallStateActive, func(c *model.Call) {
			c.Video, c.VideoActive = true, true
			if mod != nil {
				mod(c)
			}
		})
	}
	name := ""
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("a voice call", func(u *ui) { b.emit(camCall(model.CallStateActive, nil)) }),
		uiStep{"has no window", func(u *ui) bool {
			o := callTestOverlay(u)
			return o.root.IsVisible() && !o.extras.button("call.window").Visible()
		}},
		camDo("video", func(u *ui) { b.setFrame(callSheetFrame(64, 48)); b.emit(video(nil)) }),
		uiStep{"on the card", func(u *ui) bool { return callTestOverlay(u).videoPic.Visible() }},
		windowTestOpen(),
		camDo("the card has none", func(u *ui) {
			o := callTestOverlay(u)
			name = o.name.Text()
			w := windowTestOf(u)
			if o.videoBox.Visible() || o.hasFrame || o.videoTick != nil || !o.root.Visible() {
				failf("the card still shows the picture")
			}
			if got := w.win.Title(); got != name || got == "" {
				failf("title %q, card %q", got, name)
			}
			if got := windowTestSays(u); got != "["+name+"]" {
				failf("%q", got)
			}
			if n := windowTestTicks(s, callVideoPoll); n != 1 {
				failf("%d polls", n)
			}
			o.setDevicesOpen(true) // must not bring the card's note back
			o.setDevicesOpen(false)
			if o.videoBox.Visible() {
				failf("the card shows a note")
			}
			first := w.win
			o.extras.button("call.window").Emit("clicked")
			if windowTestOf(u).win != first {
				failf("a second window")
			}
		}),
		camDo("camera off", func(u *ui) { b.emit(video(func(c *model.Call) { c.VideoActive = false })) }),
		uiStep{"it says so", func(u *ui) bool { return windowTestSays(u) == "("+name+" · Their camera is off)" }},
		camDo("nothing to ask for", func(u *ui) {
			if n := windowTestTicks(s, callVideoPoll); n != 0 {
				failf("%d polls", n)
			}
			b.setFrame(model.VideoFrame{Data: []byte{1}, Width: 9, Height: 9}) // damaged
			b.emit(video(nil))
		}),
		uiStep{"on again", func(u *ui) bool { return windowTestSays(u) == "("+name+" · Starting video…)" }},
		camDo("too late", func(u *ui) { s.now = s.now.Add(callVideoLate); s.every(callVideoPoll) }),
		uiStep{"it says so too", func(u *ui) bool { return windowTestSays(u) == "("+name+" · Can't show their video)" }},
		camDo("but it comes", func(u *ui) { b.setFrame(callSheetFrame(48, 64)); s.every(callVideoPoll) }),
		uiStep{"a picture", func(u *ui) bool { return windowTestSays(u) == "["+name+"]" }},
		camDo("broken", func(u *ui) { b.emit(video(func(c *model.Call) { c.VideoError = true })) }),
		uiStep{"it says that", func(u *ui) bool { return windowTestSays(u) == "("+name+" · Can't show their video)" }},
		camDo("works", func(u *ui) { b.setFrame(callSheetFrame(48, 64)); b.emit(video(nil)) }),
		uiStep{"again", func(u *ui) bool { return windowTestSays(u) == "["+name+"]" }},
		camDo("shut", func(u *ui) { windowTestOf(u).win.Close() }),
		uiStep{"back on the card", func(u *ui) bool { return windowTestSays(u) == "shut" && callTestOverlay(u).videoPic.Visible() }},
		camDo("the call goes on", func(u *ui) {
			callCtlOf(u.c.host()).closeWindow() // once more
			if n := b.count("hangup"); n != 0 || !callInProgress(callCtlOf(u.c.host()).call) {
				failf("closing the window hung up")
			}
			for _, o := range b.opList() {
				if strings.HasPrefix(o, "pictures:") || strings.HasPrefix(o, "camera:") {
					failf("asked for %s in a call between two", o)
				}
			}
		}),
		windowTestOpen(),
		camDo("over", func(u *ui) { b.emit(callTestWith(video(nil), model.CallStateEnded)) }),
		windowTestWait(s, "closes with the call", "shut"),
		camDo("a call that is over", func(u *ui) {
			ctl := callCtlOf(u.c.host())
			ctl.openWindow(ctl.shown)
			ctl.openWindow(model.Call{ID: "another"})
			if ctl.win != nil {
				failf("a window for a call that is over")
			}
			if n := windowTestTicks(s, callVideoPoll) + windowTestTicks(s, time.Second); n != 0 {
				failf("%d timers left", n)
			}
		}),
	)...)
}

// In a group the window shows up to nine people, and has their pictures made.
func TestCallWindowOfGroup(t *testing.T) {
	b, s := windowTestSetup(t)
	for _, id := range strings.Split("abcdefghijkl", "") {
		b.show(id, callSheetFrame(64, 48))
	}
	pictures := func(want ...string) uiStep {
		return uiStep{"told to make " + strings.Join(want, ", "), func(u *ui) bool {
			var got []string
			for _, o := range b.opList() {
				if n, ok := strings.CutPrefix(o, "pictures:"); ok {
					got = append(got, n)
				}
			}
			if len(got) > len(want) {
				failf("told to make %v, want %v", got, want)
			}
			return slices.Equal(got, want)
		}}
	}
	gate := make(chan struct{})
	tiles := func(n int) uiStep {
		return uiStep{fmt.Sprintf("%d tiles on the card", n), func(u *ui) bool {
			return len(callTestOverlay(u).people.tiles) == n && callTestOverlay(u).people.tileBox.Visible() == (n > 0)
		}}
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("two cameras", func(u *ui) { b.emit(windowTestCall("a", "b-", "c")) }),
		tiles(2), windowTestOpen(),
		windowTestWait(s, "three people", "[Person a] [Person c] (Person b)"), tiles(0), pictures("9"),
		camDo("one turns it on, one off", func(u *ui) { b.emit(windowTestCall("a-", "b", "c", "d!")) }),
		windowTestWait(s, "nobody moves", "(Person a) [Person c] [Person b] (Person d · Can't show their video)"),
		camDo("a crowd", func(u *ui) {
			b.show("a", callSheetFrame(64, 48))
			b.show("d", callSheetFrame(64, 48))
			b.emit(windowTestCall("a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k", "l"))
		}),
		windowTestWait(s, "nine and three", "[Person a] [Person c] [Person b] [Person d] [Person e] [Person f] [Person g] [Person h] [Person i] +3"),
		camDo("what more means", func(u *ui) {
			w := windowTestOf(u)
			if got := w.more.TooltipText(); got != "3 more people have their camera on" {
				failf("%q", got)
			}
			if got := w.win.Title(); got != callTestOverlay(u).name.Text() {
				failf("title %q", got)
			}
		}),
		camDo("everybody but one goes", func(u *ui) { b.emit(windowTestCall("d")) }),
		windowTestWait(s, "one", "[Person d]"),
		camDo("alone", func(u *ui) { b.emit(windowTestCall()) }),
		windowTestWait(s, "nobody", ""),
		camDo("nothing to ask for", func(u *ui) {
			if got := windowTestOf(u).status.Text(); !strings.HasPrefix(got, "Waiting for others") {
				failf("%q", got)
			}
			if n := windowTestTicks(s, callVideoPoll); n > 1 { // the card's poll is not its own
				failf("%d polls", n)
			}
			b.emit(windowTestCall("a", "b"))
			b.setGate("pictures:4", gate)
		}),
		windowTestWait(s, "two", "[Person a] [Person b]"),
		camDo("shut", func(u *ui) { callCtlOf(u.c.host()).closeWindow() }),
		tiles(2), pictures("9", "4"),
		windowTestOpen(), // while the backend still takes pictures away
		camDo("and shut", func(u *ui) { callCtlOf(u.c.host()).closeWindow() }),
		windowTestOpen(),
		pictures("9", "4"), // one at a time
		camDo("done", func(u *ui) { b.setErr("pictures:9", errors.New("no")); close(gate) }),
		pictures("9", "4", "9"), // the last word; that it failed is no reason to go on
		camDo("another call", func(u *ui) {
			c := windowTestCall("a")
			c.ID = "next"
			b.emit(c)
		}),
		windowTestWait(s, "has no window", "shut"), sbStepPainted(3), pictures("9", "4", "9"),
	)...)
}

// The buttons do what the card's do, and the lines say what we do.
func TestCallWindowControls(t *testing.T) {
	b, s := windowTestSetup(t)
	call := windowTestCall("a")
	says := func(long, own string) uiStep {
		return uiStep{own, func(u *ui) bool {
			w := windowTestOf(u)
			return w.status.Text() == "2 in the call · "+long && w.own.Text() == own && w.own.Visible()
		}}
	}
	press := func(which func(*callWindow) *gtk.Button) uiStep {
		return camDo("press", func(u *ui) {
			s.now = s.now.Add(time.Second)
			which(windowTestOf(u)).Emit("clicked")
		})
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("active", func(u *ui) { b.emit(call) }),
		windowTestOpen(),
		says("0:00", "Your camera is off. You can turn it on."),
		press(func(w *callWindow) *gtk.Button { return w.mute.btn }),
		says("0:01", "You're muted · Your camera is off. You can turn it on."),
		camDo("a minute later", func(u *ui) {
			w := windowTestOf(u)
			if w.mute.btn.TooltipText() != "Unmute" || w.mute.on.Visible() || w.camera.on.Visible() || w.camera.btn.HasCSSClass("on") {
				failf("mute %q, camera %q", w.mute.btn.TooltipText(), w.camera.btn.TooltipText())
			}
			s.now = s.now.Add(59 * time.Second)
			s.every(time.Second)
		}),
		press(func(w *callWindow) *gtk.Button { return w.camera.btn }),
		says("1:01", "You're muted · Your camera is on"),
		camDo("on the card too", func(u *ui) {
			w, o := windowTestOf(u), callTestOverlay(u)
			if !w.camera.btn.HasCSSClass("on") || w.camera.btn.TooltipText() != o.camera.btn.TooltipText() || !o.call.CameraOn {
				failf("the card says %q", o.camera.btn.TooltipText())
			}
			b.setGate("camera:false", make(chan struct{}))
		}),
		camDo("no microphone", func(u *ui) {
			c := call
			c.MicError, c.Muted = true, true
			c.Video = false // a voice call for a moment: no camera then
			b.emit(c)
		}),
		uiStep{"it says so", func(u *ui) bool {
			w := windowTestOf(u)
			return w.own.Text() == "No microphone works: others can't hear you" && !w.camera.btn.Visible()
		}},
		camDo("a voice chat", func(u *ui) {
			c := call
			c.Group = &model.CallGroup{JID: groupTestID, VoiceChat: true, People: call.Group.People}
			b.emit(c)
		}),
		uiStep{"is left", func(u *ui) bool { return windowTestOf(u).hangUp.Label() == "Leave" }},
		camDo("hang up is slow", func(u *ui) { b.setGate("hangup", make(chan struct{})) }),
		press(func(w *callWindow) *gtk.Button { return w.hangUp }),
		uiStep{"asked", func(u *ui) bool { return b.count("hangup") == 1 }},
		camDo("busy", func(u *ui) {
			if w := windowTestOf(u); w == nil || w.hangUp.Sensitive() || w.mute.btn.Sensitive() {
				failf("the buttons can be pressed while it hangs up")
			}
		}),
	)...)
}

// Keys and a double click turn fullscreen on and off; Tab moves no focus.
func TestCallWindowFullscreen(t *testing.T) {
	b, _ := windowTestSetup(t)
	full := func(want bool) uiStep {
		return uiStep{fmt.Sprintf("fullscreen %v", want), func(u *ui) bool { return windowTestOf(u).win.IsFullscreen() == want }}
	}
	key := func(k uint, mod gdk.ModifierType, handled bool) uiStep {
		return camDo("key", func(u *ui) {
			if got := windowTestOf(u).key(k, mod); got != handled {
				failf("key %x handled: %v", k, got)
			}
		})
	}
	double := func(n int) uiStep {
		return camDo("click", func(u *ui) {
			pictures := gtk.BaseWidget(windowTestOf(u).grid.Parent())
			for list, i := pictures.ObserveControllers(), uint(0); i < list.NItems(); i++ {
				if g, ok := list.Item(i).Cast().(*gtk.GestureClick); ok {
					g.Emit("pressed", n, 5.0, 5.0)
					return
				}
			}
			failf("nothing takes the click")
		})
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("active", func(u *ui) { b.emit(windowTestCall("a")) }),
		windowTestOpen(),
		key(gdk.KEY_Escape, 0, false), key(gdk.KEY_a, 0, false), key(gdk.KEY_Tab, 0, true), key(gdk.KEY_ISO_Left_Tab, gdk.ShiftMask, true),
		full(false),
		key(gdk.KEY_F11, 0, true), full(true), key(gdk.KEY_F11, 0, true), full(false),
		double(1), sbStepPainted(3), full(false), double(2), full(true),
		key(gdk.KEY_Escape, 0, true), full(false),
		double(2), full(true), double(2), full(false),
	)...)
}

// A window nobody sees asks for nothing, and one that is gone leaves nothing.
func TestCallWindowIdle(t *testing.T) {
	b, s := windowTestSetup(t)
	b.show("a", callSheetFrame(64, 48))
	own := func(u *ui) (tick, video bool) {
		w := windowTestOf(u)
		return w.tick != nil, w.videoTick != nil
	}
	runs := func(name string, want bool) uiStep {
		return uiStep{name, func(u *ui) bool {
			tick, video := own(u)
			return tick == want && video == want
		}}
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("active", func(u *ui) { b.emit(windowTestCall("a")) }),
		windowTestOpen(), runs("runs", true),
		camDo("tells when it is minimised", func(u *ui) {
			s := gdk.BaseSurface(windowTestOf(u).win.Surface())
			if state, ok := s.ObjectProperty("state").(gdk.ToplevelState); !ok || state.Has(gdk.ToplevelStateMinimized) {
				failf("state %v, known %v", state, ok)
			}
		}),
		camDo("hidden", func(u *ui) { windowTestOf(u).win.SetVisible(false) }), runs("rests", false),
		camDo("news", func(u *ui) { b.emit(windowTestCall("a", "b")) }),
		uiStep{"taken", func(u *ui) bool { return len(windowTestOf(u).tiles) == 2 }}, runs("still rests", false),
		camDo("shown", func(u *ui) { windowTestOf(u).win.Present() }), runs("runs again", true),
		camDo("log out", func(u *ui) { b.events <- model.Event{Type: model.EventLoggedOut} }),
		windowTestWait(s, "shut", "shut"),
		camDo("no timers", func(u *ui) {
			if n := windowTestTicks(s, callVideoPoll) + windowTestTicks(s, time.Second); n != 0 {
				failf("%d timers left", n)
			}
			b.emit(windowTestCall("a"))
		}),
		windowTestOpen(),
		camDo("the app goes", func(u *ui) {
			ctl := callCtlOf(u.c.host())
			c := ctl.shown
			ctl.shutdown()
			if ctl.win != nil {
				failf("the window outlives the app")
			}
			if ctl.openWindow(c); ctl.win != nil {
				failf("opened after the end")
			}
		}),
	)...)
}

// Closed windows are freed.
func TestCallWindowFreed(t *testing.T) {
	b, s := windowTestSetup(t)
	b.show("a", callSheetFrame(64, 48))
	const rounds = 5
	freed := make(chan struct{}, rounds)
	var wins atomic.Int32
	var all []uiStep
	for range rounds {
		all = append(all, steps(windowTestOpen(), windowTestWait(s, "a picture", "[Person a] (Person b)"), camDo("shut", func(u *ui) {
			runtime.AddCleanup(windowTestOf(u), func(int) { freed <- struct{}{} }, 0)
			watchFinalize(windowTestOf(u).win, &wins)
			callCtlOf(u.c.host()).closeWindow()
			s.everies, s.tickFns = nil, nil // the seam keeps every timer's function
		}))...)
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("active", func(u *ui) { b.emit(windowTestCall("a", "b-")) }),
		all,
		uiStep{"freed", func(u *ui) bool {
			runtime.GC()
			return len(freed) >= rounds-1 && wins.Load() >= rounds-1 // the last may still be on a stack
		}},
	)...)
}

// The smallest window has room for nine people and all buttons, also with large
// text, and never needs more than a small screen.
func TestCallWindowFits(t *testing.T) {
	t.Setenv("W4L_TEST_WINDOW", "1000x800")
	b := newGroupSheetBackend(t)
	all := steps(patient(stepLoaded, 3))
	for _, pc := range []int{100, 150} {
		all = append(all, sbStepScale(pc)...)
		for _, n := range []int{1, 2, 5, 9, 12} {
			st := callWindowSheet(n, n/2)
			st.call.Muted = true
			name := fmt.Sprintf("%d people at %d %%", n, pc)
			var w, h int
			all = append(all, camDo(name, func(u *ui) {
				groupSheetShow(u, b, st, name)
				ctl := callCtlOf(u.c.host())
				ctl.openWindow(ctl.shown)
			}), callWindowShown(2), camDo("smallest", func(u *ui) {
				root := windowTestOf(u).win.Child()
				w = minOf(root, gtk.OrientationHorizontal, -1)
				h = minOf(root, gtk.OrientationVertical, w)
				if w > 1024 || h > 700-40 { // and a title bar
					t.Errorf("%s: needs %dx%d", name, w, h)
				}
				callWindowPin(windowTestOf(u), w, h)
			}), uiStep{"laid out", func(u *ui) bool { return windowTestOf(u).win.Width() == w }}, callWindowShown(4), camDo("everything shows", func(u *ui) {
				cw := windowTestOf(u)
				parts := map[string]gtk.Widgetter{"mute": cw.mute.btn, "camera": cw.camera.btn, "hang up": cw.hangUp, "status": cw.status, "own": cw.own}
				var names []sbRect
				for _, tile := range cw.tiles {
					parts["tile "+tile.id], parts["name "+tile.id] = tile.root, tile.under
					r, _ := sbRectIn(tile.under, cw.win)
					names = append(names, r)
				}
				for part, w := range parts {
					r, ok := sbRectIn(w, cw.win)
					if !ok || !gtk.BaseWidget(w).Mapped() || r.x < 0 || r.y < 0 || r.right() > cw.win.Width() || r.bottom() > cw.win.Height() || r.w == 0 || r.h == 0 {
						t.Errorf("%s: %s at %+v (mapped %v) is not in the window", name, part, r, gtk.BaseWidget(w).Mapped())
					}
				}
				for i, a := range names {
					for _, c := range names[i+1:] {
						if a.x < c.right() && c.x < a.right() && a.y < c.bottom() && c.y < a.bottom() {
							t.Errorf("%s: names lie on each other: %+v %+v", name, a, c)
						}
					}
				}
				callCtlOf(u.c.host()).closeWindow()
			}))
		}
	}
	runUISteps(t, b, Options{}, append(all, sbStepScale(100)...)...)
}

// A picture keeps its shape, and turns with the phone.
func TestCallWindowShapes(t *testing.T) {
	b, s := windowTestSetup(t)
	shape := func(w, h int) uiStep {
		return uiStep{fmt.Sprintf("%dx%d", w, h), func(u *ui) bool {
			s.every(callVideoPoll)
			r := windowTestOf(u).tiles[0].root
			return r.Width() > 0 && sbOff(r.Width()*h, r.Height()*w, max(w, h)) == false
		}}
	}
	show := func(w, h int) uiStep {
		return camDo("show", func(u *ui) { b.show("a", callSheetFrame(w, h)) })
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("active", func(u *ui) { b.emit(windowTestCall("a", "b-")) }),
		windowTestOpen(), shape(4, 3),
		show(160, 90), shape(160, 90), show(90, 160), shape(90, 160), show(300, 60), shape(300, 60),
		camDo("off", func(u *ui) { b.emit(windowTestCall("a-", "b-")) }), shape(4, 3),
	)...)
}

// In a low window the row with the button gives way, and comes back.
func TestCallActionsGiveWay(t *testing.T) {
	b, _ := windowTestSetup(t)
	low := func(yes bool) uiStep {
		return uiStep{fmt.Sprintf("low %v", yes), func(u *ui) bool {
			o := callTestOverlay(u)
			return o.extras.actions.Visible() && o.extras.actions.Mapped() == !yes && o.hangUp.Mapped()
		}}
	}
	pin := func(h int) uiStep {
		return camDo("height", func(u *ui) {
			u.window.SetDefaultSize(701, h)
			u.pages.SetSizeRequest(701, h)
		})
	}
	t.Setenv("W4L_TEST_WINDOW", "701x498")
	people := []string{"a", "b", "c", "d", "e"}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("active", func(u *ui) {
			c := windowTestCall(people...)
			c.MicError, c.CameraOn = true, true
			b.emit(c)
		}),
		low(true), pin(760), low(false), pin(498), low(true),
	)...)
}

// With the demo's cameras: nine of twelve people while the window is open, and
// four on the card again after.
func TestCallWindowDemo(t *testing.T) {
	b := newCallSheetBackend(t).Backend
	pictures := func() (n int) {
		for _, p := range b.CurrentCall().Group.People {
			if p.Video && !p.VideoWaits {
				n++
			}
		}
		return n
	}
	runUISteps(t, b, Options{}, steps(
		patient(stepLoaded, 3),
		camDo("a crowd", func(u *ui) { b.SimulateGroupVideoCall(12) }),
		uiStep{"four on the card", func(u *ui) bool { return len(callTestOverlay(u).people.tiles) == 4 }},
		windowTestOpen(),
		uiStep{"nine pictures", func(u *ui) bool {
			return strings.Count(windowTestSays(u), "[") == 9 && strings.HasSuffix(windowTestSays(u), "] +3") && pictures() == 9
		}},
		camDo("shut", func(u *ui) { windowTestOf(u).win.Close() }),
		uiStep{"four again", func(u *ui) bool {
			tiles := callTestOverlay(u).people.tiles
			return pictures() == 4 && len(tiles) == 4 && !slices.ContainsFunc(tiles, func(t *callTile) bool { return !t.pic.Visible() })
		}},
		camDo("open again", func(u *ui) { callCtlOf(u.c.host()).openWindow(callCtlOf(u.c.host()).shown) }),
		uiStep{"hang up", func(u *ui) bool {
			if windowTestOf(u) == nil || !windowTestOf(u).seen() {
				return false
			}
			windowTestOf(u).hangUp.Emit("clicked")
			return true
		}},
		uiStep{"over", func(u *ui) bool { return windowTestOf(u) == nil && !callInProgress(b.CurrentCall()) }},
	)...)
}
