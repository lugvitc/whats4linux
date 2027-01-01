package fake

import (
	"errors"
	"reflect"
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
	if err := b.HangUp(""); err != nil {
		t.Fatal(err)
	}
	if c := callUntil(t, b, inState(model.CallStateRinging)); c.ID != id || c.PeerJID != who[1] || c.Second != nil {
		t.Fatalf("%+v", c)
	}
	if err := b.AnswerCall(""); err != nil {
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
		if err := b.HangUp(""); err != nil {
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

// The user sees one call and clicks, and meanwhile another one took its place:
// nothing happens to that one.
func TestControlsNameTheirCall(t *testing.T) {
	b := newMB(t, "m6")
	who := groupCallMembers(t, b, GroupChatID)
	if err := b.PlaceCall(bg, who[0]); err != nil {
		t.Fatal(err)
	}
	old := callUntil(t, b, inState(model.CallStateActive)).ID
	b.SimulateSecondCall(who[1], false)
	next := b.CurrentCall().Second.ID
	if err := b.HangUp(next); !errors.Is(err, model.ErrNotAllowed) { // it only waits
		t.Fatal(err)
	}
	if err := b.HangUp(old); err != nil {
		t.Fatal(err)
	}
	callUntil(t, b, func(c model.Call) bool { return c.ID == next && c.State == model.CallStateRinging })
	try := func() {
		t.Helper()
		before := b.CurrentCall()
		for name, err := range map[string]error{
			"answer": b.AnswerCall(old), "reject": b.RejectCall(old), "answer second": b.AnswerSecondCall(old), "reject second": b.RejectSecondCall(old),
			"hang up": b.HangUp(old), "mute": b.SetCallMuted(old, true), "camera on": b.SetCallCamera(old, true), "camera off": b.SetCallCamera(old, false),
			"screen on": b.SetCallScreen(old, true), "screen off": b.SetCallScreen(old, false), "whole screen": b.ShareWholeScreen(old),
			"react": b.SendCallReaction(old, "👍"), "hand": b.RaiseCallHand(old, true), "pictures": b.SetCallPictures(old, 9),
			"add": b.AddToCall(bg, old, who[2:3]), "ring again": b.RingAgain(bg, old, who[2]), "let in": b.AdmitToCall(bg, old, who[2], true),
		} {
			if !errors.Is(err, model.ErrNotAllowed) {
				t.Errorf("%s: %v", name, err)
			}
		}
		if now := b.CurrentCall(); !reflect.DeepEqual(now, before) || len(b.CallReactionsSent()) != 0 {
			t.Errorf("the next call is %+v, was %+v", now, before)
		}
	}
	try()
	if err := b.AnswerCall(next); err != nil {
		t.Fatal(err)
	}
	callUntil(t, b, inState(model.CallStateActive))
	try()
	if err := b.HangUp(next); err != nil {
		t.Fatal(err)
	}
	callUntil(t, b, inState(model.CallStateIdle))
	wantErr(t, b.HangUp(next), model.ErrNotAllowed) // over already
}

// The current call only rings: it is not ended when the user takes the other
// one, but rings on beside it, as it was.
func TestAnswerSecondCallWhileTheFirstRings(t *testing.T) {
	b := newMB(t, "m6")
	who := groupCallMembers(t, b, GroupChatID)
	b.SimulateIncomingVideoCall(who[0])
	first := b.CurrentCall()
	if err := b.SetCallMuted("", true); err != nil {
		t.Fatal(err)
	}
	b.SimulateSecondCall(who[1], false)
	second := b.CurrentCall().Second.ID
	drainCalls(b)
	if err := b.AnswerSecondCall(second); err != nil {
		t.Fatal(err)
	}
	c := waitFor(t, b, func(ev model.Event) bool {
		if ev.Type == model.EventCallMissed || ev.Type == model.EventCall && (ev.Call.ID == first.ID || ev.Call.State == model.CallStateEnded) {
			t.Fatalf("%v %+v", ev.Type, ev.Call)
		}
		return ev.Type == model.EventCall && ev.Call.State == model.CallStateActive
	}).Call
	if c.ID != second || c.Muted || c.Second == nil || c.Second.ID != first.ID || c.Second.PeerJID != who[0] || c.Second.Name != first.Name || !c.Second.Video {
		t.Fatalf("%+v %+v", c, c.Second)
	}
	if err := b.HangUp(""); err != nil {
		t.Fatal(err)
	}
	if again := callUntil(t, b, inState(model.CallStateRinging)); again.ID != first.ID || !again.Video || !again.Muted || again.Second != nil {
		t.Fatalf("rings again as %+v", again)
	}
	if err := b.AnswerCall(""); err != nil {
		t.Fatal(err)
	}
	callUntil(t, b, inState(model.CallStateActive))
}

// Only a call between two can wait: a ringing group call ends here.
func TestAnswerSecondCallWhileAGroupRings(t *testing.T) {
	b := newMB(t, "m6")
	who := groupCallMembers(t, b, GroupChatID)
	b.SimulateIncomingGroupCall(GroupChatID, who[0], false)
	b.SimulateSecondCall(who[1], false)
	if err := b.AnswerSecondCall(b.CurrentCall().Second.ID); err != nil {
		t.Fatal(err)
	}
	if c := callUntil(t, b, inState(model.CallStateActive)); c.PeerJID != who[1] || c.Second != nil {
		t.Fatalf("%+v %+v", c, c.Second)
	}
}

// Everybody who calls meanwhile waits for their turn. None is forgotten.
func TestSeveralCallersWait(t *testing.T) {
	b := newMB(t, "m6")
	who := groupCallMembers(t, b, GroupChatID)
	if err := b.PlaceCall(bg, who[0]); err != nil {
		t.Fatal(err)
	}
	callUntil(t, b, inState(model.CallStateActive))
	for _, w := range who[1:4] {
		b.SimulateSecondCall(w, false)
	}
	if s := b.CurrentCall().Second; s.PeerJID != who[1] {
		t.Fatalf("%+v waits first", s)
	}
	b.SimulateSecondCallGone()
	if ev := waitFor(t, b, isType(model.EventCallMissed)); ev.Call.PeerJID != who[1] {
		t.Fatalf("missed %+v", ev.Call)
	}
	c := b.CurrentCall()
	if c.Second == nil || c.Second.PeerJID != who[2] {
		t.Fatalf("%+v waits next", c.Second)
	}
	if err := b.AnswerSecondCall(c.Second.ID); err != nil {
		t.Fatal(err)
	}
	c = callUntil(t, b, func(c model.Call) bool { return c.PeerJID == who[2] && c.State == model.CallStateActive })
	if c.Second == nil || c.Second.PeerJID != who[3] {
		t.Fatalf("%+v waits last", c.Second)
	}
	if err := b.RejectSecondCall(c.Second.ID); err != nil {
		t.Fatal(err)
	}
	if err := b.HangUp(""); err != nil {
		t.Fatal(err)
	}
	callUntil(t, b, inState(model.CallStateIdle))
}

func drainCalls(b *Backend) {
	for {
		select {
		case <-b.Events():
		default:
			return
		}
	}
}
