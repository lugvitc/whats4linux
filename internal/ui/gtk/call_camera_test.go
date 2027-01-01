package gtkui

import (
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

// The card's view of our camera through the states of a call.
func TestCallCameraView(t *testing.T) {
	const (
		idle       = model.CallStateIdle
		calling    = model.CallStateCalling
		ringing    = model.CallStateRinging
		connecting = model.CallStateConnecting
		active     = model.CallStateActive
		ended      = model.CallStateEnded
	)
	in, out := model.CallIncoming, model.CallOutgoing
	type step struct {
		c    model.Call
		want callCameraView
	}
	for name, steps := range map[string][]step{
		"answered video call": {
			{model.Call{State: ringing, Direction: in, Video: true}, cameraAsks},
			{model.Call{State: connecting, Direction: in, Video: true}, cameraStarts},
			{model.Call{State: active, Direction: in, Video: true}, cameraStarts},
			{model.Call{State: active, Direction: in, Video: true, CameraOn: true}, cameraLive},
			{model.Call{State: active, Direction: in, Video: true}, cameraOff},
			{model.Call{State: ended, Direction: in, Video: true}, cameraNone},
			{model.Call{State: idle}, cameraNone},
		},
		"placed video call": {
			{model.Call{State: calling, Direction: out, Video: true}, cameraWaits},
			{model.Call{State: ringing, Direction: out, Video: true}, cameraWaits},
			{model.Call{State: active, Direction: out, Video: true}, cameraStarts},
			{model.Call{State: active, Direction: out, Video: true, CameraError: true}, cameraFailed},
			{model.Call{State: active, Direction: out, Video: true, Muted: true, CameraError: true}, cameraFailed},
		},
		"the peer switches to video": {
			{model.Call{State: ringing, Direction: in}, cameraNone},
			{model.Call{State: connecting, Direction: in}, cameraNone},
			{model.Call{State: active, Direction: in}, cameraNone},
			{model.Call{State: active, Direction: in, Video: true, VideoActive: true}, cameraOff},
			{model.Call{State: active, Direction: in}, cameraNone}, // rolled back
		},
		"video while it rings as voice": {
			{model.Call{State: ringing, Direction: in}, cameraNone},
			{model.Call{State: ringing, Direction: in, Video: true}, cameraAsks},
			{model.Call{State: ringing, Direction: in}, cameraNone},
			{model.Call{State: active, Direction: in, Video: true}, cameraOff},
		},
		"switched back to voice before it opened": {
			{model.Call{State: calling, Direction: out, Video: true}, cameraWaits},
			{model.Call{State: active, Direction: out}, cameraNone},
			{model.Call{State: active, Direction: out, Video: true}, cameraOff},
		},
		"voice call": {
			{model.Call{State: calling, Direction: out}, cameraNone},
			{model.Call{State: active, Direction: out}, cameraNone},
		},
		"after our screen was shared": {
			{model.Call{State: active, Direction: out, Video: true, CameraOn: true}, cameraLive},
			{model.Call{State: active, Direction: out, Video: true}, cameraOff}, // the screen takes its place
			{model.Call{State: active, Direction: out, Video: true, Sharing: true}, cameraOff},
			{model.Call{State: active, Direction: out, Video: true, CameraStarting: true}, cameraStarts},
			{model.Call{State: active, Direction: out, Video: true, CameraError: true}, cameraFailed},
			{model.Call{State: ended, Direction: out, Video: true, CameraStarting: true}, cameraNone},
		},
		"seen when it already runs": {
			{model.Call{State: active, Direction: out, Video: true}, cameraOff},
		},
	} {
		var cam callCamera
		for i, s := range steps {
			s.c.ID = name
			cam = cam.track(s.c)
			if got := cam.view(s.c); got != s.want {
				t.Errorf("%s, step %d (%+v): view %d %q, want %d %q", name, i, s.c, got, got.text(), s.want, s.want.text())
			}
		}
	}

	// Nothing of one call is left in the next.
	cam := callCamera{id: "a", auto: true, run: 3, stopping: true, again: true, why: cameraFailed}
	if cam = cam.track(model.Call{ID: "b", State: active}); cam != (callCamera{id: "b"}) {
		t.Errorf("state of the call before: %+v", cam)
	}
	// The user's own requests.
	voice := model.Call{ID: "v", State: active}
	for _, c := range []struct {
		cam  callCamera
		want callCameraView
	}{
		{callCamera{run: 1}, cameraStarts},
		{callCamera{stopping: true}, cameraStops},
		{callCamera{stopping: true, again: true}, cameraStops},
		{callCamera{why: cameraDeclined}, cameraDeclined},
		{callCamera{why: cameraFailed}, cameraFailed},
	} {
		if got := c.cam.view(voice); got != c.want {
			t.Errorf("%+v: view %d, want %d", c.cam, got, c.want)
		}
	}
	if got := (callCamera{stopping: true}).view(model.Call{State: active, Video: true, CameraOn: true}); got != cameraStops {
		t.Errorf("turning off: %d", got)
	}
}

// Whatever may have the camera open says so; the button always does what
// the state calls for.
func TestCallCameraTexts(t *testing.T) {
	seen := map[string]bool{}
	for v := cameraAsks; v <= cameraDeclined; v++ {
		if v.text() == "" || seen[v.text()] {
			t.Errorf("view %d: text %q", v, v.text())
		}
		seen[v.text()] = true
	}
	if cameraNone.text() != "" {
		t.Error("text for nothing")
	}
	for _, v := range []callCameraView{cameraWaits, cameraStarts, cameraLive} {
		if !v.wanted() || v.button() != "Turn camera off" {
			t.Errorf("view %d: button %q", v, v.button())
		}
	}
	for _, v := range []callCameraView{cameraNone, cameraStops, cameraOff, cameraFailed, cameraDeclined} {
		if v.wanted() || v.button() != "Turn camera on" {
			t.Errorf("view %d: button %q", v, v.button())
		}
	}
	for v := cameraNone; v <= cameraDeclined; v++ {
		if want := v == cameraStarts || v == cameraLive || v == cameraStops; v.live() != want {
			t.Errorf("view %d live %v", v, v.live())
		}
	}
}
