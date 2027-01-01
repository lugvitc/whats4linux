package fake

import (
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestFakeVideoCall(t *testing.T) {
	b := newTB(t, Options{Scenario: "m6", StatusStep: 20 * time.Millisecond})
	bg := t.Context()
	if err := b.SetCallMuted("", true); err == nil {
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
	if err := b.SetCallMuted("", true); err != nil {
		t.Fatal(err)
	}
	// Our camera opens meanwhile: its event may come first.
	if c := callUntil(t, b, func(c model.Call) bool { return c.Muted && c.CameraOn }); c.State != model.CallStateActive {
		t.Fatalf("muted %+v", c)
	}
	if err := b.SetCallMuted("", true); err != nil { // no-op, no event
		t.Fatal(err)
	}
	noEvent(t, b)
	if err := b.HangUp(""); err != nil {
		t.Fatal(err)
	}
	callUntil(t, b, inState(model.CallStateEnded))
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
	if err := b.AnswerCall(""); err != nil {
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
	if err := b.HangUp(""); err != nil {
		t.Fatal(err)
	}
	callUntil(t, b, inState(model.CallStateIdle))

	// Rejecting an incoming video call ends it.
	b.SimulateIncomingVideoCall(M6CallPeerID)
	ev = waitFor(t, b, isType(model.EventCall))
	if !ev.Call.Video {
		t.Fatal("second call lost video")
	}
	if err := b.RejectCall(""); err != nil {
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
	_ = b.HangUp("")
}

// Our own picture is there exactly while our camera is on, and it is not the
// other side's.
func TestFakeOwnVideo(t *testing.T) {
	b := newTB(t, Options{Scenario: "m6", StatusStep: 5 * time.Millisecond})
	own := func(want bool) (model.VideoFrame, uint64) {
		t.Helper()
		f, seq := b.CallOwnVideo()
		if (seq != 0) != want || want && len(f.Data) != f.Width*f.Height*4 || !want && f.Data != nil {
			t.Fatalf("own picture %d (%dx%d), want one: %v", seq, f.Width, f.Height, want)
		}
		return f, seq
	}
	own(false)
	if err := b.PlaceVideoCall(t.Context(), M6CallPeerID); err != nil {
		t.Fatal(err)
	}
	own(false)
	callUntil(t, b, func(c model.Call) bool { return c.CameraOn })
	f, first := own(true)
	if _, again := own(true); again != first {
		t.Fatalf("picture %d became %d", first, again)
	}
	if theirs, _ := b.CallVideo(); theirs.Data[0] == f.Data[0] && theirs.Data[2] == f.Data[2] {
		t.Fatal("both cameras show the same")
	}
	// Left and right differ, so that a mirror can be told.
	if left, right := f.Data[:3], f.Data[(f.Width-1)*4:][:3]; left[0] == right[0] {
		t.Fatalf("left %v, right %v", left, right)
	}

	if err := b.SetCallCameraDevice("fake-camera-2"); err != nil {
		t.Fatal(err)
	}
	if _, other := own(true); other <= first {
		t.Fatalf("picture %d after %d of another camera", other, first)
	}

	if err := b.SetCallCamera("", false); err != nil {
		t.Fatal(err)
	}
	own(false)
	if err := b.SetCallCamera("", true); err != nil {
		t.Fatal(err)
	}
	if _, later := own(true); later <= first {
		t.Fatalf("picture %d after %d", later, first)
	}
	if err := b.SetCallScreen("", true); err != nil {
		t.Fatal(err)
	}
	own(false)
	if err := b.HangUp(""); err != nil {
		t.Fatal(err)
	}
	own(false)
}
