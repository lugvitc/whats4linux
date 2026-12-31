// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

func (b *callTestBackend) AnswerSecondCall(id string) error { return b.op("answer second " + id) }
func (b *callTestBackend) RejectSecondCall(id string) error { return b.op("reject second " + id) }

var _ model.CallWaitingService = (*callTestBackend)(nil)

func waitingTestWith(c model.Call, s *model.SecondCall) model.Call { c.Second = s; return c }

func waitingTestSecond(id, peer string, video bool) *model.SecondCall {
	return &model.SecondCall{ID: id, PeerJID: peer, ChatJID: peer, Video: video}
}

func TestCallWaiting(t *testing.T) {
	isolateExtensions(t)
	registerCallExtensions()
	s := callTestInstall(t)
	s.active = true
	b := newCallTestBackend()
	a := callTestWith(callTestRinging("a", callTestAlice), model.CallStateActive)
	bob := waitingTestSecond("b", callTestBob, true)
	var o *callOverlay
	shown := func(u *ui) bool { return callTestOverlay(u).waiting.root.Visible() }
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"a call", func(u *ui) bool { b.emit(a); return true }},
		uiStep{"nobody else", func(u *ui) bool {
			o = callTestOverlay(u)
			if o.status.Text() != "Active" {
				return false
			}
			if shown(u) || s.rings != 0 {
				failf("waiting %v rings %d", shown(u), s.rings)
			}
			b.emit(waitingTestWith(a, bob))
			return true
		}},
		uiStep{"somebody else calls", func(u *ui) bool {
			if !shown(u) {
				return false
			}
			w := o.waiting
			if w.name.Text() != "Bob" || w.status.Text() != "Incoming video call" || w.hint.Text() != cameraAsks.text() || !w.hint.Visible() ||
				w.answer.Label() != "End call & answer" || w.reject.Label() != "Decline" {
				failf("%q %q %q %q %q", w.name.Text(), w.status.Text(), w.hint.Text(), w.answer.Label(), w.reject.Label())
			}
			if o.name.Text() != "Alice" || !slices.Equal(callTestButtons(o), []string{"Hang up"}) ||
				coreglib.InternObject(o.root.FirstChild()).Native() != coreglib.InternObject(w.root).Native() {
				failf("the call: %q %q", o.name.Text(), callTestButtons(o))
			}
			if !s.ringing || s.kind != soundWaiting || s.rings != 1 || len(s.notes) != 0 {
				failf("ringing %v kind %d, %d times, notes %+v", s.ringing, s.kind, s.rings, s.notes)
			}
			w.answer.Emit("clicked") // meant for what was there a moment ago
			w.reject.Emit("clicked")
			if len(b.opList()) != 0 {
				failf("clicked at once: %v", b.opList())
			}
			s.now = s.now.Add(callSettle)
			b.setErr("reject second b", errors.New("test"))
			w.reject.Emit("clicked")
			if w.answer.Sensitive() || w.reject.Sensitive() || o.hangUp.Sensitive() || s.ringing {
				failf("not busy")
			}
			return true
		}},
		uiStep{"declining fails", func(u *ui) bool {
			if o.ctl.busy {
				return false
			}
			if callTestToast(u) != "Couldn't decline the call" || !s.ringing || !o.waiting.reject.Sensitive() {
				failf("toast %q ringing %v", callTestToast(u), s.ringing)
			}
			b.setErr("reject second b", nil)
			o.waiting.reject.Emit("clicked")
			return true
		}},
		uiStep{"declined", func(u *ui) bool {
			if o.ctl.busy {
				return false
			}
			if s.ringing || b.count("reject second b") != 2 {
				failf("ringing %v ops %v", s.ringing, b.opList())
			}
			o.waiting.reject.GrabFocus()
			b.emit(a)
			return true
		}},
		uiStep{"gone", func(u *ui) bool {
			if shown(u) {
				return false
			}
			if !o.hasFocus(&o.chevron.Widget) {
				failf("the focus is not on the harmless button")
			}
			b.emit(waitingTestWith(a, waitingTestSecond("c", callTestBob, false)))
			return true
		}},
		uiStep{"answer", func(u *ui) bool {
			if !shown(u) {
				return false
			}
			if o.waiting.hint.Visible() || o.waiting.status.Text() != "Incoming voice call" {
				failf("%q", o.waiting.status.Text())
			}
			s.now = s.now.Add(callSettle)
			b.setGate("answer second c", make(chan struct{}))
			o.waiting.answer.Emit("clicked")
			b.emit(callTestWith(a, model.CallStateEnded))
			b.emit(callTestRinging("c", callTestBob))
			return true
		}},
		uiStep{"the other call is on its way", func(u *ui) bool {
			if o.name.Text() != "Bob" {
				return false
			}
			if s.ringing || len(callTestButtons(o)) != 0 || shown(u) || !o.ctl.busy {
				failf("ringing %v buttons %q busy %v", s.ringing, callTestButtons(o), o.ctl.busy)
			}
			b.emit(callTestWith(callTestRinging("c", callTestBob), model.CallStateActive))
			b.cmu.Lock()
			close(b.opGates["answer second c"])
			delete(b.opGates, "answer second c")
			b.cmu.Unlock()
			return true
		}},
		uiStep{"answered", func(u *ui) bool {
			if o.ctl.busy || o.status.Text() != "Active" {
				return false
			}
			if !slices.Equal(callTestButtons(o), []string{"Hang up"}) || !o.hangUp.Sensitive() || s.ringing {
				failf("%q", callTestButtons(o))
			}
			b.emit(waitingTestWith(callTestWith(callTestRinging("c", callTestBob), model.CallStateActive), waitingTestSecond("d", callTestAlice, false)))
			return true
		}},
		uiStep{"the caller gives up while we answer", func(u *ui) bool {
			if !shown(u) {
				return false
			}
			s.now = s.now.Add(callSettle)
			b.setErr("answer second d", errors.New("over"))
			b.setGate("answer second d", make(chan struct{}))
			o.waiting.answer.Emit("clicked")
			b.emit(callTestWith(callTestRinging("c", callTestBob), model.CallStateEnded))
			b.emit(model.Call{State: model.CallStateIdle})
			return true
		}},
		uiStep{"both are over", func(u *ui) bool {
			if o.ctl.call.State != model.CallStateIdle {
				return false
			}
			close(b.opGates["answer second d"])
			return true
		}},
		uiStep{"said so", func(u *ui) bool {
			if o.ctl.busy {
				return false
			}
			if callTestToast(u) != "The other call is over" {
				failf("toast %q", callTestToast(u))
			}
			return true
		}},
	)...)
}

// The current call ends by itself: the other one rings, and a click that was
// meant for Hang up does not decline it.
func TestCallWaitingRingsNext(t *testing.T) {
	isolateExtensions(t)
	registerCallExtensions()
	s := callTestInstall(t)
	s.active = true
	b := newCallTestBackend()
	a := callTestWith(callTestRinging("a", callTestAlice), model.CallStateActive)
	next := callTestRinging("b", callTestBob)
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"two calls", func(u *ui) bool { b.emit(waitingTestWith(a, waitingTestSecond("b", callTestBob, false))); return true }},
		uiStep{"the first ends", func(u *ui) bool {
			o := callTestOverlay(u)
			if !o.waiting.root.Visible() {
				return false
			}
			s.now = s.now.Add(callSettle)
			o.hangUp.GrabFocus()
			b.emit(callTestWith(a, model.CallStateEnded))
			b.emit(next)
			return true
		}},
		uiStep{"the second rings", func(u *ui) bool {
			o := callTestOverlay(u)
			if o.name.Text() != "Bob" {
				return false
			}
			if o.waiting.root.Visible() || !slices.Equal(callTestButtons(o), []string{"Answer", "Reject"}) || !s.ringing || s.kind != soundRing {
				failf("%q ringing %v kind %d", callTestButtons(o), s.ringing, s.kind)
			}
			if !o.hasFocus(&o.chevron.Widget) {
				failf("the focus is on a button for the new call")
			}
			o.reject.Emit("clicked")
			o.answer.Emit("clicked")
			if len(b.opList()) != 0 {
				failf("ran %v", b.opList())
			}
			s.now = s.now.Add(callSettle)
			o.answer.Emit("clicked")
			return true
		}},
		uiStep{"answered", func(u *ui) bool { return b.count("answer second b") == 1 }},
	)...)
}

// The current call ends while two others wait: the buttons for both are new, so
// that none of them takes a click that was meant for what was there before.
func TestCallWaitingBothButtonsAreNew(t *testing.T) {
	isolateExtensions(t)
	registerCallExtensions()
	s := callTestInstall(t)
	s.active = true
	b := newCallTestBackend()
	a := callTestWith(callTestRinging("a", callTestAlice), model.CallStateActive)
	next := waitingTestWith(callTestRinging("b", callTestBob), waitingTestSecond("c", callTestAlice, false))
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"two calls", func(u *ui) bool { b.emit(waitingTestWith(a, waitingTestSecond("b", callTestBob, false))); return true }},
		uiStep{"the first ends", func(u *ui) bool {
			if !callTestOverlay(u).waiting.root.Visible() {
				return false
			}
			s.now = s.now.Add(callSettle)
			b.emit(next)
			return true
		}},
		uiStep{"one rings, one waits", func(u *ui) bool {
			o := callTestOverlay(u)
			if o.name.Text() != "Bob" || !o.waiting.root.Visible() {
				return false
			}
			for _, btn := range []*gtk.Button{o.reject, o.answer, o.waiting.reject, o.waiting.answer} {
				btn.Emit("clicked")
			}
			if len(b.opList()) != 0 {
				failf("ran %v", b.opList())
			}
			s.now = s.now.Add(callSettle)
			o.reject.Emit("clicked")
			return true
		}},
		uiStep{"declined", func(u *ui) bool { return len(b.opList()) == 1 && !callCtlOf(u.c.host()).busy }},
		uiStep{"after a logout nothing is new", func(u *ui) bool {
			ctl := callCtlOf(u.c.host())
			ctl.reset()
			if ctl.freshID != "" || ctl.secondID != "" || !ctl.freshAt.IsZero() || !ctl.secondAt.IsZero() {
				failf("fresh %q since %v, second %q since %v", ctl.freshID, ctl.freshAt, ctl.secondID, ctl.secondAt)
			}
			return true
		}},
	)...)
}

// The buttons of a notification are about one call: they work at once, also if
// it has only just stopped waiting.
func TestCallWaitingNotificationAsItRings(t *testing.T) {
	isolateExtensions(t)
	registerCallExtensions()
	s := callTestInstall(t)
	b := newCallTestBackend()
	b.setErr("answer", errors.New("the call has only just begun to ring here"))
	a := callTestWith(callTestRinging("a", callTestAlice), model.CallStateActive)
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"two calls", func(u *ui) bool { b.emit(waitingTestWith(a, waitingTestSecond("b", callTestBob, false))); return true }},
		uiStep{"the first ends", func(u *ui) bool {
			if len(s.notes) == 0 {
				return false
			}
			b.emit(callTestRinging("b", callTestBob))
			return true
		}},
		uiStep{"answer there", func(u *ui) bool {
			ctl := callCtlOf(u.c.host())
			if ctl.call.ID != "b" {
				return false
			}
			mic := "mic"
			ctl.pendID, ctl.pendIn = "b", &mic // picked while it rings
			ctl.fromNotification(callAnswer, "b")
			return true
		}},
		uiStep{"answered", func(u *ui) bool {
			if callCtlOf(u.c.host()).busy {
				return false
			}
			if got := b.opList(); !slices.Equal(got, []string{"in:mic", "answer second b"}) {
				failf("ran %v", got)
			}
			return true
		}},
	)...)
}

func TestCallWaitingNotification(t *testing.T) {
	isolateExtensions(t)
	registerCallExtensions()
	s := callTestInstall(t)
	b := newCallTestBackend()
	a := callTestWith(callTestRinging("a", callTestAlice), model.CallStateActive)
	two := waitingTestWith(a, waitingTestSecond("b", callTestBob, false))
	note := callNotice{ID: "call:b", Title: "Incoming voice call", Body: "Bob", CallID: "b", ChatJID: callTestBob, Ends: "End call & answer"}
	last := func(n int, want callNotice) func(*ui) bool {
		return func(*ui) bool {
			if len(s.notes) < n {
				return false
			}
			if len(s.notes) != n || s.notes[n-1] != want {
				failf("%+v", s.notes)
			}
			return true
		}
	}
	plain := note
	plain.Ends = ""
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"two calls", func(u *ui) bool { b.emit(two); return true }},
		uiStep{"told", last(1, note)},
		uiStep{"the first ends", func(u *ui) bool { b.emit(callTestRinging("b", callTestBob)); return true }},
		uiStep{"nothing ends any more", last(2, plain)},
		uiStep{"it gives up", func(u *ui) bool {
			b.emit(callTestWith(callTestRinging("b", callTestBob), model.CallStateEnded))
			return true
		}},
		uiStep{"taken back", func(u *ui) bool { return slices.Contains(s.withdrawn, "call:b") }},
		uiStep{"again", func(u *ui) bool { b.emit(two); return true }},
		uiStep{"decline there", func(u *ui) bool {
			if len(s.notes) != 3 {
				return false
			}
			ctl := callCtlOf(u.c.host())
			ctl.fromNotification(callAnswer, "x")
			ctl.fromNotification(callReject, "b")
			return true
		}},
		uiStep{"declined", func(u *ui) bool {
			ctl := callCtlOf(u.c.host())
			if ctl.busy || b.count("reject second b") != 1 {
				return false
			}
			if len(b.opList()) != 1 || ctl.notified != "" {
				failf("%v, shown %q", b.opList(), ctl.notified)
			}
			b.emit(waitingTestWith(a, waitingTestSecond("c", callTestBob, false)))
			return true
		}},
		uiStep{"answer there", func(u *ui) bool {
			if len(s.notes) != 4 {
				return false
			}
			callCtlOf(u.c.host()).fromNotification(callAnswer, "c")
			return true
		}},
		uiStep{"answered", func(u *ui) bool { return b.count("answer second c") == 1 && !callCtlOf(u.c.host()).busy }},
		uiStep{"missed", func(u *ui) bool {
			c := missedTestOver(callTestRinging("d", callTestBob))
			b.events <- model.Event{Type: model.EventCallMissed, Call: &c}
			return true
		}},
		uiStep{"told of it", func(u *ui) bool {
			n := missedTestNotes(s)
			if len(n) == 0 {
				return false
			}
			if len(n) != 1 || n[0].ChatJID != callTestBob || n[0].CallBack != actionCallBack || callCtlOf(u.c.host()).call.ID != "a" {
				failf("%+v", n)
			}
			return true
		}},
	)...)
}

// waitingSheet are calls beside which somebody else calls.
func waitingSheet() []callSheetState {
	var out []callSheetState
	for i, st := range callSheetStates() {
		if callInProgress(st.call) {
			st.call.Second = &model.SecondCall{ID: "second" + st.name, PeerJID: "x@s.whatsapp.net", Name: "Maximiliane Featherstonehaugh-Cholmondeley", Video: i%2 == 0}
			out = append(out, st)
		}
	}
	return out
}

// Both calls are all on screen in the smallest window; the chats give way.
func TestCallWaitingOnScreen(t *testing.T) {
	t.Setenv("W4L_TEST_WINDOW", "701x498")
	b := newCallSheetBackend(t)
	all := steps(patient(stepLoaded, 3), stepOpenSlow(fake.M6CallPeerID))
	for _, pc := range []int{100, 80} {
		all = append(all, sbStepScale(pc)...)
		for i, st := range waitingSheet() {
			name := fmt.Sprintf("%s at %d%%", st.name, pc)
			all = append(all, camDo(name, func(u *ui) { callSheetShow(u, b, st, fmt.Sprintf("w-%d-%d", pc, i), uint64(i+1)) }), sbStepPainted(3),
				camDo("look at "+name, func(u *ui) {
					o := callTestOverlay(u)
					for part, w := range map[string]gtk.Widgetter{"who calls": o.waiting.name, "how": o.waiting.status, "hint": o.waiting.hint, "decline": o.waiting.reject,
						"take": o.waiting.answer, "name": o.name, "status": o.status, "mute": o.mute.btn, "camera": o.camera.btn, "answer": o.answer, "reject": o.reject,
						"hang up": o.hangUp, "camera line": o.cameraLine.root} {
						if !gtk.BaseWidget(w).IsVisible() {
							continue
						}
						if r, ok := sbRectIn(w, u.window); !ok || r.x < 0 || r.y < 0 || r.right() > 701 || r.bottom() > 498 || r.w == 0 || r.h == 0 {
							t.Errorf("%s: %s at %+v is not all on screen", name, part, r)
						}
					}
				}))
		}
	}
	runUISteps(t, b, Options{}, append(all, sbStepScale(100)...)...)
}

// Two calls that ring have their buttons in the same order: nobody declines
// the one by aiming where the other is answered.
func TestCallWaitingButtonOrder(t *testing.T) {
	b := newCallSheetBackend(t)
	st := callSheetStates()[0]
	st.call.Second = &model.SecondCall{ID: "second", PeerJID: "x@s.whatsapp.net", Name: "Max"}
	runUISteps(t, b, Options{}, steps(patient(stepLoaded, 3), camDo("both ring", func(u *ui) { callSheetShow(u, b, st, "first", 1) }), sbStepPainted(3),
		camDo("compare", func(u *ui) {
			o := callTestOverlay(u)
			if !callRinging(st.call) || !o.answer.IsVisible() || !o.waiting.answer.IsVisible() {
				failf("both calls should ring")
			}
			first := func(answer, reject *gtk.Button) bool {
				a, okA := sbRectIn(answer, u.window)
				r, okR := sbRectIn(reject, u.window)
				if !okA || !okR || a.y != r.y {
					failf("answer %+v, decline %+v", a, r)
				}
				return a.x < r.x
			}
			if first(o.answer, o.reject) != first(o.waiting.answer, o.waiting.reject) {
				failf("the buttons of the two calls are in a different order")
			}
		}))...)
}

// Whoever calls while a full page hides the card is named in a toast, and a
// call that was missed beside another one is in the list of calls at once.
func TestCallWaitingBehindPages(t *testing.T) {
	isolateExtensions(t)
	registerCallExtensions()
	callTestInstall(t)
	b := logTestBackend{callTestBackend: newCallTestBackend()}
	a := callTestWith(callTestRinging("a", callTestAlice), model.CallStateActive)
	runUISteps(t, b, Options{}, steps(stepLoaded, stepTab(callsTabID),
		uiStep{"the list is there", func(u *ui) bool { return len(visibleCalls(u.c.host()).recent) > 0 }},
		camDo("missed", func(u *ui) {
			tab := visibleCalls(u.c.host())
			before := tab.request
			c := missedTestOver(callTestRinging("d", callTestBob))
			u.handle(model.Event{Type: model.EventCallMissed, Call: &c})
			if tab.request != before+1 {
				failf("the list was loaded %d times", tab.request-before)
			}
		}),
		camDo("a call, and a page over it", func(u *ui) {
			callCtlOf(u.c.host()).apply(a)
			u.c.host().ShowPage(FullPage{ID: "cover", Body: gtk.NewBox(gtk.OrientationVertical, 0)})
		}), sbStepPainted(3),
		camDo("somebody else calls", func(u *ui) {
			callCtlOf(u.c.host()).apply(waitingTestWith(a, waitingTestSecond("b", callTestBob, false)))
			if got := callTestToast(u); got != "Bob is calling" {
				failf("toast %q", got)
			}
			u.c.host().ClosePage("cover")
		}))...)
}
