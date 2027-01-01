package backend

import (
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/voip"
)

// Quitting ends the call while no operation begins any more. Its row in the
// chat says so all the same: nothing would ever correct it.
func TestCallThatEndsAsTheAppQuits(t *testing.T) {
	prev := leaveCall
	t.Cleanup(func() { leaveCall = prev })
	b, _ := newTestBackend(t)
	b.cur().voip = &voip.Manager{}
	h := callHistory{b: b, s: b.st(), log: b.log}
	h.CallStarted("in", dm, dm, model.CallIncoming, model.CallStateRinging, t0.Unix(), false)
	h.CallStarted("on", dm, dm, model.CallOutgoing, model.CallStateCalling, t0.Unix(), true)
	leaveCall = func(*voip.Manager) error {
		h.CallEnded("in", "missed", "left", 0, t0.Add(20*time.Second).Unix())
		h.CallEnded("on", "ended", "hangup", t0.Unix(), t0.Add(30*time.Second).Unix())
		for id, want := range map[string]string{
			"in": "Missed voice call\nClick to call back",
			"on": "Video call\n30 seconds",
		} {
			if m, err := b.st().Message(dm, "call-log:"+id); err != nil || m.Text != want {
				t.Errorf("%s: %q, %v, want %q", id, m.Text, err, want)
			}
		}
		return nil
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	h.CallEnded("late", "ended", "hangup", 0, t0.Unix()) // the stores are closed: only logged
}

// Logging out waits for WhatsApp to unlink this device, for a while. The call is
// over before that: nobody listens any more, and the others can still be told.
func TestCallEndsBeforeTheAccountIsUnlinked(t *testing.T) {
	prev := leaveCall
	t.Cleanup(func() { leaveCall = prev })
	b, fk := newPairedFake(t)
	b.newSession = func() (*session, error) { return b.openTestSession(newFakeWA()) }
	m := &voip.Manager{}
	b.cur().voip = m
	left := 0
	leaveCall = func(v *voip.Manager) error {
		if left++; v != m {
			t.Error("left another account's call")
		}
		if n := fk.count("Logout"); left == 1 && n != 0 {
			t.Error("left after the account was unlinked")
		}
		return nil
	}
	if err := b.Logout(t.Context()); err != nil {
		t.Fatal(err)
	}
	if left == 0 || fk.count("Logout") != 1 {
		t.Errorf("left %d times, unlinked %d times", left, fk.count("Logout"))
	}
}
