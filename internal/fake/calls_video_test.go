package fake

import (
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestFakeVideoCall(t *testing.T) {
	b := newTB(t, Options{Scenario: "m6", StatusStep: 20 * time.Millisecond})
	bg := t.Context()
	if err := b.SetCallMuted(true); err == nil {
		t.Fatal("mute without a call accepted")
	}
	if err := b.PlaceVideoCall(bg, M6CallPeerID); err != nil {
		t.Fatal(err)
	}
	var states []string
	for len(states) < 3 {
		ev := waitFor(t, b, isType(model.EventCall))
		states = append(states, ev.Call.State)
		if !ev.Call.Video {
			t.Fatalf("call lost video flag: %+v", ev.Call)
		}
	}
	if len(states) != 3 || states[0] != "calling" || states[1] != "ringing" || states[2] != "active" {
		t.Fatalf("states %v", states)
	}
	c := b.CurrentCall()
	if !c.Video || !c.VideoActive {
		t.Fatalf("call %+v", c)
	}
	f, seq := b.CallVideo()
	if seq == 0 || f.Width <= 0 || f.Height <= 0 || len(f.Data) != f.Width*f.Height*4 {
		t.Fatalf("frame %dx%d seq %d", f.Width, f.Height, seq)
	}
	if again, seq2 := b.CallVideo(); seq2 != seq || len(again.Data) != len(f.Data) {
		t.Fatalf("frame not stable: seq %d -> %d", seq, seq2)
	}
	if err := b.SetCallMuted(true); err != nil {
		t.Fatal(err)
	}
	if ev := waitFor(t, b, isType(model.EventCall)); !ev.Call.Muted || ev.Call.State != model.CallStateActive {
		t.Fatalf("mute event %+v", ev.Call)
	}
	if err := b.SetCallMuted(true); err != nil { // no-op, no event
		t.Fatal(err)
	}
	noEvent(t, b)
	if err := b.HangUp(); err != nil {
		t.Fatal(err)
	}
	if s := waitFor(t, b, isType(model.EventCall)).Call.State; s != model.CallStateEnded {
		t.Fatal(s)
	}
	if _, seq := b.CallVideo(); seq != 0 {
		t.Fatal("frame after hang up")
	}
	waitFor(t, b, func(ev model.Event) bool { return ev.Type == model.EventCall && ev.Call.State == model.CallStateIdle })
}

func TestFakeIncomingVideoCall(t *testing.T) {
	b := newTB(t, Options{Scenario: "m6", StatusStep: 20 * time.Millisecond})
	b.SimulateIncomingVideoCall(M6CallPeerID)
	ev := waitFor(t, b, isType(model.EventCall))
	if ev.Call.State != model.CallStateRinging || !ev.Call.Video || !ev.Call.VideoActive || ev.Call.Direction != model.CallIncoming {
		t.Fatalf("ringing %+v", ev.Call)
	}
	if err := b.AnswerCall(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, b, func(ev model.Event) bool {
		return ev.Type == model.EventCall && ev.Call.State == model.CallStateConnecting
	})
	ev = waitFor(t, b, func(ev model.Event) bool { return ev.Type == model.EventCall && ev.Call.State == model.CallStateActive })
	if !ev.Call.Video || !ev.Call.VideoActive {
		t.Fatalf("active %+v", ev.Call)
	}
	if f, seq := b.CallVideo(); seq == 0 || len(f.Data) == 0 {
		t.Fatalf("no frame for incoming video call")
	}
	if err := b.HangUp(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, b, isType(model.EventCall))
	waitFor(t, b, isType(model.EventCall))

	// Rejecting an incoming video call ends it.
	b.SimulateIncomingVideoCall(M6CallPeerID)
	ev = waitFor(t, b, isType(model.EventCall))
	if !ev.Call.Video {
		t.Fatal("second call lost video")
	}
	if err := b.RejectCall(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, b, isType(model.EventCall))
	waitFor(t, b, isType(model.EventCall))
}

func TestFakeVoiceCallHasNoVideoFrame(t *testing.T) {
	b := newMB(t, "m6")
	if err := b.PlaceCall(t.Context(), M6CallPeerID); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		waitFor(t, b, isType(model.EventCall))
	}
	if f, seq := b.CallVideo(); seq != 0 || f.Data != nil {
		t.Fatalf("voice call returned video: %+v %d", f, seq)
	}
	_ = b.HangUp()
}
