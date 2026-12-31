package fake

import (
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

func secondIs(id string) func(model.Call) bool {
	return func(c model.Call) bool {
		return c.Second == nil && id == "" || c.Second != nil && c.Second.PeerJID == id
	}
}

func TestSecondCall(t *testing.T) {
	b := newMB(t, "m6")
	who := groupCallMembers(t, b, GroupChatID)
	b.SimulateSecondCall(who[1], false) // no call yet
	b.SimulateSecondCallGone()
	wantErr(t, b.AnswerSecondCall(""), model.ErrNotAllowed)
	wantErr(t, b.RejectSecondCall(""), model.ErrNotAllowed)
	if err := b.PlaceCall(bg, who[0]); err != nil {
		t.Fatal(err)
	}
	callUntil(t, b, inState(model.CallStateActive))
	b.SimulateSecondCall(who[1], true)
	c := callUntil(t, b, secondIs(who[1]))
	if c.PeerJID != who[0] || c.Second.ID == c.ID || c.Second.Name == "" || !c.Second.Video {
		t.Fatalf("%+v %+v", c, c.Second)
	}
	wantErr(t, b.RejectSecondCall(c.ID), model.ErrNotAllowed)
	if err := b.RejectSecondCall(c.Second.ID); err != nil {
		t.Fatal(err)
	}
	callUntil(t, b, secondIs(""))

	b.SimulateSecondCall(who[1], false)
	b.SimulateSecondCallGone()
	missed := waitFor(t, b, isType(model.EventCallMissed)).Call
	if missed.PeerJID != who[1] || missed.EndReason != model.CallEndMissed || b.CurrentCall().Second != nil {
		t.Fatalf("%+v", missed)
	}

	b.SimulateSecondCall(who[2], true)
	if err := b.AnswerSecondCall(b.CurrentCall().Second.ID); err != nil {
		t.Fatal(err)
	}
	c = callUntil(t, b, func(c model.Call) bool { return c.PeerJID == who[2] && c.State == model.CallStateActive })
	if c.Second != nil || !c.Video || c.Direction != model.CallIncoming {
		t.Fatalf("%+v", c)
	}
	callUntil(t, b, func(c model.Call) bool { return c.CameraOn })
}

// The current call ends: the second one rings like any other.
func TestSecondCallRingsNext(t *testing.T) {
	b := newMB(t, "m6")
	who := groupCallMembers(t, b, GroupChatID)
	if err := b.PlaceCall(bg, who[0]); err != nil {
		t.Fatal(err)
	}
	callUntil(t, b, inState(model.CallStateActive))
	b.SimulateSecondCall(who[1], false)
	id := callUntil(t, b, secondIs(who[1])).Second.ID
	if err := b.HangUp(); err != nil {
		t.Fatal(err)
	}
	if c := callUntil(t, b, inState(model.CallStateRinging)); c.ID != id || c.PeerJID != who[1] || c.Second != nil {
		t.Fatalf("%+v", c)
	}
	if err := b.AnswerCall(); err != nil {
		t.Fatal(err)
	}
	callUntil(t, b, inState(model.CallStateActive))
}

// The second caller has moved up by the time that the user's click arrives.
func TestSecondCallThatRingsByNow(t *testing.T) {
	b := newMB(t, "m6")
	who := groupCallMembers(t, b, GroupChatID)
	next := func() string {
		t.Helper()
		if err := b.PlaceCall(bg, who[0]); err != nil {
			t.Fatal(err)
		}
		callUntil(t, b, inState(model.CallStateActive))
		b.SimulateSecondCall(who[1], false)
		id := b.CurrentCall().Second.ID
		if err := b.HangUp(); err != nil {
			t.Fatal(err)
		}
		callUntil(t, b, func(c model.Call) bool { return c.ID == id && c.State == model.CallStateRinging })
		return id
	}
	if err := b.RejectSecondCall(next()); err != nil {
		t.Fatal(err)
	}
	callUntil(t, b, inState(model.CallStateIdle))
	id := next()
	if err := b.AnswerSecondCall(id); err != nil {
		t.Fatal(err)
	}
	callUntil(t, b, inState(model.CallStateActive))
	wantErr(t, b.AnswerSecondCall(id), model.ErrNotAllowed) // it does not ring any more
	wantErr(t, b.RejectSecondCall(id), model.ErrNotAllowed)
}
