// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

// windowTestOwn waits for the window's line about what we do.
func windowTestOwn(want string) uiStep {
	return camWaitFor("own line", func(u *ui) string { return windowTestOf(u).own.Text() }, want)
}

// While our screen is shared the window says so, as the card does, and neither
// offers the camera: the screen has its place.
func TestCallWindowSharing(t *testing.T) {
	b, _ := windowTestSetup(t)
	call := windowTestCall("a", "b")
	with := func(mod func(*model.Call)) model.Call {
		c := call
		mod(&c)
		return c
	}
	camera := func(name string, can bool) uiStep {
		return camDo(name, func(u *ui) {
			w, o := windowTestOf(u), callTestOverlay(u)
			if w.camera.btn.Sensitive() != can || o.camera.btn.Sensitive() != can {
				failf("%s: the camera button works in the window: %v, on the card: %v", name, w.camera.btn.Sensitive(), o.camera.btn.Sensitive())
			}
		})
	}
	const off = "Your camera is off. You can turn it on."
	gate := make(chan struct{})
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("active", func(u *ui) { b.emit(call) }),
		windowTestOpen(), windowTestOwn(off), camera("not shared", true),
		camDo("the user chooses what to share", func(u *ui) {
			callCtlOf(u.c.host()).startScreen(func(string) error { <-gate; return nil })
		}),
		windowTestOwn("Starting to share your screen… · "+off),
		camDo("shared", func(u *ui) { b.emit(with(func(c *model.Call) { c.Sharing = true })); close(gate) }),
		windowTestOwn("Others in the call can see your screen"), camera("shared", false),
		camDo("muted", func(u *ui) { b.emit(with(func(c *model.Call) { c.Sharing, c.Muted = true, true })) }),
		windowTestOwn("You're muted · Others in the call can see your screen"),
		camDo("stopped", func(u *ui) { b.emit(call) }),
		windowTestOwn(off), camera("stopped", true),
		camDo("never asked for", func(u *ui) {
			for _, o := range b.opList() {
				if strings.HasPrefix(o, "camera:") {
					failf("%q", b.opList())
				}
			}
		}),
	)...)
}

// The window calls it what the card does: a call that goes on without us is left.
func TestCallWindowLeave(t *testing.T) {
	b, _ := windowTestSetup(t)
	kinds := []struct {
		name, want string
		group      func(*model.CallGroup)
	}{
		{"a group", "Hang up", func(*model.CallGroup) {}},
		{"by a link", "Leave", func(g *model.CallGroup) { g.Link = true }},
		{"a group again", "Hang up", func(*model.CallGroup) {}},
		{"a voice chat", "Leave", func(g *model.CallGroup) { g.VoiceChat = true }},
	}
	all := steps(stepLoaded, camDo("active", func(u *ui) { b.emit(windowTestCall("a")) }), windowTestOpen())
	for _, k := range kinds {
		all = append(all, camDo(k.name, func(u *ui) {
			c := windowTestCall("a")
			k.group(c.Group)
			b.emit(c)
		}), camWaitFor(k.name, func(u *ui) string {
			return callTestOverlay(u).hangUp.Label() + " / " + windowTestOf(u).hangUp.Label()
		}, k.want+" / "+k.want))
	}
	runUISteps(t, b, Options{}, all...)
}

// windowSpeakBackend also knows who speaks.
type windowSpeakBackend struct{ *speakTestBackend }

func (b windowSpeakBackend) SetCallPictures(_ string, n int) error {
	return b.op(fmt.Sprintf("pictures:%d", n))
}

// windowTestVoices lists who the window marks (statusTestVoice).
func windowTestVoices(u *ui) string {
	w := windowTestOf(u)
	if w == nil {
		return "shut"
	}
	var out []string
	for _, t := range w.tiles {
		out = append(out, statusTestVoice(t.voice))
	}
	return strings.Join(out, " ")
}

// The window rings whoever speaks. The backend is asked while either the window
// or the card can be seen, and not otherwise.
func TestCallWindowSpeaking(t *testing.T) {
	gb, s, _ := groupTestSetup(t, 0)
	b := windowSpeakBackend{&speakTestBackend{groupTestBackend: gb}}
	marks := func(name, want string) uiStep {
		return camWaitFor(name, func(u *ui) string { s.every(callVoicePoll); return windowTestVoices(u) }, want)
	}
	polls := func(name string, want int) uiStep {
		return camWaitFor(name, func(u *ui) string { return fmt.Sprint(windowTestTicks(s, callVoicePoll)) }, fmt.Sprint(want))
	}
	two := camCall(model.CallStateActive, func(c *model.Call) { c.Video, c.VideoActive = true, true })
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("active", func(u *ui) { b.speak("a"); b.emit(windowTestCall("a", "b-", "c")) }),
		windowTestOpen(), marks("one speaks", "a! c b"),
		camDo("somebody else", func(u *ui) { b.speak("b", "nobody") }), marks("another", "a c b!"),
		camDo("new people", func(u *ui) { b.emit(windowTestCall("b-", "d")) }),
		camWaitFor("known at once", windowTestVoices, "b! d"),
		camDo("a page covers the card", func(u *ui) {
			u.c.host().ShowPage(FullPage{ID: "cover", Body: callsLabel("cover", "x")})
		}),
		uiStep{"covered", func(u *ui) bool { return pageCovers(u.c.host(), callTestOverlay(u).root) }},
		camDo("d speaks", func(u *ui) { b.speak("d") }), marks("the window is still seen", "b d!"), polls("once", 1),
		camDo("the window too is hidden", func(u *ui) { windowTestOf(u).win.SetVisible(false) }),
		polls("nobody looks", 0), camWaitFor("no marks", windowTestVoices, "b d"),
		camDo("back", func(u *ui) { windowTestOf(u).win.Present() }), marks("seen again", "b d!"),
		camDo("shut", func(u *ui) { callCtlOf(u.c.host()).closeWindow() }), polls("shut", 0),
		camDo("no page", func(u *ui) { u.fullPages.close("") }), polls("the card is seen", 1),
		// A call between two does not say under which ID the other side speaks.
		camDo("between two", func(u *ui) { b.speak("somebody"); b.emit(two) }),
		uiStep{"on the card", func(u *ui) bool { return callTestOverlay(u).call.ID == two.ID && callTestOverlay(u).call.Group == nil }},
		windowTestOpen(), marks("they speak", two.PeerJID+"!"),
		camDo("muted", func(u *ui) { c := two; c.PeerMuted = true; b.emit(c) }), marks("they are muted", two.PeerJID+"x"),
		camDo("over", func(u *ui) { b.emit(callTestWith(two, model.CallStateEnded)) }),
		camWaitFor("shut with the call", windowTestVoices, "shut"), polls("nobody is left", 0),
	)...)
}

// The last picture from before a camera went off is not shown when it is on
// again: not by the window, and not by whichever of window and card takes over.
func TestCallWindowOldPicture(t *testing.T) {
	b, s := windowTestSetup(t)
	video := func(on bool) model.Call {
		return camCall(model.CallStateActive, func(c *model.Call) { c.Video, c.VideoActive = true, on })
	}
	camera := func(on bool) []uiStep {
		return steps(camDo(fmt.Sprintf("camera %v", on), func(u *ui) { b.emit(video(on)) }),
			uiStep{"told", func(u *ui) bool { return callCtlOf(u.c.host()).shown.VideoActive == on }})
	}
	name := ""
	says := func(what, want string) uiStep {
		return camWaitFor(what, func(u *ui) string {
			s.every(callVideoPoll)
			return strings.ReplaceAll(windowTestSays(u), name, "Alice")
		}, want)
	}
	card := func(what, want string) uiStep {
		return camWaitFor(what, func(u *ui) string {
			s.every(callVideoPoll)
			o := callTestOverlay(u)
			return fmt.Sprint(o.videoPic.Visible(), " ", o.videoHint.Text())
		}, want)
	}
	shut := camDo("shut", func(u *ui) { callCtlOf(u.c.host()).closeWindow() })
	fresh := camDo("a new picture", func(u *ui) { b.setFrame(callSheetFrame(48, 64)) })
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("a picture", func(u *ui) { b.setFrame(callSheetFrame(64, 48)) }), camera(true), card("on the card", "true "),
		camDo("name", func(u *ui) { name = callTestOverlay(u).name.Text() }),
		windowTestOpen(), says("the same at once", "[Alice]"),
		camera(false), says("off", "(Alice · Their camera is off)"),
		camera(true), says("on again", "(Alice · Starting video…)"),
		shut, card("nor on the card", "false Starting video…"),
		windowTestOpen(), says("nor in a new window", "(Alice · Starting video…)"),
		fresh, says("it comes", "[Alice]"),
		shut, card("back on the card at once", "true "),
		camera(false), camera(true), card("the card", "false Starting video…"),
		windowTestOpen(), says("a window then", "(Alice · Starting video…)"),
		fresh, says("it comes too", "[Alice]"),
		camera(false), shut, camera(true), card("off when it was shut", "false Starting video…"),
		fresh, card("and new", "true "),
	)...)
}

// Whoever takes a place gets their first picture at once, whatever its number:
// each person's are counted on their own, and a call between two that becomes a
// group's counts anew.
func TestCallWindowFirstPicture(t *testing.T) {
	b, s := windowTestSetup(t)
	two := camCall(model.CallStateActive, func(c *model.Call) { c.Video, c.VideoActive = true, true })
	two.PeerJID, two.ChatJID, two.Name = "a", "a", "Person a"
	group := func(people ...string) model.Call {
		c := windowTestCall(people...)
		c.ID = two.ID
		return c
	}
	for _, id := range []string{"a", "b", "c"} {
		b.show(id, callSheetFrame(48, 64)) // number 1, as the picture before
	}
	width := func(name string, want ...int) uiStep {
		return camWaitFor(name, func(u *ui) string {
			s.every(callVideoPoll)
			var got []int
			for _, t := range windowTestOf(u).tiles {
				w := 0
				if p := t.pic.Paintable(); p != nil && t.pic.Visible() {
					w = p.IntrinsicWidth()
				}
				got = append(got, w)
			}
			return fmt.Sprint(got)
		}, fmt.Sprint(want))
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("two", func(u *ui) { b.setFrame(callSheetFrame(64, 48)); b.emit(two) }),
		windowTestOpen(), width("a picture", 64),
		camDo("a group", func(u *ui) { b.emit(group("a", "b")) }), width("both", 48, 48),
		camDo("another person", func(u *ui) { b.emit(group("c", "b")) }), width("in the place of a", 48, 48),
		camWaitFor("who", windowTestSays, "[Person b] [Person c]"),
		camDo("two again", func(u *ui) { b.emit(two) }), width("the other counter", 64),
	)...)
}
