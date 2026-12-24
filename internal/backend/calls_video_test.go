package backend

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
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
	if f, seq := b.CallVideo(); seq != 0 || f.Data != nil {
		t.Fatalf("video without session: %+v %d", f, seq)
	}
	if err := b.SetCallMuted(true); !errors.Is(err, ErrNotReady) {
		t.Fatalf("mute without session: %v", err)
	}
	if err := b.SetCallCamera(true); !errors.Is(err, ErrNotReady) {
		t.Fatalf("camera without session: %v", err)
	}
	// With a call manager but no live call, mute matches model.ErrNotAllowed.
	b.cur().voip = &voip.Manager{}
	if err := b.SetCallMuted(true); !errors.Is(err, model.ErrNotAllowed) {
		t.Fatalf("mute without call: %v", err)
	}
	for _, on := range []bool{true, false} {
		if err := b.SetCallCamera(on); !errors.Is(err, model.ErrNotAllowed) {
			t.Fatalf("camera %v without call: %v", on, err)
		}
	}
	if f, seq := b.CallVideo(); seq != 0 || f.Data != nil {
		t.Fatalf("video with no call: %+v %d", f, seq)
	}
}

func TestCallFromVideoAndMute(t *testing.T) {
	b, _ := newTestBackend(t)
	c := b.callFrom(voip.Info{
		ID: "c1", Peer: dm, ChatJID: dm, Direction: model.CallIncoming, State: model.CallStateRinging,
		Video: true, VideoActive: true, Muted: true, CameraOn: true, CameraError: true, VideoError: true,
	})
	if !c.Video || !c.VideoActive || !c.Muted || !c.CameraOn || !c.CameraError || !c.VideoError || c.ID != "c1" {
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
	h.SetCallVideo("unknown", true) // deferred, no panic
	h.CallEnded("up", "ended", "hangup", t0.Unix(), t0.Add(30*time.Second).Unix())
	m, err = b.st().Message(dm, "call-log:up")
	if err != nil || m.Text != "Video call\n30 seconds" {
		t.Fatalf("ended message %+v, %v", m, err)
	}
	calls, err = b.st().Calls(dm, 10)
	if err != nil || len(calls) != 1 || !calls[0].Video {
		t.Fatalf("video flag lost at end: %+v, %v", calls, err)
	}
}

func TestCallHistoryVideoUpgradeOrderingAndResurrection(t *testing.T) {
	b, _ := newTestBackend(t)
	h := callHistory{b: b, s: b.st(), log: b.log}
	// Upgrade arriving before CallStarted is applied when the row appears.
	h.SetCallVideo("early", true)
	h.CallStarted("early", dm, dm, model.CallIncoming, model.CallStateRinging, t0.Unix(), false)
	calls, err := b.st().Calls(dm, 10)
	if err != nil || len(calls) != 1 || !calls[0].Video {
		t.Fatalf("early upgrade call log %+v, %v", calls, err)
	}
	m, err := b.st().Message(dm, "call-log:early")
	if err != nil || m.Text != "Video call\nRinging" {
		t.Fatalf("early upgrade message %+v, %v", m, err)
	}
	// Rolling back restores the voice-call title.
	h.SetCallVideo("early", false)
	m, err = b.st().Message(dm, "call-log:early")
	if err != nil || m.Text != "Voice call\nRinging" {
		t.Fatalf("rollback message %+v, %v", m, err)
	}
	calls, err = b.st().Calls(dm, 10)
	if err != nil || len(calls) != 1 || calls[0].Video {
		t.Fatalf("rollback call log %+v, %v", calls, err)
	}
	// A late upgrade after the call ended must not resurrect or overwrite it.
	h.CallEnded("early", "missed", "timeout", 0, t0.Add(time.Minute).Unix())
	h.SetCallVideo("early", true)
	if _, ok := h.active.Load("early"); ok {
		t.Fatal("ended call resurrected into active")
	}
	m, err = b.st().Message(dm, "call-log:early")
	if err != nil || m.Text != "Missed voice call\nClick to call back" {
		t.Fatalf("late upgrade overwrote ended message: %+v, %v", m, err)
	}
	calls, err = b.st().Calls(dm, 10)
	if err != nil || len(calls) != 1 || calls[0].Video {
		t.Fatalf("late upgrade changed ended call history: %+v, %v", calls, err)
	}
}

func TestCallHistoryCleansPendingAndBoundsEnded(t *testing.T) {
	b, _ := newTestBackend(t)
	h := callHistory{b: b, s: b.st(), log: b.log}
	// A video update before start is pending; ending a call with no stored
	// row must drop it and block later updates instead of re-adding it.
	h.SetCallVideo("never-started", true)
	h.CallEnded("never-started", "ended", "hangup", 0, t0.Unix())
	if len(h.pendingVideo) != 0 {
		t.Fatalf("pending video kept after end: %v", h.pendingVideo)
	}
	h.SetCallVideo("never-started", true)
	if _, ok := h.pendingVideo["never-started"]; ok {
		t.Fatal("late upgrade re-added pending video for ended call")
	}
	// Ended-call memory is bounded; old entries are evicted first.
	h2 := callHistory{}
	total := maxEndedCalls + 64
	for i := range total {
		h2.markEndedLocked(fmt.Sprintf("call-%d", i))
	}
	if len(h2.ended) != maxEndedCalls || len(h2.endedOrder) != maxEndedCalls {
		t.Fatalf("ended tracking size %d/%d, want %d", len(h2.ended), len(h2.endedOrder), maxEndedCalls)
	}
	if _, ok := h2.ended["call-0"]; ok {
		t.Fatal("oldest ended call was not evicted")
	}
	if _, ok := h2.ended[fmt.Sprintf("call-%d", total-1)]; !ok {
		t.Fatal("newest ended call was evicted")
	}
}

func TestCallHistoryConcurrentVideoAndEnd(t *testing.T) {
	b, _ := newTestBackend(t)
	h := callHistory{b: b, s: b.st(), log: b.log}
	for i := range 25 {
		id := fmt.Sprintf("race-%d", i)
		h.CallStarted(id, dm, dm, model.CallOutgoing, model.CallStateCalling, t0.Unix(), false)
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			h.SetCallVideo(id, true)
		}()
		go func() {
			defer wg.Done()
			h.CallEnded(id, "ended", "hangup", t0.Unix(), t0.Add(5*time.Second).Unix())
		}()
		wg.Wait()
		if _, ok := h.active.Load(id); ok {
			t.Fatalf("%s: active entry resurrected", id)
		}
		m, err := b.st().Message(dm, "call-log:"+id)
		if err != nil || strings.Contains(m.Text, "Calling") || strings.Contains(m.Text, "Ringing") {
			t.Fatalf("%s: ended message overwritten: %+v, %v", id, m, err)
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
