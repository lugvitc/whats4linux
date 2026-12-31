package fake

import (
	"errors"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

func shares(c model.Call) bool { return c.Sharing }

func later(fn func() error) <-chan error {
	done := make(chan error, 1)
	go func() { done <- fn() }()
	return done
}

func wantAnswer(t *testing.T, what string, done <-chan error, want error) {
	t.Helper()
	select {
	case err := <-done:
		if !errors.Is(err, want) {
			t.Fatalf("%s: %v, want %v", what, err, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("%s: no answer", what)
	}
}

func TestFakeScreenTakesTheCamerasPlace(t *testing.T) {
	b := activeCall(t, 5*time.Millisecond, true, nil)
	callUntil(t, b, func(c model.Call) bool { return c.CameraOn })
	if err := b.SetCallScreen("", true); err != nil {
		t.Fatal(err)
	}
	if c := callUntil(t, b, shares); c.CameraOn || c.CameraError {
		t.Errorf("shared: %+v", c)
	}
	if err := b.SetCallScreen("", true); err != nil { // already
		t.Error(err)
	}
	if err := b.SetCallCamera("", true); err != errScreenShared {
		t.Errorf("camera: %v", err)
	}
	b.SimulateScreenEnded()
	if c := callUntil(t, b, func(c model.Call) bool { return !c.Sharing }); c.CameraOn || !c.CameraStarting {
		t.Errorf("not shared any more: on %v, starting %v", c.CameraOn, c.CameraStarting)
	}
	if c := callUntil(t, b, func(c model.Call) bool { return c.CameraOn }); c.CameraStarting {
		t.Error("the camera is on and starting")
	}
	b.SimulateScreenEnded() // nothing to end

	if err := b.ShareWholeScreen(""); err != nil {
		t.Fatal(err)
	}
	if err := b.SetCallCamera("", false); err != nil {
		t.Error(err)
	}
	if err := b.SetCallScreen("", false); err != nil {
		t.Error(err)
	}
	if c := b.CurrentCall(); c.Sharing || c.CameraOn {
		t.Errorf("after the camera was turned off: %+v", c)
	}
	if !b.CanShareScreen() {
		t.Error("cannot share")
	}
}

func TestFakeScreenErrors(t *testing.T) {
	b := newTB(t, Options{Scenario: "m6", StatusStep: 5 * time.Millisecond})
	if err := b.SetCallScreen("", true); !errors.Is(err, model.ErrNotAllowed) || errors.Is(err, model.ErrScreenCancelled) {
		t.Errorf("without a call: %v", err)
	}
	b = activeCall(t, 5*time.Millisecond, false, func(b *Backend) { b.SimulateScreenRefused(true); b.SimulateSwitchDeclined(true) })
	if err := b.SetCallScreen("", true); !errors.Is(err, model.ErrScreenCancelled) {
		t.Errorf("nothing picked: %v", err)
	}
	b.SimulateScreenRefused(false)
	if err := b.SetCallScreen("", true); err != errSwitchDeclined {
		t.Errorf("the peer wants no video: %v", err)
	}
	b.SimulateSwitchDeclined(false)
	b.SimulateScreenError(model.ErrScreenPlugin)
	if err := b.SetCallScreen("", true); err != model.ErrScreenPlugin {
		t.Errorf("no plugin: %v", err)
	}
	b.SimulateScreenError(nil)
	b.SimulateNoScreenDialog(true)
	if err := b.SetCallScreen("", true); err != model.ErrAskForScreen {
		t.Errorf("no dialog: %v", err)
	}
	if err := b.ShareWholeScreen(""); err != nil {
		t.Errorf("agreed: %v", err)
	}
	if c := b.CurrentCall(); !c.Sharing || !c.Video {
		t.Errorf("%+v", c)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	if err := b.SetCallScreen("", false); err != ErrClosed {
		t.Errorf("closed: %v", err)
	}
	b.SimulateScreenShare("", true)
}

// dialogOpen waits until the user is asked.
func dialogOpen(b *Backend) {
	for {
		b.mu.Lock()
		run := b.screen
		b.mu.Unlock()
		if run != nil {
			return
		}
		time.Sleep(time.Millisecond)
	}
}

func TestFakeScreenCalledOff(t *testing.T) {
	slow := func(video bool) *Backend {
		b := activeCall(t, 40*time.Millisecond, video, nil)
		b.mu.Lock()
		b.opts.StatusStep = time.Hour
		b.mu.Unlock()
		return b
	}
	b := slow(false)
	first := later(func() error { return b.SetCallScreen("", true) })
	dialogOpen(b)
	second := later(func() error { return b.SetCallScreen("", true) })
	time.Sleep(10 * time.Millisecond)
	if err := b.SetCallScreen("", false); err != nil {
		t.Fatal(err)
	}
	wantAnswer(t, "stopped", first, model.ErrScreenCancelled)
	wantAnswer(t, "stopped", second, model.ErrScreenCancelled)
	first = later(func() error { return b.SetCallScreen("", true) })
	dialogOpen(b)
	if err := b.HangUp(""); err != nil {
		t.Fatal(err)
	}
	wantAnswer(t, "the call ended", first, errCallOver)

	b = slow(false)
	first = later(func() error { return b.SetCallScreen("", true) })
	dialogOpen(b)
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	wantAnswer(t, "closed", first, ErrClosed)
}

func TestFakeScreenPickedTooLate(t *testing.T) {
	b := activeCall(t, 40*time.Millisecond, false, nil)
	first := later(func() error { return b.SetCallScreen("", true) })
	dialogOpen(b)
	_ = b.SetCallScreen("", false)
	<-first
	time.Sleep(80 * time.Millisecond)
	if b.CurrentCall().Sharing {
		t.Error("shares although it was called off")
	}
}

func TestFakeOthersShare(t *testing.T) {
	b := activeCall(t, 5*time.Millisecond, true, nil)
	b.SimulateScreenShare("", true)
	callUntil(t, b, func(c model.Call) bool { return c.PeerSharing })
	b.SimulateScreenShare("", true)
	b.SimulateScreenShare("nobody", true)
	b.SimulateScreenShare("", false)
	callUntil(t, b, func(c model.Call) bool { return !c.PeerSharing })
	b.SimulateScreenShare("", true)
	if err := b.SetCallScreen("", true); err != nil {
		t.Fatal(err)
	}
	if err := b.HangUp(""); err != nil {
		t.Fatal(err)
	}
	if c := callUntil(t, b, inState(model.CallStateEnded)); c.PeerSharing || c.Sharing {
		t.Errorf("after the call: %+v", c)
	}
	b.SimulateScreenShare("", true)
	if b.CurrentCall().PeerSharing {
		t.Error("shares in no call")
	}
}

func TestFakeScreensInAGroupCall(t *testing.T) {
	for _, video := range []bool{false, true} {
		b := newTB(t, Options{Scenario: "m6", StatusStep: 5 * time.Millisecond})
		who := []string{}
		for _, m := range b.members[M6GroupID] {
			if m.JID != selfJID {
				who = append(who, m.JID)
			}
		}
		if err := b.PlaceGroupCall(t.Context(), M6GroupID, who, video); err != nil {
			t.Fatal(err)
		}
		c := callUntil(t, b, inState(model.CallStateActive))
		if err := b.SetCallScreen("", true); video != (err == nil) || !video && !errors.Is(err, model.ErrUnsupported) {
			t.Fatalf("video %v: %v", video, err)
		}
		id := c.Group.People[0].ID
		b.SimulateScreenShare(id, true)
		c = callUntil(t, b, func(c model.Call) bool { return c.Group.People[0].Sharing })
		if c.PeerSharing {
			t.Error("a group call says who it is")
		}
		b.SimulatePersonState(id, model.CallPersonLeft)
		b.SimulateScreenShare(id, true) // is not there
		if c := b.CurrentCall(); c.Group != nil && c.Group.People[0].Sharing {
			t.Error("shares without being there")
		}
	}
}
