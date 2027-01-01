// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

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

	"github.com/lugvitc/whats4linux/internal/model"
)

// floatTestSays is what floats over the card, oldest first.
func floatTestSays(u *ui) string {
	f := callTestOverlay(u).floats
	var out []string
	for _, x := range f.shown {
		var parts []string
		for w := x.root.FirstChild(); w != nil; w = gtk.BaseWidget(w).NextSibling() {
			if l, ok := w.(*gtk.Label); ok && l.Visible() {
				parts = append(parts, l.Text())
			}
		}
		out = append(out, strings.Join(parts, " "))
	}
	if f.box.Visible() != (len(out) > 0) {
		failf("box visible %v with %q", f.box.Visible(), out)
	}
	return strings.Join(out, "\n")
}

func floatTestWant(name string, want ...string) uiStep {
	return camWaitFor(name, floatTestSays, strings.Join(want, "\n"))
}

func reactionSetup(t *testing.T) (*addTestBackend, *callTestSeams, *[]string, func(id, name, emoji string)) {
	b, s, _ := addTestSetup(t)
	read := new([]string)
	prev := callFloatAnnounce
	t.Cleanup(func() { callFloatAnnounce = prev })
	callFloatAnnounce = func(_ gtk.Widgetter, msg string) { *read = append(*read, msg) }
	return b, s, read, func(id, name, emoji string) {
		b.events <- model.Event{Type: model.EventCallReaction, CallReaction: &model.CallReaction{CallID: "g1", PersonID: id, Name: name, Emoji: emoji}}
	}
}

func TestCallReactionsFloat(t *testing.T) {
	b, s, read, react := reactionSetup(t)
	wantRead := func(name string, want ...string) uiStep {
		return camDo(name, func(u *ui) {
			if !slices.Equal(*read, want) {
				failf("%s: read %q, want %q", name, *read, want)
			}
			*read = nil
		})
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("too early", func(u *ui) { react("1", "zoe", "👍"); b.emit(groupTestCall(model.CallStateActive, nil)) }),
		uiStep{"card", func(u *ui) bool { return callTestOverlay(u).root.Mapped() }},
		floatTestWant("nothing yet"),
		camDo("one", func(u *ui) { react("1", "zoe", "👍") }),
		floatTestWant("with the name", "👍 zoe"),
		wantRead("at once", "zoe reacted with 👍"),
		camDo("the same again, two without a name, and nonsense", func(u *ui) {
			react("1", "zoe", "👍")
			react("5", "", "❤️")
			react("77", "", "😂")
			react("4", "Eve", "")
			b.events <- model.Event{Type: model.EventCallReaction, CallReaction: &model.CallReaction{CallID: "other", Name: "x", Emoji: "👍"}}
			b.events <- model.Event{Type: model.EventCallReaction}
		}),
		floatTestWant("counted and named", "👍 zoe ×2", "❤️ +49301234567", "😂 Someone"),
		wantRead("they wait"),
		camDo("pause over", func(u *ui) {
			if n := s.fire(callFloatSay); n != 1 {
				failf("%d pauses", n)
			}
		}),
		camDo("above the card", func(u *ui) {
			o := callTestOverlay(u)
			card, _ := sbRectIn(o.root, u.window)
			box, ok := sbRectIn(o.floats.box, u.window)
			if !ok || box.h == 0 || box.bottom() > card.y || box.x < card.x || box.right() > card.right() {
				failf("floats at %+v, the card at %+v", box, card)
			}
		}),
		wantRead("together", "+49301234567 reacted with ❤️, Someone reacted with 😂"),
		camDo("a flood", func(u *ui) {
			for i := range 40 {
				react(fmt.Sprint(100+i), fmt.Sprintf("P%d", i), "🎉")
			}
			react("4", "Eve", "🙏")
		}),
		stepSettle("all arrived", 200*time.Millisecond),
		floatTestWant("no more than three", "👍 zoe ×2", "❤️ +49301234567", "😂 Someone"),
		camDo("a second later", func(u *ui) {
			s.now = s.now.Add(callFloatLeast)
			react("4", "Eve", "🙏")
			react("4", "Eve", "😮")
		}),
		floatTestWant("the oldest give way", "😂 Someone", "🙏 Eve", "😮 Eve"),
		camDo("pause over", func(u *ui) { s.fire(callFloatSay) }),
		wantRead("few announcements", "Eve reacted with 🙏, Eve reacted with 😮"),
		camDo("they go", func(u *ui) {
			if n := s.fire(callFloatTime); n != 3 {
				failf("%d timers for three", n)
			}
			for _, x := range callTestOverlay(u).floats.shown {
				if !x.root.HasCSSClass("leaving") {
					failf("goes without fading")
				}
			}
			react("4", "Eve", "🙏") // just in time
		}),
		floatTestWant("counted", "😂 Someone", "🙏 Eve ×2", "😮 Eve"),
		camDo("faded", func(u *ui) {
			if n := s.fire(motionBase * time.Millisecond); n != 2 {
				failf("%d faded, want 2", n)
			}
		}),
		floatTestWant("one is left", "🙏 Eve ×2"),
		camDo("many wait to be read", func(u *ui) {
			for i := range 4 {
				s.now = s.now.Add(callFloatLeast)
				callTestOverlay(u).floats.react(fmt.Sprint(i), "P", "🎉")
			}
			*read = nil
			s.fire(callFloatSay)
		}),
		wantRead("a number", "4 reactions"),
		camDo("the call ends", func(u *ui) { b.emit(callTestWith(groupTestCall("", nil), model.CallStateEnded)) }),
		floatTestWant("all gone"),
		camDo("nothing runs on", func(u *ui) {
			if s.fire(callFloatSay)+s.fire(callFloatTime)+s.fire(motionBase*time.Millisecond) != 0 || len(*read) != 0 {
				failf("timers left, read %q", *read)
			}
		}),
	)...)
}

func TestCallReactionsBetweenTwo(t *testing.T) {
	testUI(t) // before the settings: there may be no display
	b, s, _, _ := reactionSetup(t)
	settings := gtk.SettingsGetDefault()
	prev := animationsEnabled()
	t.Cleanup(func() { settings.SetObjectProperty("gtk-enable-animations", prev) })
	call := addTestCall(callTestRinging("g1", callTestAlice))
	call.Name = "Alice"
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("call", func(u *ui) { b.emit(call) }),
		uiStep{"card", func(u *ui) bool { return callTestOverlay(u).root.Mapped() }},
		camDo("without animations", func(u *ui) {
			settings.SetObjectProperty("gtk-enable-animations", false)
			b.events <- model.Event{Type: model.EventCallReaction, CallReaction: &model.CallReaction{CallID: "g1", Emoji: "👍"}}
		}),
		uiStep{"shown", func(u *ui) bool { return floatTestSays(u) != "" }},
		camDo("stands still", func(u *ui) {
			o := callTestOverlay(u)
			if got, want := floatTestSays(u), "👍 "+o.name.Text(); got != want || o.floats.shown[0].root.HasCSSClass("motion-in") {
				failf("%q, want %q", got, want)
			}
			if o.extras.button(callActionHand).Visible() || !o.extras.button(callActionReact).Visible() {
				failf("between two there are reactions, but no hands")
			}
			s.fire(callFloatTime)
		}),
		floatTestWant("gone at once"),
		camDo("hidden", func(u *ui) {
			f := callTestOverlay(u).floats
			f.add("1", "zoe", "👍")
			f.root.SetVisible(false)
			if len(f.shown) != 0 {
				failf("a hidden card keeps them")
			}
			f.add("1", "zoe", "👍")
			if len(f.shown) != 0 {
				failf("a hidden card shows more")
			}
			f.root.SetVisible(true)
		}),
	)...)
}

func TestSendCallReaction(t *testing.T) {
	b, _, _, _ := reactionSetup(t)
	picker := func(u *ui) *reactionPicker { return callGesturesOf(u.c.host()).picker }
	press := camDo("button", func(u *ui) { callTestOverlay(u).extras.button(callActionReact).Emit("clicked") })
	open := uiStep{"open", func(u *ui) bool { return picker(u).isOpen() }}
	active := groupTestCall(model.CallStateActive, nil)
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("not without a call", func(u *ui) { sendCallReaction(u.c.host(), "👍"); b.emit(active) }),
		uiStep{"card", func(u *ui) bool { return callTestOverlay(u).root.Mapped() }},
		press, open,
		camDo("six and more", func(u *ui) {
			p := picker(u)
			if len(p.quick) != 6 || !p.more.Visible() {
				failf("%d quick ones", len(p.quick))
			}
			p.quick[1].Emit("clicked")
			if p.isOpen() {
				failf("stays open")
			}
		}),
		floatTestWant("ours at once", "❤️ You"),
		uiStep{"sent", func(u *ui) bool { return slices.Contains(b.opList(), "react:❤️") }},
		press, open,
		camDo("the whole tray", func(u *ui) { picker(u).more.Emit("clicked"); picker(u).tray.onPick("🎈") }),
		uiStep{"sent too", func(u *ui) bool { return slices.Contains(b.opList(), "react:🎈") }},
		press, open, press,
		camDo("the button closes it too", func(u *ui) {
			if picker(u).isOpen() {
				failf("still open")
			}
			b.setErr("react:👍", errors.New("x"))
			sendCallReaction(u.c.host(), "👍")
		}),
		camWaitFor("failed", callTestToast, "Couldn't send reaction"),
		camDo("offline", func(u *ui) { b.setErr("react:👍", model.ErrOffline); sendCallReaction(u.c.host(), "👍") }),
		camWaitFor("offline", callTestToast, "You're offline"),
		press, open,
		camDo("the call ends", func(u *ui) {
			u.c.toast("")
			gate := make(chan struct{})
			b.setGate("react:👍", gate)
			sendCallReaction(u.c.host(), "👍")
			b.emit(callTestWith(active, model.CallStateEnded))
			time.AfterFunc(100*time.Millisecond, func() { close(gate) })
		}),
		uiStep{"picker gone", func(u *ui) bool { return picker(u).pop == nil }},
		stepSettle("late failure", 300*time.Millisecond),
		camDo("silent", func(u *ui) {
			if s := callTestToast(u); s != "" {
				failf("toast %q", s)
			}
		}),
	)...)
}

func TestRaiseHandButton(t *testing.T) {
	b, _, _ := addTestSetup(t)
	button := func(u *ui) *gtk.Button { return callTestOverlay(u).extras.button(callActionHand) }
	says := func(u *ui) string {
		return fmt.Sprintf("%v %v %s", button(u).Visible(), button(u).HasCSSClass("on"), button(u).TooltipText())
	}
	gate := make(chan struct{})
	b.setGate("hand:true", gate)
	press := camDo("press", func(u *ui) { button(u).Emit("clicked") })
	up := groupTestCall(model.CallStateActive, func(c *model.Call) { c.HandRaised = true })
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("call", func(u *ui) { b.emit(groupTestCall(model.CallStateActive, nil)) }),
		camWaitFor("offered", says, "true false Raise hand"),
		press, press,
		uiStep{"asked", func(u *ui) bool { return b.count("hand:true") == 1 }},
		camDo("raised", func(u *ui) {
			if callGesturesOf(u.c.host()).raising == false {
				failf("a second press counts")
			}
			b.emit(up)
			close(gate)
		}),
		camWaitFor("on", says, "true true Lower hand"),
		uiStep{"free", func(u *ui) bool { return !callGesturesOf(u.c.host()).raising }},
		camDo("fails", func(u *ui) {
			if n := b.count("hand:true"); n != 1 {
				failf("raised %d times", n)
			}
			b.setErr("hand:false", errors.New("x"))
		}),
		press, camWaitFor("not lowered", callTestToast, "Couldn't lower your hand"),
		camDo("lowered elsewhere", func(u *ui) { b.setErr("hand:true", errors.New("x")); b.emit(groupTestCall(model.CallStateActive, nil)) }),
		camWaitFor("off", says, "true false Raise hand"),
		press, camWaitFor("not raised", callTestToast, "Couldn't raise your hand"),
	)...)
}

func TestRaisedHands(t *testing.T) {
	b, s, said := addTestSetup(t)
	hands := func(up ...int) model.Call {
		return groupTestCall(model.CallStateActive, func(c *model.Call) {
			c.Video = true
			for i := range c.Group.People {
				p := &c.Group.People[i]
				p.Video = p.State == model.CallPersonJoined
				p.HandRaised = slices.Contains(up, i)
			}
		})
	}
	emit := func(up ...int) uiStep { return camDo("hands", func(u *ui) { *said = nil; b.emit(hands(up...)) }) }
	marks := func(u *ui) string {
		o := callTestOverlay(u)
		out := []string{o.people.line.Text()}
		for _, r := range o.people.rows {
			if r.hand.Visible() {
				out = append(out, r.name.Text()+": "+r.state.Text())
			}
		}
		for _, tl := range o.people.tiles {
			if tl.hand.Visible() {
				out = append(out, "tile "+tl.name.Text())
			}
		}
		return strings.Join(out, "|")
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		emit(),
		uiStep{"card", func(u *ui) bool { return callTestOverlay(u).root.Mapped() }},
		camDo("open the list", func(u *ui) { callTestOverlay(u).people.toggle.Emit("clicked") }),
		camWaitFor("none", marks, "Eve, zoe · Ringing: Ben, +49301234567"),
		emit(0),
		camWaitFor("zoe comes first", marks, "✋ zoe, Eve · Ringing: Ben, +49301234567|zoe: Camera on|tile zoe"),
		floatTestWant("said", "✋ zoe raised their hand"),
		camDo("read once", func(u *ui) {
			b.emit(hands(0))
			if !slices.Equal(*said, []string{"zoe raised their hand"}) {
				failf("said %q", *said)
			}
			s.fire(callFloatTime)
			s.fire(motionBase * time.Millisecond)
		}),
		camWaitFor("the words go, the mark stays", func(u *ui) string { return floatTestSays(u) + "|" + marks(u) },
			"|✋ zoe, Eve · Ringing: Ben, +49301234567|zoe: Camera on|tile zoe"),
		emit(0, 3),
		floatTestWant("only the new one", "✋ Eve raised their hand"),
		emit(0), emit(0, 3),
		floatTestWant("up and down is counted", "✋ Eve raised their hand ×2"),
		camDo("not read again", func(u *ui) {
			if len(*said) != 0 {
				failf("said %q", *said)
			}
		}),
		emit(),
		camWaitFor("no marks", marks, "Eve, zoe · Ringing: Ben, +49301234567"),
		emit(0, 1, 3),
		floatTestWant("two at once, and not who left", "✋ Eve raised their hand ×2", "✋ Eve and 1 other raised their hands"),
		camDo("another call", func(u *ui) {
			c := hands(0)
			c.ID = "g2"
			b.emit(c)
		}),
		floatTestWant("starts anew", "✋ zoe raised their hand"),
		camDo("logged out", func(u *ui) { b.events <- model.Event{Type: model.EventLoggedOut} }),
		floatTestWant("nothing left"),
	)...)
}
