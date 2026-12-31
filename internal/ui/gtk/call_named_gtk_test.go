// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

// namedTestBackend has every control of a call.
type namedTestBackend struct{ *addTestBackend }

var (
	_ model.CallLinkService        = (*namedTestBackend)(nil)
	_ model.CallScreenService      = (*namedTestBackend)(nil)
	_ model.CallWholeScreenService = (*namedTestBackend)(nil)
	_ model.CallPicturesService    = (*namedTestBackend)(nil)
)

func (b *namedTestBackend) CreateCallLink(context.Context, bool) (string, error) { return "", nil }
func (b *namedTestBackend) CallLinkInfo(context.Context, string) (model.CallLinkInfo, error) {
	return model.CallLinkInfo{}, nil
}
func (b *namedTestBackend) JoinCallLink(context.Context, string) error { return nil }
func (b *namedTestBackend) AdmitToCall(_ context.Context, call, id string, in bool) error {
	return b.on(call, fmt.Sprintf("admit:%s:%v", id, in))
}
func (b *namedTestBackend) SetCallScreen(call string, on bool) error {
	return b.on(call, fmt.Sprintf("screen:%v", on))
}
func (b *namedTestBackend) ShareWholeScreen(call string) error { return b.on(call, "screen:whole") }
func (b *namedTestBackend) CanShareScreen() bool               { return true }
func (b *namedTestBackend) SetCallPictures(call string, n int) error {
	return b.on(call, fmt.Sprintf("pictures:%d", n))
}

func (b *callTestBackend) namedList() []string {
	b.cmu.Lock()
	defer b.cmu.Unlock()
	return slices.Clone(b.named)
}

// becomes makes c the current call without a word to the UI.
func (b *callTestBackend) becomes(c model.Call) {
	b.cmu.Lock()
	b.cur = c
	b.cmu.Unlock()
}

// The card shows one call, and the backend has another one already: whatever the
// user clicks says that it is for the one they see.
func TestCallControlsNameTheCallShown(t *testing.T) {
	a, _, _ := addTestSetup(t)
	b := &namedTestBackend{a}
	c := windowTestCall("1", "2-")
	c.ID, c.Group.Link = "shown", true
	c.Group.People = append(c.Group.People, model.CallPerson{ID: "gone", JID: "3@s.whatsapp.net", Name: "Ben", State: model.CallPersonLeft})
	c.Waiting = []model.CallPerson{{ID: "guest", Name: "Gast", Guest: true}}
	for _, op := range []string{"mute:true", "camera:true", "camera:false", "screen:true"} {
		b.setErr(op, errors.New("test")) // or it would tell of the other call
	}
	want := func(ops ...string) uiStep {
		for i := range ops {
			ops[i] += " @shown"
		}
		slices.Sort(ops)
		return uiStep{"asked " + strings.Join(ops, ", "), func(u *ui) bool {
			got := b.namedList()
			if len(got) < len(ops) {
				return false
			}
			slices.Sort(got)
			if !slices.Equal(got, ops) {
				failf("%q", got)
			}
			b.cmu.Lock()
			b.named = nil
			b.cmu.Unlock()
			return true
		}}
	}
	runUISteps(t, b, Options{}, slices.Concat([]uiStep{stepLoaded}, addTestOpen(a, c), []uiStep{
		camDo("another one takes its place", func(u *ui) { b.becomes(callTestRinging("next", callTestBob)) }),
		camDo("add somebody", func(u *ui) {
			addTestPick(u, "Pia")
			groupTestDialog(u).addPicked()
		}),
		want("add"),
		camDo("everything on the card", func(u *ui) {
			h := u.c.host()
			ctl, o := callCtlOf(h), callTestOverlay(u)
			ctl.toggleMute()
			ctl.cameraOn()
			ctl.cameraOff()
			ctl.toggleScreen()
			ctl.stopScreen()
			ctl.startScreen(b.ShareWholeScreen)
			sendCallReaction(h, "👍")
			raiseCallHand(h, c)
			ring := newCallRingButton(h)
			ring.bind(c.Group.People[2])
			ring.ring()
			if len(o.guests.rows) != 1 {
				failf("%d people wait", len(o.guests.rows))
			}
			o.guests.answer(o.guests.rows[0], true)
			ctl.pics = callPictures{id: "shown", n: model.MaxCallPictures}
			ctl.syncPictures()
		}),
		want("mute:true", "camera:true", "camera:false", "screen:true", "screen:false", "screen:whole", "react:👍", "hand:true", "ring:gone", "admit:guest:true", "pictures:4"),
		camDo("hang up", func(u *ui) { callTestOverlay(u).hangUp.Emit("clicked") }),
		want("hangup"),
	})...)
}

func TestCallAnswerNamesTheCallShown(t *testing.T) {
	isolateExtensions(t)
	registerCallExtensions()
	s := callTestInstall(t)
	s.active = true
	b := newCallTestBackend()
	idle := uiStep{"done", func(u *ui) bool { return !callCtlOf(u.c.host()).busy }}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"nothing is shown", func(u *ui) bool {
			b.becomes(callTestRinging("next", callTestBob))
			ctl := callCtlOf(u.c.host())
			for _, btn := range []callButton{callAnswer, callReject, callHangUp} {
				ctl.act(btn)
				if ctl.busy {
					failf("%v is for a call that nobody saw", btn)
				}
			}
			b.emit(callTestRinging("a", callTestAlice))
			return true
		}},
		uiStep{"it rings", func(u *ui) bool { return callTestOverlay(u).name.Text() == "Alice" }},
		uiStep{"declined", func(u *ui) bool {
			b.becomes(callTestRinging("next", callTestBob))
			callTestOverlay(u).reject.Emit("clicked")
			return true
		}},
		idle,
		uiStep{"answered", func(u *ui) bool { callTestOverlay(u).answer.Emit("clicked"); return true }},
		idle,
		uiStep{"by name", func(u *ui) bool {
			if got := b.namedList(); !slices.Equal(got, []string{"reject @a", "answer @a"}) {
				failf("%q", got)
			}
			return true
		}},
	)...)
}

// The call ended by itself just before the click arrived: that is no failure.
func TestCallHangUpTooLate(t *testing.T) {
	isolateExtensions(t)
	registerCallExtensions()
	callTestInstall(t)
	b := newCallTestBackend()
	b.setErr("hangup", fmt.Errorf("over: %w", model.ErrNotAllowed))
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("a call", func(u *ui) { b.emit(callTestWith(callTestRinging("a", callTestAlice), model.CallStateActive)) }),
		uiStep{"hang up", func(u *ui) bool {
			if callTestOverlay(u).status.Text() != "Active" {
				return false
			}
			callTestOverlay(u).hangUp.Emit("clicked")
			return true
		}},
		uiStep{"nothing to say", func(u *ui) bool {
			if callCtlOf(u.c.host()).busy {
				return false
			}
			if callTestToast(u) != "" || b.count("hangup") != 1 {
				failf("toast %q, %q", callTestToast(u), b.opList())
			}
			return true
		}},
	)...)
}

// A dialog was closed as its call began: that call is hung up, and no other one
// that is the current one by now.
func TestCallOffOnlyThatCall(t *testing.T) {
	b, _, _ := linkTestSetup(t)
	link := linkTestCall(model.CallStateActive, nil)
	var asked int
	off := func(name string, c model.Call) uiStep {
		return camDo(name, func(u *ui) {
			b.becomes(c)
			asked++
			callOff(u.c.host(), func(c model.Call) bool { asked--; return callByLink(c) })
		})
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		off("another one", callTestRinging("next", callTestBob)),
		uiStep{"looked at", func(u *ui) bool { return asked == 0 }},
		off("over already", linkTestCall(model.CallStateEnded, nil)),
		off("that one", link),
		uiStep{"hung up", func(u *ui) bool { return len(b.namedList()) == 1 }},
		camDo("only that", func(u *ui) {
			if got := b.namedList(); !slices.Equal(got, []string{"hangup @" + linkTestID}) {
				failf("%q", got)
			}
		}),
	)...)
}

// So many events come at once that those of a call are lost. A refresh follows
// them, and the card shows what is.
func TestCallAfterLostEvents(t *testing.T) {
	a, s, _ := addTestSetup(t)
	b := &namedTestBackend{a}
	refresh := func(u *ui) { b.events <- model.Event{Type: model.EventChatListRefresh} }
	ctl := func(u *ui) *callCtl { return callCtlOf(u.c.host()) }
	first := addTestCall(callTestRinging("first", callTestAlice))
	next := callTestRinging("next", callTestBob)
	var seq uint64
	gate := make(chan struct{})
	setGate := func(g chan struct{}) {
		b.cmu.Lock()
		b.curGate = g
		b.cmu.Unlock()
	}
	runUISteps(t, b, Options{}, slices.Concat([]uiStep{stepLoaded}, addTestOpen(a, first), []uiStep{
		camDo("it ends, and nobody says so", func(u *ui) {
			b.becomes(model.Call{State: model.CallStateIdle})
			refresh(u)
		}),
		uiStep{"the card is gone", func(u *ui) bool { return !callTestOverlay(u).root.Visible() }},
		camDo("and what belonged to it", func(u *ui) {
			if groupTestDialog(u) != nil {
				failf("people can still be added")
			}
		}),
		camDo("the next one rings, and nobody says so", func(u *ui) {
			b.becomes(next)
			refresh(u)
		}),
		uiStep{"it rings here", func(u *ui) bool {
			return callTestOverlay(u).name.Text() == "Bob" && slices.Equal(callTestButtons(callTestOverlay(u)), []string{"Answer", "Reject"})
		}},
		camDo("as any other", func(u *ui) {
			if !s.ringing || len(s.notes) != 1 || s.notes[0].CallID != "next" {
				failf("ringing %v, notes %+v", s.ringing, s.notes)
			}
			seq = ctl(u).seq
			refresh(u)
		}),
		uiStep{"nothing is new", func(u *ui) bool { return len(b.events) == 0 }},
		camDo("a slow answer", func(u *ui) {
			if ctl(u).seq != seq {
				failf("the same state was applied again")
			}
			setGate(gate)
			refresh(u)
		}),
		uiStep{"asked", func(u *ui) bool { return len(b.events) == 0 }},
		camDo("an event is faster", func(u *ui) { b.emit(callTestWith(next, model.CallStateActive)) }),
		uiStep{"answered", func(u *ui) bool { return ctl(u).call.State == model.CallStateActive }},
		camDo("the answer is old", func(u *ui) {
			b.becomes(next)
			setGate(nil)
			close(gate)
		}),
		uiStep{"settled", func(u *ui) bool { return true }},
		uiStep{"the event counts", func(u *ui) bool {
			if ctl(u).call.State != model.CallStateActive {
				failf("%+v", ctl(u).call)
			}
			return true
		}},
	})...)
}
