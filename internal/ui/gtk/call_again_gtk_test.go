// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

// WhatsApp numbers a voice chat once: whoever leaves or declines it can be
// invited into it again, or join it again, with the same ID.

import (
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// callTestSee has the backend report c and waits until the UI has it.
func callTestSee(b *callTestBackend, name string, c model.Call) uiStep {
	sent := false
	return uiStep{name, func(u *ui) bool {
		ctl := callCtlOf(u.c.host())
		if !sent {
			sent = true
			b.emit(c)
			return false
		}
		return ctl.call.ID == c.ID && ctl.call.State == c.State && ctl.call.EndReason == c.EndReason
	}}
}

func againTestCall(state, why string) model.Call {
	return voiceTestCall(state, func(c *model.Call) { c.ID, c.EndReason = "v1", why })
}

func againTestInvite() model.Call {
	return voiceTestCall(model.CallStateRinging, func(c *model.Call) { c.ID, c.Direction = "v1", model.CallIncoming })
}

var againTestIdle = model.Call{ID: "v1", State: model.CallStateIdle}

// againTestRings checks that the invitation rings and notifies for the nth time.
func againTestRings(s *callTestSeams, name string, n int) uiStep {
	return camDo(name, func(u *ui) {
		if !callTestOverlay(u).root.Visible() || !s.ringing || s.rings != n || len(s.notes) != n {
			failf("card %v, ringing %v, %d rings, %d notifications, want %d", callTestOverlay(u).root.Visible(), s.ringing, s.rings, len(s.notes), n)
		}
	})
}

func TestVoiceChatInvitedAgainAfterDeclining(t *testing.T) {
	gb, s, _ := groupTestSetup(t, 4)
	b := gb.callTestBackend
	runUISteps(t, gb, Options{}, steps(stepLoaded,
		callTestSee(b, "invited", againTestInvite()),
		againTestRings(s, "rings", 1),
		camDo("decline", func(u *ui) { callTestOverlay(u).reject.Emit("clicked") }),
		uiStep{"declined", func(u *ui) bool { return b.count("reject") == 1 && !callCtlOf(u.c.host()).busy }},
		camDo("silent while it still rings", func(u *ui) {
			callCtlOf(u.c.host()).reconsider()
			if s.ringing {
				failf("it rings after it was declined")
			}
		}),
		callTestSee(b, "ended", callTestWith(againTestInvite(), model.CallStateEnded)),
		callTestSee(b, "idle", againTestIdle),
		camDo("an hour", func(*ui) { s.fire(callEndedHold); s.now = s.now.Add(time.Hour) }),
		callTestSee(b, "invited again", againTestInvite()),
		againTestRings(s, "rings again", 2),
	)...)
}

// The real order: the end of the call is there before RejectCall returns.
func TestVoiceChatInvitedAgainAfterSlowDecline(t *testing.T) {
	gb, s, _ := groupTestSetup(t, 4)
	b := gb.callTestBackend
	gate := make(chan struct{})
	b.setGate("reject", gate)
	runUISteps(t, gb, Options{}, steps(stepLoaded,
		callTestSee(b, "invited", againTestInvite()),
		camDo("decline", func(u *ui) { callTestOverlay(u).reject.Emit("clicked") }),
		callTestSee(b, "ended", callTestWith(againTestInvite(), model.CallStateEnded)),
		callTestSee(b, "idle", againTestIdle),
		camDo("returns", func(*ui) { close(gate) }),
		uiStep{"declined", func(u *ui) bool { return !callCtlOf(u.c.host()).busy }},
		callTestSee(b, "invited again", againTestInvite()),
		againTestRings(s, "rings again", 2),
	)...)
}

// The ring that went on for too long is one invitation's, not the voice chat's.
func TestVoiceChatInvitedAgainAfterLongRing(t *testing.T) {
	gb, s, _ := groupTestSetup(t, 4)
	b := gb.callTestBackend
	runUISteps(t, gb, Options{}, steps(stepLoaded,
		callTestSee(b, "invited", againTestInvite()),
		camDo("nobody hears it", func(*ui) {
			if s.fire(callRingMax) != 1 || s.ringing {
				failf("ringing %v", s.ringing)
			}
		}),
		callTestSee(b, "idle", againTestIdle),
		callTestSee(b, "invited again", againTestInvite()),
		againTestRings(s, "rings again", 2),
	)...)
}

func TestVoiceChatJoinedAgain(t *testing.T) {
	gb, s, _ := groupTestSetup(t, 4)
	b := gb.callTestBackend
	paused := func(name string, want bool) uiStep {
		return camDo(name, func(u *ui) {
			if got := callCtlOf(u.c.host()).pausedFor == "v1"; got != want {
				failf("paused the playback for it: %v", got)
			}
		})
	}
	refused := func(n int) []uiStep {
		return []uiStep{
			callTestSee(b, "idle", againTestIdle),
			camDo("quiet", func(u *ui) { u.c.toast("") }),
			callTestSee(b, "asking", againTestCall(model.CallStateCalling, "")),
			callTestSee(b, "refused", againTestCall(model.CallStateEnded, model.CallEndJoinRefused)),
			camDo("says why", func(u *ui) {
				if got := callTestToast(u); got != voiceJoinRefused() {
					failf("time %d: %q", n, got)
				}
				u.c.toast("")
				callCtlOf(u.c.host()).apply(againTestCall(model.CallStateEnded, model.CallEndJoinRefused))
				if got := callTestToast(u); got != "" {
					failf("time %d, said twice: %q", n, got)
				}
			}),
		}
	}
	runUISteps(t, gb, Options{}, steps(stepLoaded,
		callTestSee(b, "in", againTestCall(model.CallStateActive, "")),
		paused("a voice note stops", true),
		camDo("5 minutes", func(*ui) { s.now = s.now.Add(5 * time.Minute) }),
		callTestSee(b, "left", againTestCall(model.CallStateEnded, "")),
		camDo("how long it was", func(u *ui) {
			if got := callTestOverlay(u).duration.Text(); callTestOverlay(u).duration.Visible() && got != "5:00" {
				failf("duration %q", got)
			}
		}),
		callTestSee(b, "idle", againTestIdle),
		paused("the next one stops, too", false),
		camDo("2 hours", func(*ui) { s.fire(callEndedHold); s.now = s.now.Add(2 * time.Hour) }),
		callTestSee(b, "in again", againTestCall(model.CallStateActive, "")),
		camDo("counts from now", func(u *ui) {
			if got := callTestOverlay(u).duration.Text(); got != "0:00" {
				failf("duration %q", got)
			}
		}),
		callTestSee(b, "left again", againTestCall(model.CallStateEnded, "")),
		refused(1), refused(2),
	)...)
}
