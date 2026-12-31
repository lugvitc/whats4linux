package fake

import (
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestSimulateMissedCall(t *testing.T) {
	b := newMB(t, "m6")
	b.SimulateMissedCall() // nothing rings
	if c := b.CurrentCall(); c.EndReason != "" {
		t.Fatalf("%+v", c)
	}
	for _, tc := range []struct {
		ring func()
		stop func()
		want string
	}{
		{func() { b.SimulateIncomingCall(AliceChatID) }, b.SimulateMissedCall, model.CallEndMissed},
		{func() { b.SimulateIncomingGroupCall(GroupChatID, AliceChatID, true) }, b.SimulateMissedCall, model.CallEndMissed},
		{func() { b.SimulateIncomingVideoCall(AliceChatID) }, b.SimulateCallTakenElsewhere, ""},
	} {
		tc.ring()
		tc.stop()
		c := callUntil(t, b, func(c model.Call) bool { return c.State == model.CallStateEnded })
		if c.EndReason != tc.want {
			t.Fatalf("%+v, want %q", c, tc.want)
		}
		callUntil(t, b, func(c model.Call) bool { return c.State == model.CallStateIdle })
	}
	// Not once it was answered.
	b.SimulateIncomingCall(AliceChatID)
	if err := b.AnswerCall(); err != nil {
		t.Fatal(err)
	}
	b.SimulateMissedCall()
	if c := b.CurrentCall(); c.State == model.CallStateEnded {
		t.Fatalf("%+v", c)
	}
}
