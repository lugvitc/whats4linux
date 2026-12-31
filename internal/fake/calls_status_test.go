package fake

import (
	"slices"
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
	if err := b.AnswerCall(""); err != nil {
		t.Fatal(err)
	}
	b.SimulateMissedCall()
	if c := b.CurrentCall(); c.State == model.CallStateEnded {
		t.Fatalf("%+v", c)
	}
}

func TestSimulateCallStatus(t *testing.T) {
	b := newMB(t, "m6")
	b.SimulateCallQuality(model.CallQualityWeak) // no call
	b.SimulatePersonMuted(AliceChatID, true)
	b.SimulateOnHold(true)
	b.SimulateSpeaking(AliceChatID, "nobody")
	if c := b.CurrentCall(); c.Quality != "" || c.PeerMuted || c.PeerOnHold || b.CallSpeaking() != nil {
		t.Fatalf("%+v speaks %v", c, b.CallSpeaking())
	}
	b.SimulateIncomingCall(AliceChatID)
	if b.CallSpeaking() != nil {
		t.Error("speaks while it rings")
	}
	if err := b.AnswerCall(""); err != nil {
		t.Fatal(err)
	}
	callUntil(t, b, func(c model.Call) bool { return c.State == model.CallStateActive })
	if got := b.CallSpeaking(); !slices.Equal(got, []string{AliceChatID}) {
		t.Errorf("speaks %v", got)
	}
	b.SimulateOnHold(true)
	callUntil(t, b, func(c model.Call) bool { return c.PeerOnHold })
	b.SimulateOnHold(false)
	callUntil(t, b, func(c model.Call) bool { return !c.PeerOnHold })
	b.SimulatePersonMuted("nobody", true)
	b.SimulatePersonMuted(AliceChatID, true)
	b.SimulateCallQuality(model.CallQualityWeak)
	callUntil(t, b, func(c model.Call) bool { return c.PeerMuted && c.Quality == model.CallQualityWeak })
	if got := b.CallSpeaking(); got != nil {
		t.Errorf("speaks while muted: %v", got)
	}
}

func TestSimulateGroupCallStatus(t *testing.T) {
	b := newMB(t, "m6")
	who := groupCallMembers(t, b, GroupChatID)
	if err := b.PlaceGroupCall(t.Context(), GroupChatID, who, false); err != nil {
		t.Fatal(err)
	}
	callUntil(t, b, func(c model.Call) bool { return c.Group != nil && c.Group.Joined() >= 2 })
	b.SimulatePersonMuted(who[0], true)
	callUntil(t, b, func(c model.Call) bool { return c.Group.People[0].Muted && !c.PeerMuted })
	b.SimulateSpeaking(who[0], who[1], who[4]) // muted, joined, declined
	if got := b.CallSpeaking(); !slices.Equal(got, []string{who[1]}) {
		t.Errorf("speaks %v", got)
	}
	b.SimulateSpeaking()
	if got := b.CallSpeaking(); got != nil {
		t.Errorf("speaks %v", got)
	}
}
