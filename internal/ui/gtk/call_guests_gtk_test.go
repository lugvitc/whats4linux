// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

// guestsTestCall is a call that we joined by a link, with these people waiting.
func guestsTestCall(names ...string) model.Call {
	return linkTestCall(model.CallStateActive, func(c *model.Call) {
		c.Name = "Nora Lind"
		c.Group.People = []model.CallPerson{{ID: "a", JID: "a@s.whatsapp.net", Name: "Ana", State: model.CallPersonJoined}}
		for _, n := range names {
			c.Waiting = append(c.Waiting, model.CallPerson{ID: "id-" + n, JID: n + "@s.whatsapp.net", Name: n})
		}
	})
}

// guestsTestList is what the card says about who waits.
func guestsTestList(u *ui) string {
	g := callTestOverlay(u).guests
	if !g.root.Visible() {
		return "-"
	}
	names := []string{g.head.Text()}
	for _, r := range g.rows {
		n := r.name.Text()
		if r.guest.Visible() {
			n += "/" + r.guest.Text()
		}
		if r.doing.Visible() == r.buttons.Visible() {
			failf("%s: both or neither of the buttons and %q", n, r.doing.Text())
		}
		if r.doing.Visible() {
			n += ": " + r.doing.Text()
		}
		names = append(names, n)
	}
	return strings.Join(names, " | ")
}

func guestsTestWait(want string) uiStep {
	return uiStep{want, func(u *ui) bool { return guestsTestList(u) == want }}
}

func guestsTestRow(u *ui, name string) *callGuestRow {
	for _, r := range callTestOverlay(u).guests.rows {
		if r.name.Text() == name {
			return r
		}
	}
	failf("%s does not wait", name)
	return nil
}

func TestCallLinkCard(t *testing.T) {
	b, _, _ := linkTestSetup(t)
	card := func(want string) uiStep {
		return uiStep{want, func(u *ui) bool {
			o := callTestOverlay(u)
			got := fmt.Sprint(o.name.Text(), " | ", o.status.Text(), " | ", o.people.root.Visible(), " | ", callTestButtons(o))
			return got == want
		}}
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("ask to be let in", func(u *ui) { b.emit(linkTestCall(model.CallStateWaitingRoom, nil)) }),
		card("Call link | Waiting to be let in | false | [Leave]"),
		camDo("leave", func(u *ui) { callTestOverlay(u).hangUp.Emit("clicked") }),
		uiStep{"left", func(u *ui) bool { return b.count("hangup") == 1 }},
		camDo("not let in", func(u *ui) {
			b.emit(linkTestCall(model.CallStateEnded, func(c *model.Call) { c.EndReason = model.CallEndNotLetIn }))
		}),
		uiStep{"told", func(u *ui) bool { return callTestToast(u) == "You weren't let into the call" }},
		camDo("let in", func(u *ui) {
			b.emit(linkTestCall(model.CallStateConnecting, func(c *model.Call) { c.ID, c.Name = "link2", "Nora Lind" }))
		}),
		card("Nora Lind | Connecting | false | [Leave]"),
		camDo("in", func(u *ui) { b.emit(guestsTestCall()) }),
		card("Nora Lind | 2 in the call | true | [Leave]"),
		camDo("alone", func(u *ui) { b.emit(linkTestCall(model.CallStateActive, nil)) }),
		card("Call link | Waiting for others | true | [Leave]"),
		camDo("an ordinary call", func(u *ui) { b.emit(callTestWith(callTestRinging("c", callTestAlice), model.CallStateActive)) }),
		card("Alice | Active | false | [Hang up]"),
	)...)
}

func TestCallGuests(t *testing.T) {
	b, _, said := linkTestSetup(t)
	gate := make(chan struct{})
	b.setGate("link:admit:id-ben:true", gate)
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("nobody", func(u *ui) { b.emit(guestsTestCall()) }),
		uiStep{"active", func(u *ui) bool { return callTestOverlay(u).status.Text() == "2 in the call" }},
		guestsTestWait("-"),
		camDo("one", func(u *ui) { b.emit(guestsTestCall("ben")) }),
		guestsTestWait("Wants to join the call | ben"),
		camDo("one more", func(u *ui) {
			if !slices.Contains(*said, "ben wants to join the call") {
				failf("%q", *said)
			}
			b.emit(guestsTestCall("ana", "ben")) // the newest is last whatever the server says
		}),
		guestsTestWait("2 people want to join the call | ben | ana"),
		camDo("let ben in", func(u *ui) {
			r := guestsTestRow(u, "ben")
			r.letIn.GrabFocus()
			r.letIn.Emit("clicked")
			r.letIn.Emit("clicked")
			callTestOverlay(u).guests.answer(r, false)
			if o := callTestOverlay(u); o.hasFocus(&o.guests.root.Widget) {
				failf("the next key would let somebody else in")
			}
		}),
		guestsTestWait("2 people want to join the call | ben: Letting in… | ana"),
		camDo("he is in", func(u *ui) {
			b.emit(guestsTestCall("ana"))
			close(gate)
		}),
		guestsTestWait("Wants to join the call | ana"),
		camDo("asked once", func(u *ui) {
			if b.count("link:admit:id-ben:true") != 1 || b.count("link:admit:id-ben:false") != 0 {
				failf("%q", b.opList())
			}
			b.setErr("link:admit:id-ana:false", fmt.Errorf("x: %w", model.ErrCallUnclear))
			guestsTestRow(u, "ana").decline.Emit("clicked")
		}),
		uiStep{"not clear", func(u *ui) bool {
			return callTestToast(u) == "It isn't clear whether ana was declined. See who is still waiting." &&
				guestsTestList(u) == "Wants to join the call | ana"
		}},
		camDo("asked once more only by the user", func(u *ui) {
			if b.count("link:admit:id-ana:false") != 1 {
				failf("%q", b.opList())
			}
			b.setErr("link:admit:id-ana:false", errors.New("no idea"))
			guestsTestRow(u, "ana").decline.Emit("clicked")
		}),
		uiStep{"not declined", func(u *ui) bool {
			return callTestToast(u) == "Couldn't decline ana" && guestsTestList(u) == "Wants to join the call | ana"
		}},
		camDo("gave up", func(u *ui) {
			u.c.toast("")
			b.setErr("link:admit:id-ana:true", fmt.Errorf("x: %w", model.ErrNotFound))
			guestsTestRow(u, "ana").letIn.Emit("clicked")
		}),
		uiStep{"asked", func(u *ui) bool {
			return b.count("link:admit:id-ana:true") == 1 && guestsTestList(u) == "Wants to join the call | ana"
		}},
		camDo("nothing to say", func(u *ui) {
			if callTestToast(u) != "" {
				failf("toast %q", callTestToast(u))
			}
			guestsTestRow(u, "ana").letIn.GrabFocus()
			b.emit(guestsTestCall())
		}),
		guestsTestWait("-"),
		camDo("the focus stays on the card", func(u *ui) {
			if o := callTestOverlay(u); !o.hasFocus(&o.root.Widget) {
				failf("focus lost")
			}
			b.emit(guestsTestCall("ana"))
		}),
		guestsTestWait("Wants to join the call | ana"),
		camDo("the call ends while we answer", func(u *ui) {
			u.c.toast("")
			gate = make(chan struct{})
			b.setGate("link:admit:id-ana:false", gate)
			guestsTestRow(u, "ana").decline.Emit("clicked")
			c := guestsTestCall("ana")
			c.State = model.CallStateEnded
			b.emit(c)
		}),
		guestsTestWait("-"),
		camDo("answer", func(u *ui) { close(gate) }),
		uiStep{"answered", func(u *ui) bool { return b.count("link:admit:id-ana:false") == 3 }},
		camDo("another call", func(u *ui) {
			c := guestsTestCall("ana")
			c.ID = "link2"
			b.emit(c)
		}),
		guestsTestWait("Wants to join the call | ana"),
		camDo("quiet", func(u *ui) {
			if callTestToast(u) != "" {
				failf("toast %q", callTestToast(u))
			}
		}),
	)...)
}

// Guests have no account: their name is anybody's, so it says that they are one.
func TestCallGuestsWithoutAnAccount(t *testing.T) {
	b, _, said := linkTestSetup(t)
	c := guestsTestCall("ana")
	c.Waiting = append(c.Waiting, model.CallPerson{ID: "g1", Name: "Alice", Guest: true}, model.CallPerson{ID: "g2", Guest: true})
	in := guestsTestCall()
	in.Group.People = append(in.Group.People, model.CallPerson{ID: "g1", Name: "Alice", Guest: true, State: model.CallPersonJoined})
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("connecting", func(u *ui) { b.emit(linkTestCall(model.CallStateConnecting, nil)) }),
		uiStep{"connecting", func(u *ui) bool { return callTestOverlay(u).status.Text() == "Connecting" }},
		camDo("they wait", func(u *ui) { b.emit(c) }),
		guestsTestWait("3 people want to join the call | ana | Alice/Guest | Guest"),
		camDo("ask Alice in", func(u *ui) {
			if slices.ContainsFunc(*said, func(s string) bool { return strings.Contains(s, "joined the call") }) {
				failf("they were there before us: %q", *said)
			}
			if !slices.Contains(*said, "Alice (guest) wants to join the call") {
				failf("%q", *said)
			}
			b.setErr("link:admit:g1:true", model.ErrCallUnclear)
			guestsTestRow(u, "Alice").letIn.Emit("clicked")
		}),
		uiStep{"not clear", func(u *ui) bool {
			return callTestToast(u) == "It isn't clear whether Alice (guest) was let in. See who is still waiting."
		}},
		camDo("she is in", func(u *ui) { b.emit(in) }),
		guestsTestWait("-"),
		uiStep{"in the list", func(u *ui) bool {
			p := callTestOverlay(u).people
			return p.line.Text() == "Alice (guest), Ana" && slices.Contains(*said, "Alice (guest) joined the call")
		}},
	)...)
}

// Without the capability nobody can be let in, so nobody is shown.
func TestCallGuestsUnavailable(t *testing.T) {
	b, s, _ := groupTestSetup(t, 4)
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("they wait", func(u *ui) { b.emit(guestsTestCall("ben")) }),
		uiStep{"active", func(u *ui) bool { return callTestOverlay(u).status.Text() == "2 in the call" }},
		camDo("not shown", func(u *ui) {
			if guestsTestList(u) != "-" || len(s.notes) != 0 {
				failf("%q %+v", guestsTestList(u), s.notes)
			}
			callTestOverlay(u).guests.answer(callTestOverlay(u).guests.newRow("x"), true)
		}),
	)...)
}

func TestCallGuestNotice(t *testing.T) {
	b, s, _ := linkTestSetup(t)
	s.active = false
	const id = "call-guests:" + linkTestID
	emit := func(names ...string) []uiStep {
		c := guestsTestCall(names...)
		return []uiStep{
			camDo(fmt.Sprintf("wait: %q", names), func(u *ui) { b.emit(c) }),
			{"seen", func(u *ui) bool {
				return len(callCtlOf(u.c.host()).call.Waiting) == len(names) && len(callTestOverlay(u).guests.rows) == len(names)
			}},
		}
	}
	want := func(name string, notes, withdrawn int) uiStep {
		return camDo(name, func(u *ui) {
			if len(s.notes) != notes || len(s.withdrawn) != withdrawn {
				failf("%s: %+v, withdrawn %q", name, s.notes, s.withdrawn)
			}
		})
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		emit("ben"), want("told", 1, 0),
		camDo("what it says", func(u *ui) {
			if n := s.notes[0]; n != (callNotice{ID: id, Title: "ben wants to join the call", Quiet: true}) {
				failf("%+v", n)
			}
		}),
		emit("ben"), want("once", 1, 0),
		emit("ben", "ana"), want("somebody else", 2, 0),
		camDo("both", func(u *ui) {
			if n := s.notes[1]; n.ID != id || n.Title != "2 people want to join the call" || n.Body != "ben, ana" {
				failf("%+v", n)
			}
		}),
		emit("ben"), want("one left", 2, 0),
		emit("ben", "ana"), want("and came again", 3, 0),
		emit(), want("nobody", 3, 1),
		emit("ben"), want("told again", 4, 1),
		camDo("the user looks", func(u *ui) {
			s.active = true
			callCtlOf(u.c.host()).reconsider()
			if len(s.withdrawn) != 2 || s.withdrawn[1] != id {
				failf("%q", s.withdrawn)
			}
		}),
		emit("ben", "ana"), want("they see the card", 4, 2),
		camDo("no toast over it", func(u *ui) {
			if callTestToast(u) != "" {
				failf("%q", callTestToast(u))
			}
			u.c.host().ShowPage(FullPage{ID: "cover", Body: callsLabel("cover", "x")})
		}),
		uiStep{"covered", func(u *ui) bool { return pageCovers(u.c.host(), callTestOverlay(u).root) }},
		emit("ben", "ana", "eve"),
		camDo("a toast then", func(u *ui) {
			if callTestToast(u) != "3 people want to join the call" || len(s.notes) != 4 {
				failf("%q %+v", callTestToast(u), s.notes)
			}
			s.active = false
			settingsPrefsOf(u.c.host()).Update(func(p model.Settings) model.Settings { p.CallNotifications = false; return p }, nil)
		}),
		emit("ben", "ana", "eve", "joe"), want("notifications are off", 4, 2),
		camDo("on", func(u *ui) {
			settingsPrefsOf(u.c.host()).Update(func(p model.Settings) model.Settings { p.CallNotifications = true; return p }, nil)
		}),
		emit("max"), want("on again", 5, 2),
		camDo("logged out", func(u *ui) {
			callCtlOf(u.c.host()).reset()
			if len(s.withdrawn) != 3 {
				failf("%q", s.withdrawn)
			}
		}),
	)...)
}
