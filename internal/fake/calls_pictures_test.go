package fake

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestFakeCameras(t *testing.T) {
	b := newTB(t, Options{Scenario: "m6", StatusStep: time.Millisecond})
	list, err := b.ListCameras(t.Context())
	if err != nil || len(list) != 2 || list[0].Name == list[1].Name || b.CallCamera() != "" {
		t.Fatalf("%v %v", list, err)
	}
	list[0].Name = "mine" // a copy
	if again, _ := b.ListCameras(t.Context()); again[0].Name == "mine" {
		t.Fatal("the list can be changed from outside")
	}
	if err := b.SetCallCameraDevice("nope"); !errors.Is(err, model.ErrInvalid) {
		t.Fatal(err)
	}
	if err := b.SetCallCameraDevice(list[1].ID); err != nil || b.CallCamera() != list[1].ID {
		t.Fatalf("%v, chosen %q", err, b.CallCamera())
	}
	b.SimulateCameras(model.Camera{ID: "one", Name: "One"})
	if got, _ := b.ListCameras(t.Context()); !slices.Equal(got, []model.Camera{{ID: "one", Name: "One"}}) || b.CallCamera() != list[1].ID {
		t.Fatalf("%v, chosen %q", got, b.CallCamera())
	}
	if err := b.SetCallCameraDevice(""); err != nil || b.CallCamera() != "" {
		t.Fatalf("%v, chosen %q", err, b.CallCamera())
	}
	b.SimulateCameras()
	if got, err := b.ListCameras(t.Context()); len(got) != 0 || err != nil {
		t.Fatalf("%v %v", got, err)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ListCameras(t.Context()); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
	if err := b.SetCallCameraDevice(""); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
	if err := b.SetCallPictures("", 9); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
}

// A camera that is on goes over to the chosen one, or fails; one that is off
// stays off.
func TestFakeCameraSwitch(t *testing.T) {
	b := activeCall(t, 5*time.Millisecond, true, nil)
	callUntil(t, b, func(c model.Call) bool { return c.CameraOn })
	list, _ := b.ListCameras(t.Context())
	if err := b.SetCallCameraDevice(list[1].ID); err != nil {
		t.Fatal(err)
	}
	if c := callUntil(t, b, func(model.Call) bool { return true }); !c.CameraOn || c.CameraError {
		t.Fatalf("switched: %+v", c)
	}
	b.SimulateCameraFailure(true)
	if err := b.SetCallCameraDevice(list[0].ID); err != nil {
		t.Fatal(err)
	}
	if c := callUntil(t, b, func(model.Call) bool { return true }); c.CameraOn || !c.CameraError {
		t.Fatalf("a broken one: %+v", c)
	}
	if err := b.SetCallCameraDevice(list[1].ID); err != nil {
		t.Fatal(err)
	}
	b.mu.Lock()
	on := b.call.CameraOn
	b.mu.Unlock()
	if on {
		t.Fatal("choosing a camera turned it on")
	}
}

// SetCallPictures gives places to those who wait or takes the last ones away.
func TestFakeCallPictures(t *testing.T) {
	b := newMB(t, "m6")
	if err := b.SetCallPictures("", 9); !errors.Is(err, model.ErrNotAllowed) {
		t.Fatalf("without a call: %v", err)
	}
	b.SimulateGroupVideoCall(12)
	shown := func(c model.Call) (out int) {
		for _, p := range c.Group.People {
			if p.Video && !p.VideoWaits {
				out++
			}
		}
		return out
	}
	c := callUntil(t, b, inState(model.CallStateActive))
	if len(c.Group.People) != 12 || c.Group.Joined() != 12 || shown(c) != model.CallPicturesCard {
		t.Fatalf("%d people, %d joined, %d shown", len(c.Group.People), c.Group.Joined(), shown(c))
	}
	first := c.Group.People[0].ID
	_, seq := b.CallPersonVideo(first)
	for ask, want := range map[int]int{9: 9, 100: 9, 4: 4, 0: 1} {
		if err := b.SetCallPictures("", ask); err != nil {
			t.Fatal(err)
		}
		if c := callUntil(t, b, func(model.Call) bool { return true }); shown(c) != want || c.Group.People[0].VideoWaits {
			t.Fatalf("SetCallPictures(%d): %d shown, want %d", ask, shown(c), want)
		}
	}
	if _, s := b.CallPersonVideo(first); s != seq {
		t.Fatal("the picture of who stayed began again")
	}
	if err := b.HangUp(""); err != nil {
		t.Fatal(err)
	}
	callUntil(t, b, inState(model.CallStateIdle))

	// The next call begins with the card's number; a call between two has none.
	b.SimulateIncomingCall(M6CallPeerID)
	if err := b.SetCallPictures("", 9); err != nil {
		t.Fatal(err)
	}
	if err := b.RejectCall(""); err != nil {
		t.Fatal(err)
	}
	callUntil(t, b, inState(model.CallStateIdle))
	b.SimulateGroupVideoCall(6)
	if c := callUntil(t, b, inState(model.CallStateActive)); shown(c) != model.CallPicturesCard {
		t.Fatalf("%d shown in the next call", shown(c))
	}
	b.SimulateGroupVideoCall(3) // ignored during a call
	b.mu.Lock()
	n := len(b.call.Group.People)
	b.mu.Unlock()
	if n != 6 {
		t.Fatalf("%d people", n)
	}
}
