// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"slices"
	"testing"

	"github.com/diamondburned/gotk4/pkg/glib/v2"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/notify"
)

func missedTestOver(c model.Call) model.Call {
	c.State, c.EndReason = model.CallStateEnded, model.CallEndMissed
	return c
}

// missedTestNotes are the notifications about missed calls.
func missedTestNotes(s *callTestSeams) []callNotice {
	var out []callNotice
	for _, n := range s.notes {
		if n.Missed {
			out = append(out, n)
		}
	}
	return out
}

func missedTestGroup(id, caller string) model.Call {
	c := callTestRinging(id, "grp@g.us")
	c.Group = &model.CallGroup{JID: "grp@g.us", Caller: caller}
	return c
}

func TestCallMissedNotification(t *testing.T) {
	isolateExtensions(t)
	registerCallExtensions()
	s := callTestInstall(t)
	b := newCallTestBackend()
	const aliceNote, bobNote, groupNote = "call-missed:" + callTestAlice, "call-missed:" + callTestBob, "call-missed:grp@g.us"
	video := callTestRinging("a2", callTestAlice)
	video.Video = true
	var ctl *callCtl
	miss := func(calls ...model.Call) func(*ui) bool {
		return func(u *ui) bool {
			ctl = callCtlOf(u.c.host())
			for _, c := range calls {
				b.emit(c)
				b.emit(missedTestOver(c))
				b.emit(missedTestOver(c)) // its end is told more than once
			}
			return true
		}
	}
	shows := func(n int, want callNotice) func(*ui) bool {
		return func(*ui) bool {
			got := missedTestNotes(s)
			if len(got) < n {
				return false
			}
			if len(got) != n || got[n-1] != want {
				failf("got %+v, want %d, the last %+v", got, n, want)
			}
			return true
		}
	}
	tookBack := func(id string) bool { return slices.Contains(s.withdrawn, id) }
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"declined or taken elsewhere", func(u *ui) bool {
			c := callTestRinging("a0", callTestAlice)
			b.emit(c)
			b.emit(callTestWith(c, model.CallStateEnded))
			return true
		}},
		uiStep{"a call is missed", miss(callTestRinging("a1", callTestAlice))},
		uiStep{"told once", shows(1, callNotice{ID: aliceNote, Title: "Missed voice call", Body: "Alice", ChatJID: callTestAlice, Missed: true, CallBack: actionCallBack})},
		uiStep{"another one", miss(video)},
		uiStep{"counted", shows(2, callNotice{ID: aliceNote, Title: "2 missed calls", Body: "Alice", ChatJID: callTestAlice, Missed: true, CallBack: actionCallBackVideo})},
		uiStep{"a group", miss(missedTestGroup("g1", "Bob"))},
		uiStep{"cannot be called back from here", shows(3, callNotice{ID: groupNote, Title: "Missed group call", Body: "Group · Bob", ChatJID: "grp@g.us", Missed: true})},
		uiStep{"the same caller again, then another", miss(missedTestGroup("g2", "Bob"), missedTestGroup("g3", "Alice"))},
		uiStep{"who called", func(*ui) bool {
			got := missedTestNotes(s)
			if len(got) < 5 {
				return false
			}
			if got[3].Body != "Group · Bob" || got[3].Title != "2 missed calls" || got[4].Body != "Group" || got[4].Title != "3 missed calls" {
				failf("%+v", got[3:])
			}
			return true
		}},
		uiStep{"open the chat", func(u *ui) bool {
			if tookBack(aliceNote) || tookBack(groupNote) {
				failf("taken back already: %v", s.withdrawn)
			}
			u.sidebar.Select(callTestAlice)
			if !tookBack(aliceNote) || tookBack(groupNote) || len(ctl.missed) != 1 {
				failf("withdrawn %v, left %v", s.withdrawn, ctl.missed)
			}
			return true
		}},
		uiStep{"missed while the window is not in front", miss(callTestRinging("a3", callTestAlice))},
		uiStep{"counted anew", shows(6, callNotice{ID: aliceNote, Title: "Missed voice call", Body: "Alice", ChatJID: callTestAlice, Missed: true, CallBack: actionCallBack})},
		uiStep{"the window comes to the front", func(*ui) bool {
			s.withdrawn = nil
			ctl.reconsider()
			if tookBack(aliceNote) {
				failf("taken back unseen")
			}
			s.active = true
			ctl.reconsider()
			if !tookBack(aliceNote) || tookBack(groupNote) {
				failf("withdrawn %v", s.withdrawn)
			}
			return true
		}},
		uiStep{"missed in view of the user, then in another chat", miss(callTestRinging("a4", callTestAlice), callTestRinging("b1", callTestBob))},
		uiStep{"only the other", shows(7, callNotice{ID: bobNote, Title: "Missed voice call", Body: "Bob", ChatJID: callTestBob, Missed: true, CallBack: actionCallBack})},
		uiStep{"look at the calls tab", func(u *ui) bool {
			s.active = false
			u.sidebar.ShowTab(callsTabID)
			return true
		}},
		uiStep{"all seen", func(u *ui) bool {
			if visibleCalls(u.c.host()) == nil {
				return false
			}
			if len(ctl.missed) != 0 || !tookBack(bobNote) || !tookBack(groupNote) {
				failf("left %v, withdrawn %v", ctl.missed, s.withdrawn)
			}
			s.active = true
			return miss(callTestRinging("b2", callTestBob))(u)
		}},
		uiStep{"missed in view of the calls tab", func(u *ui) bool {
			if ctl.missedID != "b2" {
				return false
			}
			if len(missedTestNotes(s)) != 7 {
				failf("%+v", missedTestNotes(s))
			}
			s.active = false
			return true
		}},
	)...)
}

// Calling back: the kind of call that was missed, only while the notification
// is current, and never without the chat to show for it.
func TestCallMissedCallBack(t *testing.T) {
	isolateExtensions(t)
	registerCallExtensions()
	s := callTestInstall(t)
	r := installToastRecorder(t)
	b := newCallTestBackend()
	video := callTestRinging("b1", callTestBob)
	video.Video = true
	var ctl *callCtl
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"a call is missed", func(u *ui) bool {
			ctl = callCtlOf(u.c.host())
			b.emit(callTestRinging("a1", callTestAlice))
			b.emit(missedTestOver(callTestRinging("a1", callTestAlice)))
			return true
		}},
		uiStep{"as a toast", func(u *ui) bool {
			shown, _ := r.list()
			i := slices.IndexFunc(shown, func(o notify.Options) bool { return o.ID == "call-missed:"+callTestAlice })
			if i < 0 {
				return false
			}
			if o := shown[i]; o.CallBack != notify.CallBack || o.CallID != "" || o.Title != "Missed voice call" || o.ChatID != callTestAlice {
				failf("%+v", o)
			}
			if len(missedTestNotes(s)) != 0 {
				failf("both ways: %+v", s.notes)
			}
			// Neither an older notification nor a broken one calls anybody.
			u.app.ActivateAction(actionCallBack, glib.NewVariantString(callTestBob))
			u.app.ActivateAction(actionCallBack, glib.NewVariantString(""))
			if u.chatView.ChatID() != callTestBob || ctl.placing || len(ctl.missed) != 1 {
				failf("open %q, placing %v, missed %v", u.chatView.ChatID(), ctl.placing, ctl.missed)
			}
			u.window.SetVisible(false) // closed to the tray
			go r.handler(notify.Action{Kind: notify.CallBack, Session: u.toastSession, ChatID: callTestAlice})
			return true
		}},
		uiStep{"called back", func(u *ui) bool {
			if b.count("place:"+callTestAlice) == 0 || ctl.placing {
				return false
			}
			if !u.window.Visible() || u.chatView.ChatID() != callTestAlice || len(ctl.missed) != 0 {
				failf("window %v, open %q, missed %v", u.window.Visible(), u.chatView.ChatID(), ctl.missed)
			}
			b.emit(video)
			b.emit(missedTestOver(video))
			return true
		}},
		uiStep{"a video call", func(u *ui) bool {
			if len(ctl.missed) != 1 {
				return false
			}
			u.app.ActivateAction(actionCallBackVideo, glib.NewVariantString(callTestBob))
			return true
		}},
		uiStep{"called back with video", func(u *ui) bool {
			if b.count("video:"+callTestBob) == 0 || ctl.placing {
				return false
			}
			if b.count("place:"+callTestBob) != 0 || b.count("place:"+callTestAlice) != 1 {
				failf("%v", b.opList())
			}
			return true
		}},
	)...)
}

// What else takes the notification back, or keeps it from showing.
func TestCallMissedTakenBack(t *testing.T) {
	isolateExtensions(t)
	registerCallExtensions()
	s := callTestInstall(t)
	b := newCallTestBackend()
	a := func(id string) model.Call { return callTestRinging(id, callTestAlice) }
	var ctl *callCtl
	miss := func(c model.Call) uiStep {
		return uiStep{"miss " + c.ID, func(u *ui) bool {
			ctl = callCtlOf(u.c.host())
			b.emit(c)
			b.emit(missedTestOver(c))
			return true
		}}
	}
	missed := func(then func(u *ui)) uiStep {
		return uiStep{"missed", func(u *ui) bool {
			if len(ctl.missed) != 1 {
				return false
			}
			s.withdrawn = nil
			then(u)
			return true
		}}
	}
	gone := uiStep{"taken back", func(*ui) bool {
		return len(ctl.missed) == 0 && slices.Contains(s.withdrawn, "call-missed:"+callTestAlice)
	}}
	allow := func(u *ui, on bool) {
		p := u.c.host().Prefs()
		p.CallNotifications = on
		u.c.host().ApplyPrefs(p)
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		miss(a("a1")),
		missed(func(*ui) { b.emit(callTestWith(a("a2"), model.CallStateActive)) }), gone,
		miss(a("a3")),
		missed(func(u *ui) { allow(u, false) }), gone,
		miss(a("a4")),
		uiStep{"not wanted", func(u *ui) bool {
			if ctl.missedID != "a4" {
				return false
			}
			if len(ctl.missed) != 0 || len(missedTestNotes(s)) != 2 {
				failf("%v %+v", ctl.missed, missedTestNotes(s))
			}
			allow(u, true)
			b.emit(missedTestOver(model.Call{ID: "nobody"}))
			return true
		}},
		miss(a("a5")),
		missed(func(*ui) { b.events <- model.Event{Type: model.EventLoggedOut} }), gone,
		miss(a("a5")), // another account, the same ID
		missed(func(*ui) { ctl.shutdown() }), gone,
		uiStep{"after the end", func(*ui) bool {
			ctl.followMissed(missedTestOver(a("a6")))
			ctl.callBack(callTestAlice, false)
			if len(ctl.missed) != 0 || len(b.opList()) != 0 {
				failf("%v %v", ctl.missed, b.opList())
			}
			return true
		}},
	)...)
}

// Without a way to place calls there is none to call back.
func TestCallMissedWithoutService(t *testing.T) {
	isolateExtensions(t)
	registerCallExtensions()
	s := callTestInstall(t)
	b := newExtBackend()
	c := callTestRinging("a1", callTestAlice)
	c.Video = true
	c = missedTestOver(c)
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"missed", func(*ui) bool { b.events <- model.Event{Type: model.EventCall, Call: &c}; return true }},
		uiStep{"no way back", func(*ui) bool {
			n := missedTestNotes(s)
			if len(n) == 0 {
				return false
			}
			if n[0].CallBack != "" || n[0].Title != "Missed video call" {
				failf("%+v", n)
			}
			return true
		}},
	)...)
}
