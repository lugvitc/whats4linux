package fake

import (
	"errors"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// callUntil reads call events until one satisfies ok.
func callUntil(t *testing.T, b *Backend, ok func(model.Call) bool) model.Call {
	t.Helper()
	return *waitFor(t, b, func(ev model.Event) bool { return ev.Type == model.EventCall && ok(*ev.Call) }).Call
}

func inState(st string) func(model.Call) bool {
	return func(c model.Call) bool { return c.State == st }
}

// activeCall is a backend with an active call (video or voice) that our
// side placed; the camera of a video call has not opened yet.
func activeCall(t *testing.T, step time.Duration, video bool, prepare func(*Backend)) *Backend {
	t.Helper()
	b := newTB(t, Options{Scenario: "m6", StatusStep: step})
	if prepare != nil {
		prepare(b)
	}
	place := b.PlaceCall
	if video {
		place = b.PlaceVideoCall
	}
	if err := place(t.Context(), M6CallPeerID); err != nil {
		t.Fatal(err)
	}
	if c := callUntil(t, b, inState(model.CallStateActive)); c.CameraOn || c.CameraError || c.Video != video {
		t.Fatalf("active %+v", c)
	}
	return b
}

// A placed or answered video call opens our camera by itself once it is
// active, never before; ending the call closes it.
func TestFakeVideoCallOpensCamera(t *testing.T) {
	b := newTB(t, Options{Scenario: "m6", StatusStep: 5 * time.Millisecond})
	b.SimulateIncomingVideoCall(M6CallPeerID)
	if err := b.AnswerCall(""); err != nil {
		t.Fatal(err)
	}
	on := callUntil(t, b, func(c model.Call) bool {
		if c.CameraOn && c.State != model.CallStateActive {
			t.Fatalf("camera on while %s", c.State)
		}
		return c.CameraOn
	})
	if on.CameraError || !on.Video {
		t.Fatalf("camera on %+v", on)
	}
	if err := b.HangUp(""); err != nil {
		t.Fatal(err)
	}
	if c := callUntil(t, b, inState(model.CallStateEnded)); c.CameraOn || c.CameraError || c.VideoActive {
		t.Fatalf("ended %+v", c)
	}

	// The peer rang, we did not answer: nothing opens.
	callUntil(t, b, inState(model.CallStateIdle))
	b.SimulateIncomingVideoCall(M6CallPeerID)
	if c := callUntil(t, b, inState(model.CallStateRinging)); c.CameraOn {
		t.Fatalf("ringing %+v", c)
	}
	time.Sleep(30 * time.Millisecond)
	if c := b.CurrentCall(); c.CameraOn || c.State != model.CallStateRinging {
		t.Fatalf("camera without an answer: %+v", c)
	}
}

func TestFakeCameraFails(t *testing.T) {
	b := activeCall(t, 5*time.Millisecond, true, func(b *Backend) { b.SimulateCameraFailure(true) })
	c := callUntil(t, b, func(c model.Call) bool { return c.CameraOn || c.CameraError })
	if c.CameraOn || !c.CameraError || c.State != model.CallStateActive {
		t.Fatalf("call %+v", c)
	}
	// Asking again says so again, and works once the camera does.
	if err := b.SetCallCamera("", true); err == nil || errors.Is(err, model.ErrNotAllowed) {
		t.Fatalf("broken camera: %v", err)
	}
	if c := b.CurrentCall(); c.CameraOn || !c.CameraError {
		t.Fatalf("after the retry %+v", c)
	}
	b.SimulateCameraFailure(false)
	if err := b.SetCallCamera("", true); err != nil {
		t.Fatal(err)
	}
	if c := b.CurrentCall(); !c.CameraOn || c.CameraError {
		t.Fatalf("after the repair %+v", c)
	}
}

// Off wins over an on that is still opening: it returns at once, the on
// returns an error and nothing opens; the same before the call connects.
func TestFakeCameraOffWhileOpening(t *testing.T) {
	b := activeCall(t, 60*time.Millisecond, false, nil)
	opening := make(chan error, 1)
	go func() { opening <- b.SetCallCamera("", true) }()
	time.Sleep(15 * time.Millisecond)
	start := time.Now()
	if err := b.SetCallCamera("", false); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > 30*time.Millisecond {
		t.Fatalf("off waited %v for the on", took)
	}
	select {
	case err := <-opening:
		if err == nil || errors.Is(err, model.ErrNotAllowed) {
			t.Fatalf("cancelled on: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancelled on still running")
	}
	time.Sleep(100 * time.Millisecond)
	if c := b.CurrentCall(); c.CameraOn || c.CameraError || c.Video {
		t.Fatalf("after off %+v", c)
	}

	// Off before the call connects: the camera stays off when it does.
	b2 := newTB(t, Options{Scenario: "m6", StatusStep: 10 * time.Millisecond})
	if err := b2.PlaceVideoCall(t.Context(), M6CallPeerID); err != nil {
		t.Fatal(err)
	}
	if err := b2.SetCallCamera("", false); err != nil {
		t.Fatal(err)
	}
	callUntil(t, b2, inState(model.CallStateActive))
	time.Sleep(50 * time.Millisecond)
	if c := b2.CurrentCall(); c.CameraOn || c.CameraError || !c.Video {
		t.Fatalf("cancelled before connecting %+v", c)
	}
}

// Turning the camera on in a voice call switches it to video, if the peer
// agrees.
func TestFakeVoiceCallSwitch(t *testing.T) {
	b := activeCall(t, 5*time.Millisecond, false, func(b *Backend) { b.SimulateSwitchDeclined(true) })
	if err := b.SetCallCamera("", true); !errors.Is(err, model.ErrNotAllowed) {
		t.Fatalf("declined switch: %v", err)
	}
	if c := b.CurrentCall(); c.Video || c.CameraOn || c.CameraError {
		t.Fatalf("declined %+v", c)
	}
	b.SimulateSwitchDeclined(false)
	if err := b.SetCallCamera("", true); err != nil {
		t.Fatal(err)
	}
	if c := b.CurrentCall(); !c.Video || !c.CameraOn || c.VideoActive {
		t.Fatalf("switched %+v", c)
	}
	if err := b.SetCallCamera("", true); err != nil { // already on
		t.Fatal(err)
	}
	if err := b.SetCallCamera("", false); err != nil {
		t.Fatal(err)
	}
	if c := b.CurrentCall(); c.CameraOn || !c.Video {
		t.Fatalf("off again %+v", c)
	}
}

// Asked for before the call connects, the camera opens when it does; a
// call that ends first says there is none.
func TestFakeCameraBeforeConnect(t *testing.T) {
	b := newTB(t, Options{Scenario: "m6", StatusStep: 10 * time.Millisecond})
	if err := b.PlaceCall(t.Context(), M6CallPeerID); err != nil {
		t.Fatal(err)
	}
	if err := b.SetCallCamera("", true); err != nil {
		t.Fatal(err)
	}
	if c := b.CurrentCall(); !c.CameraOn || !c.Video || c.State != model.CallStateActive {
		t.Fatalf("call %+v", c)
	}
	b2 := newTB(t, Options{Scenario: "m6", StatusStep: time.Hour})
	if err := b2.PlaceCall(t.Context(), M6CallPeerID); err != nil {
		t.Fatal(err)
	}
	res := make(chan error, 1)
	go func() { res <- b2.SetCallCamera("", true) }()
	time.Sleep(10 * time.Millisecond)
	if err := b2.HangUp(""); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-res:
		wantErr(t, err, model.ErrNotAllowed)
	case <-time.After(2 * time.Second):
		t.Fatal("still waiting for a call that ended")
	}
}

// The peer switching a voice call to video never turns our camera on, and
// its video can stop and come back.
func TestFakePeerVideo(t *testing.T) {
	b := activeCall(t, 5*time.Millisecond, false, nil)
	b.SimulatePeerVideo(true)
	c := callUntil(t, b, func(c model.Call) bool { return c.VideoActive })
	if !c.Video || c.CameraOn || c.CameraError {
		t.Fatalf("upgraded %+v", c)
	}
	_, seq := b.CallVideo()
	if seq == 0 {
		t.Fatal("no frame of the peer")
	}
	time.Sleep(30 * time.Millisecond)
	if b.CurrentCall().CameraOn {
		t.Fatal("the peer turned our camera on")
	}
	b.SimulatePeerVideo(false)
	if c := callUntil(t, b, func(c model.Call) bool { return !c.VideoActive }); !c.Video {
		t.Fatalf("peer video off %+v", c)
	}
	if _, s := b.CallVideo(); s != seq {
		t.Fatalf("new frame %d while the peer's camera is off, had %d", s, seq)
	}
	if err := b.SetCallMuted("", true); err != nil {
		t.Fatal(err)
	}
	if b.CurrentCall().VideoActive {
		t.Fatal("muting turned the peer's camera on")
	}
	b.SimulatePeerVideo(true)
	if _, s := b.CallVideo(); s <= seq {
		t.Fatalf("frame %d after the peer's camera came back, had %d", s, seq)
	}
}

func TestFakePeerFrames(t *testing.T) {
	b := activeCall(t, 5*time.Millisecond, true, func(b *Backend) { b.SimulatePeerCamera(90, 160, 100) })
	first, seq := b.CallVideo()
	if first.Width != 90 || first.Height != 160 || len(first.Data) != 90*160*4 || seq == 0 {
		t.Fatalf("frame %dx%d, %d bytes, seq %d", first.Width, first.Height, len(first.Data), seq)
	}
	before := string(first.Data)
	time.Sleep(25 * time.Millisecond)
	next, seq2 := b.CallVideo()
	if seq2 <= seq || string(next.Data) == before {
		t.Fatalf("frames do not change: seq %d, then %d", seq, seq2)
	}
	if string(first.Data) != before {
		t.Fatal("a returned frame was written to")
	}
	for i := 3; i < len(next.Data); i += 4 {
		if next.Data[i] != 255 {
			t.Fatal("frame is not opaque")
		}
	}
}

// Video that cannot be shown is said, no frame arrives meanwhile, and it
// clears with the next picture or when the peer's camera goes off.
func TestFakeVideoFailure(t *testing.T) {
	b := activeCall(t, 5*time.Millisecond, true, func(b *Backend) { b.SimulateVideoFailure(true) })
	if c := b.CurrentCall(); !c.VideoError || !c.VideoActive {
		t.Fatalf("call %+v", c)
	}
	if _, seq := b.CallVideo(); seq != 0 {
		t.Fatalf("frame %d of a video that cannot be shown", seq)
	}
	b.SimulateVideoFailure(false)
	if c := b.CurrentCall(); c.VideoError {
		t.Fatalf("still failing %+v", c)
	}
	if _, seq := b.CallVideo(); seq == 0 {
		t.Fatal("no frame")
	}
	b.SimulateVideoFailure(true)
	b.SimulatePeerVideo(false)
	if c := b.CurrentCall(); c.VideoError || c.VideoActive {
		t.Fatalf("peer's camera off %+v", c)
	}
}

func TestM6VideoCallScenario(t *testing.T) {
	b := newMB(t, "m6-video-call")
	c := callUntil(t, b, func(model.Call) bool { return true })
	if c.State != model.CallStateRinging || c.Direction != model.CallIncoming || !c.Video || c.CameraOn || c.PeerJID != M6CallPeerID {
		t.Fatalf("call %+v", c)
	}
}

// Without a call in progress, or on a closed backend, nothing opens.
func TestFakeCameraWithoutCall(t *testing.T) {
	b := newMB(t, "m6")
	wantErr(t, b.SetCallCamera("", true), model.ErrNotAllowed)
	wantErr(t, b.SetCallCamera("", false), model.ErrNotAllowed)
	b.SimulatePeerVideo(true) // ignored
	if c := b.CurrentCall(); c.Video {
		t.Fatalf("idle %+v", c)
	}
	b2 := activeCall(t, 40*time.Millisecond, false, nil)
	res := make(chan error, 1)
	go func() { res <- b2.SetCallCamera("", true) }()
	time.Sleep(10 * time.Millisecond)
	_ = b2.Close()
	select {
	case err := <-res:
		if err == nil {
			t.Fatal("camera opened on a closed backend")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("SetCallCamera outlived Close")
	}
	if err := b2.SetCallCamera("", true); !errors.Is(err, ErrClosed) {
		t.Fatalf("closed: %v", err)
	}
}
