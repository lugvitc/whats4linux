// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"fmt"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

const leftTestBar = "Voice chat in progress [Join true]"

// leftTestSteps start our own voice chat id and leave it with others in it.
func leftTestSteps(b joinTestBackend, id string) []uiStep {
	own := func(state string) model.Call {
		return voiceTestCall(state, func(c *model.Call) { c.ID, c.Direction = id, model.CallOutgoing })
	}
	return steps(
		callTestSee(b.callTestBackend, "in "+id, own(model.CallStateActive)),
		joinTestDo("no bar while we are in it", func(u *ui, ctl *callCtl) {
			ctl.notice(model.CallNotice{CallID: id, ChatJID: groupTestID, Name: "Group", Group: true, VoiceChat: true, Left: true})
			if s := joinTestSays(u); s != "" {
				failf("%q", s)
			}
		}),
		callTestSee(b.callTestBackend, "left "+id, own(model.CallStateEnded)),
		callTestSee(b.callTestBackend, "idle", model.Call{ID: id, State: model.CallStateIdle}),
		joinTestBarIs(leftTestBar),
	)
}

// The voice chat that we started and left goes on: the bar and the group's
// button bring us back, and no second one is started. It goes away when it is
// over, as far as anybody says so.
func TestVoiceChatWeLeft(t *testing.T) {
	b, s := joinTestSetup(t)
	s.active = true
	op := func(id string) string { return "join:" + id + ":" + groupTestID }
	press := func(u *ui) { groupTestHeader(u, headerVoiceChat).Emit("clicked") }
	idle := func(u *ui) bool { return !callCtlOf(u.c.host()).placing }
	asked := func(op string, n int) uiStep {
		return uiStep{fmt.Sprintf("%s %d", op, n), func(u *ui) bool { return b.count(op) == n && idle(u) }}
	}
	limits := func(want int) uiStep {
		return joinTestDo(fmt.Sprintf("%d timers", want), func(*ui, *callCtl) {
			if n := s.pending(callVoiceChatMax); n != want {
				failf("%d timers, want %d", n, want)
			}
		})
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded, stepOpen(groupTestID),
		leftTestSteps(b, "own1"), limits(1),
		joinTestDo("no news", func(u *ui, _ *callCtl) {
			if len(s.notes) != 0 || callTestToast(u) != "" {
				failf("%+v, toast %q", s.notes, callTestToast(u))
			}
			press(u)
		}),
		asked(op("own1"), 1),
		joinTestDo("over", func(_ *ui, ctl *callCtl) {
			ctl.notice(model.CallNotice{CallID: "own1", ChatJID: groupTestID, Group: true, VoiceChat: true, Over: true})
		}),
		joinTestBarIs(""), limits(0),

		leftTestSteps(b, "own2"),
		joinTestDo("nobody told us", func(u *ui, _ *callCtl) {
			b.setErr(op("own2"), fmt.Errorf("x: %w", model.ErrVoiceChatOver))
			joinTestBar(u).join.Emit("clicked")
		}),
		asked(op("own2"), 1), joinTestBarIs(""), camWaitFor("told", callTestToast, "The voice chat is over"), limits(0),

		leftTestSteps(b, "own3"), leftTestSteps(b, "own3"), limits(1), // back in it, and left again
		joinTestDo("another one there", func(_ *ui, ctl *callCtl) { ctl.notice(joinTestNotice("v2", nil)) }),
		joinTestBarIs(joinTestBarText), limits(0),
		joinTestDo("left it too", func(_ *ui, ctl *callCtl) {
			ctl.notice(joinTestNotice("v2", func(n *model.CallNotice) { n.Left = true }))
		}),
		joinTestBarIs(joinTestBarText), limits(1),
		joinTestDo("no word for an hour", func(*ui, *callCtl) {
			s.now = s.now.Add(time.Hour)
			s.fire(callVoiceChatMax)
		}),
		joinTestBarIs(""), limits(0),
		joinTestDo("a new one then", func(u *ui, _ *callCtl) { press(u) }), asked(voiceTestOp, 1),

		leftTestSteps(b, "own4"),
		joinTestDo("log out", func(_ *ui, ctl *callCtl) { ctl.reset() }), joinTestBarIs(""), limits(0),
	)...)
}
