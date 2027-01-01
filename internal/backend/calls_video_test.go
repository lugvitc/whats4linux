package backend

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/voip"
)

func TestPlaceVideoCallOfflineAndGroupGuard(t *testing.T) {
	ctx := context.Background()
	b, _ := newFakeBackend(t, newFakeWA()) // unpaired
	m6fixOffline(t, "PlaceVideoCall", b.PlaceVideoCall(ctx, dm))
	if err := b.PlaceVideoCall(ctx, group); !errors.Is(err, model.ErrUnsupported) {
		t.Fatalf("group video call: %v", err)
	}
	if err := b.PlaceCall(ctx, group); !errors.Is(err, model.ErrUnsupported) {
		t.Fatalf("group voice call: %v", err)
	}
	if f, seq := b.CallPersonVideo("x"); seq != 0 || f.Data != nil {
		t.Fatal("a picture without a session")
	}
	if f, seq := b.CallOwnVideo(); seq != 0 || f.Data != nil {
		t.Fatalf("own frame %d without a call", seq)
	}
	if f, seq := b.CallVideo(); seq != 0 || f.Data != nil {
		t.Fatalf("video without session: %+v %d", f, seq)
	}
	if err := b.SetCallMuted("", true); !errors.Is(err, ErrNotReady) {
		t.Fatalf("mute without session: %v", err)
	}
	if err := b.SetCallCamera("", true); !errors.Is(err, ErrNotReady) {
		t.Fatalf("camera without session: %v", err)
	}
	// With a call manager but no live call, mute matches model.ErrNotAllowed.
	b.cur().voip = &voip.Manager{}
	if err := b.SetCallMuted("", true); !errors.Is(err, model.ErrNotAllowed) {
		t.Fatalf("mute without call: %v", err)
	}
	for _, on := range []bool{true, false} {
		if err := b.SetCallCamera("", on); !errors.Is(err, model.ErrNotAllowed) {
			t.Fatalf("camera %v without call: %v", on, err)
		}
	}
	if f, seq := b.CallOwnVideo(); seq != 0 || f.Data != nil {
		t.Fatalf("own frame %d without a call", seq)
	}
	if f, seq := b.CallVideo(); seq != 0 || f.Data != nil {
		t.Fatalf("video with no call: %+v %d", f, seq)
	}
}

func TestCallFromVideoAndMute(t *testing.T) {
	b, _ := newTestBackend(t)
	c := b.callFrom(voip.Info{
		ID: "c1", Peer: dm, ChatJID: dm, Direction: model.CallIncoming, State: model.CallStateRinging,
		Video: true, VideoActive: true, Muted: true, CameraOn: true, CameraError: true, CameraStarting: true, VideoError: true,
	})
	if !c.Video || !c.VideoActive || !c.Muted || !c.CameraOn || !c.CameraError || !c.CameraStarting || !c.VideoError || c.ID != "c1" {
		t.Fatalf("call %+v", c)
	}
	// A video call logs a video-call row and a missed video-call message.
	h := callHistory{b: b, s: b.st(), log: b.log}
	h.CallStarted("cv", dm, dm, model.CallIncoming, model.CallStateRinging, t0.Unix(), true)
	calls, err := b.st().Calls(dm, 10)
	if err != nil || len(calls) != 1 || !calls[0].Video {
		t.Fatalf("stored calls %+v, %v", calls, err)
	}
	m, err := b.st().Message(dm, "call-log:cv")
	if err != nil || m.Text != "Video call\nRinging" {
		t.Fatalf("video call message %+v, %v", m, err)
	}
	h.CallEnded("cv", "missed", "timeout", 0, t0.Add(60).Unix())
	m, err = b.st().Message(dm, "call-log:cv")
	if err != nil || m.Text != "Missed video call\nClick to call back" {
		t.Fatalf("missed video call message %+v, %v", m, err)
	}
}

func TestCallVideoUpgradeHistory(t *testing.T) {
	b, _ := newTestBackend(t)
	h := callHistory{b: b, s: b.st(), log: b.log}
	h.CallStarted("up", dm, dm, model.CallOutgoing, model.CallStateCalling, t0.Unix(), false)
	m, err := b.st().Message(dm, "call-log:up")
	if err != nil || m.Text != "Voice call\nCalling" {
		t.Fatalf("started message %+v, %v", m, err)
	}
	h.SetCallVideo("up", true)
	calls, err := b.st().Calls(dm, 10)
	if err != nil || len(calls) != 1 || !calls[0].Video {
		t.Fatalf("upgraded call log %+v, %v", calls, err)
	}
	m, err = b.st().Message(dm, "call-log:up")
	if err != nil || m.Text != "Video call\nCalling" {
		t.Fatalf("upgraded message %+v, %v", m, err)
	}
	// A cancelled upgrade makes it a voice call again.
	h.SetCallVideo("up", false)
	if m, err = b.st().Message(dm, "call-log:up"); err != nil || m.Text != "Voice call\nCalling" {
		t.Fatalf("rolled back message %+v, %v", m, err)
	}
	h.SetCallVideo("up", true)
	h.SetCallVideo("unknown", true) // only logged: its start could not be stored
	h.CallEnded("up", "ended", "hangup", t0.Unix(), t0.Add(30*time.Second).Unix())
	m, err = b.st().Message(dm, "call-log:up")
	if err != nil || m.Text != "Video call\n30 seconds" {
		t.Fatalf("ended message %+v, %v", m, err)
	}
	calls, err = b.st().Calls(dm, 10)
	if err != nil || len(calls) != 1 || !calls[0].Video {
		t.Fatalf("video flag lost at end: %+v, %v", calls, err)
	}
	if _, ok := h.active.Load("up"); ok {
		t.Fatal("ended call still active")
	}
}

// A call whose media died ends like any other: its row shows how long it
// lasted, and it is neither missed nor left open.
func TestMediaLostEndsTheCallNormally(t *testing.T) {
	b, _ := newTestBackend(t)
	h := callHistory{b: b, s: b.st(), log: b.log}
	for _, c := range []struct {
		id, direction string
		connected     time.Duration // 0: the media never came up
		text          string
	}{
		{"out", model.CallOutgoing, 10 * time.Second, "Voice call\n50 seconds"},
		{"in", model.CallIncoming, 10 * time.Second, "Voice call\n50 seconds"},
		{"never", model.CallOutgoing, 0, "Voice call\nNo answer"},
	} {
		h.CallStarted(c.id, dm, dm, c.direction, model.CallStateCalling, t0.Unix(), false)
		var connectedAt int64
		if c.connected > 0 {
			connectedAt = t0.Add(c.connected).Unix()
		}
		h.CallEnded(c.id, model.CallStateEnded, "media_lost", connectedAt, t0.Add(time.Minute).Unix())
		if m, err := b.st().Message(dm, "call-log:"+c.id); err != nil || m.Text != c.text {
			t.Errorf("%s: message %+v, %v", c.id, m, err)
		}
		if _, ok := h.active.Load(c.id); ok {
			t.Errorf("%s: still active", c.id)
		}
	}
	calls, err := b.st().Calls(dm, 10)
	if err != nil || len(calls) != 3 {
		t.Fatalf("stored calls %+v, %v", calls, err)
	}
	for _, c := range calls {
		if c.State != model.CallStateEnded || c.Reason != "media_lost" || !c.EndedAt.Equal(t0.Add(time.Minute)) {
			t.Errorf("stored call %+v", c)
		}
	}
}

// The UI tells the reasons for a camera that does not turn on apart by
// model.ErrNotAllowed: only "no call" and "not accepted" match it.
func TestSetCallCameraErrors(t *testing.T) {
	other := errors.New("device busy")
	for _, tc := range []struct {
		err        error
		notAllowed bool
	}{
		{nil, false}, {voip.ErrNoActiveCall, true}, {voip.ErrVideoDeclined, true}, {voip.ErrCameraOff, false}, {other, false},
	} {
		got := cameraError(tc.err)
		if errors.Is(got, model.ErrNotAllowed) != tc.notAllowed || (got == nil) != (tc.err == nil) {
			t.Errorf("%v became %v", tc.err, got)
		}
		if !tc.notAllowed && got != tc.err {
			t.Errorf("%v changed to %v", tc.err, got)
		}
	}
}
