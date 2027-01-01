package voip

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	meowcaller "github.com/purpshell/meowcaller"
	"github.com/purpshell/meowcaller/signaling"
)

func (s *voipTestSeams) askedFor() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.cameraIDs)
}

// wantAskedFor waits until the cameras were opened that want lists.
func (s *voipTestSeams) wantAskedFor(t *testing.T, want ...string) {
	t.Helper()
	voipTestWait(t, "cameras opened", func() bool { return len(s.askedFor()) >= len(want) })
	if got := s.askedFor(); !slices.Equal(got, want) {
		t.Fatalf("opened %q, want %q", got, want)
	}
}

// Choosing a camera opens none. It is used from then on, also by later calls.
func TestCameraDeviceForLaterCalls(t *testing.T) {
	s := voipTestInstall(t)
	m := &Manager{}
	if m.CameraDevice() != "" {
		t.Fatal("a camera nobody chose")
	}
	m.SetCameraDevice("two")
	if n, _ := s.opens(); n != 0 || m.CameraDevice() != "two" {
		t.Fatalf("%d opened, chosen %q", n, m.CameraDevice())
	}
	var none *Manager
	none.SetCameraDevice("two")
	if none.CameraDevice() != "" {
		t.Fatal("a camera of nothing")
	}

	m2, call := cameraTestCall(t, s, "incoming", true)
	m2.SetCameraDevice("two") // it rings
	if err := m2.Answer(""); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.opens(); n != 0 {
		t.Fatal("open before the call is")
	}
	m2.mediaFlows(call)
	s.wantAskedFor(t, "two")
	m2.endCall(call)
	if m2.CameraDevice() != "two" {
		t.Fatal("forgotten with the call")
	}
}

// A camera that is on is switched: the old one is closed first, the other
// side is told nothing and the user keeps seeing that their camera is on.
func TestSwitchCamera(t *testing.T) {
	s := voipTestInstall(t)
	m, _ := cameraTestConnected(t, s, true)
	told := s.told()
	s.camera(t, 0).hold = make(chan struct{})
	m.SetCameraDevice("two")
	<-s.camera(t, 0).closing
	time.Sleep(20 * time.Millisecond)
	if n, _ := s.opens(); n != 1 {
		t.Fatal("the new camera opened before the old one was closed")
	}
	wantCamera(t, m, true, false)
	close(s.camera(t, 0).hold)
	s.wantAskedFor(t, "", "two")
	wantCamera(t, m, true, false)
	s.camera(t, 1).push("second")
	voipTestWait(t, "its picture", func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.sent) == 2 && string(s.sent[1]) == "second"
	})
	wantCamera(t, m, true, false)
	m.SetCameraDevice("two") // it is that one already
	time.Sleep(20 * time.Millisecond)
	if n, now := s.opens(); n != 2 || now != 1 || s.camerasMax != 1 {
		t.Fatalf("%d opened, %d open, %d at once", n, now, s.camerasMax)
	}
	if got := s.told(); !slices.Equal(got, told) {
		t.Fatalf("told %v, then %v", told, got)
	}
	wantResult(t, "off", setCamera(m, false), nil)
	wantCamera(t, m, false, false)
}

// If the new camera does not work the user is told, and the old one is not
// turned on again behind their back.
func TestSwitchToBrokenCamera(t *testing.T) {
	s := voipTestInstall(t)
	m, _ := cameraTestConnected(t, s, true)
	s.mu.Lock()
	s.cameraErr = errors.New("busy")
	s.mu.Unlock()
	m.SetCameraDevice("two")
	voipTestWait(t, "the error", func() bool { return m.Info().CameraError })
	wantCamera(t, m, false, true)
	if n, now := s.opens(); n != 1 || now != 0 {
		t.Fatalf("%d opened, %d open", n, now)
	}
	voipTestWait(t, "the others told", func() bool { return slices.Contains(s.told(), "stop") })
	// The user turns it on again: still the chosen one.
	s.mu.Lock()
	s.cameraErr = nil
	s.mu.Unlock()
	on := setCamera(m, true)
	s.wantAskedFor(t, "", "two", "two")
	s.camera(t, 1).push("first")
	wantResult(t, "on", on, nil)
	wantCamera(t, m, true, false)
}

// Whoever turned the camera on waits for the one that was chosen meanwhile.
func TestSwitchWhileStarting(t *testing.T) {
	s := voipTestInstall(t)
	m, _ := cameraTestConnected(t, s, true)
	wantResult(t, "off", setCamera(m, false), nil)
	on := setCamera(m, true)
	s.wantAskedFor(t, "", "")
	m.SetCameraDevice("two")
	s.wantAskedFor(t, "", "", "two")
	m.SetCameraDevice("three")
	s.wantAskedFor(t, "", "", "two", "three")
	select {
	case err := <-on:
		t.Fatalf("on returned %v before a picture", err)
	case <-time.After(20 * time.Millisecond):
	}
	wantCamera(t, m, false, false)
	s.camera(t, 3).push("first")
	wantResult(t, "on", on, nil)
	wantCamera(t, m, true, false)

	// Turned off while it is being switched: off stays off.
	s.camera(t, 3).hold = make(chan struct{})
	m.SetCameraDevice("four")
	<-s.camera(t, 3).closing
	off := setCamera(m, false)
	voipTestWait(t, "off is wanted", func() bool { m.mu.Lock(); defer m.mu.Unlock(); return !m.cameraWantedLocked() })
	select {
	case <-off:
		t.Fatal("off returned with a camera still open")
	case <-time.After(20 * time.Millisecond):
	}
	close(s.camera(t, 3).hold)
	wantResult(t, "off", off, nil)
	wantCamera(t, m, false, false)
	if n, now := s.opens(); n != 4 || now != 0 {
		t.Fatalf("%d opened, %d open", n, now)
	}
}

// In a voice call the other side is asked once, whatever is chosen while they
// think about it, and no camera opens before they agree.
func TestSwitchWhileAskingForVideo(t *testing.T) {
	s := voipTestInstall(t)
	m, call := cameraTestConnected(t, s, false)
	on := setCamera(m, true)
	voipTestWait(t, "the question", func() bool { return len(s.told()) == 1 })
	m.SetCameraDevice("two")
	time.Sleep(20 * time.Millisecond)
	if n, _ := s.opens(); n != 0 {
		t.Fatal("open before they agreed")
	}
	m.onVideoState(call, meowcaller.VideoState{Raw: signaling.VideoStateUpgradeAccept})
	s.wantAskedFor(t, "two")
	m.SetCameraDevice("three") // before the first picture
	s.wantAskedFor(t, "two", "three")
	s.camera(t, 1).push("first")
	wantResult(t, "on", on, nil)
	if got := s.told(); !slices.Equal(got, []string{"start", "enable"}) {
		t.Fatalf("told %v", got)
	}
}

// Any order of choosing, turning on and off, and hanging up ends with every
// camera closed and never has two open.
func TestSwitchCameraRace(t *testing.T) {
	s := voipTestInstall(t)
	s.openCamera = func(ctx context.Context) (cameraCapture, error) {
		cam := s.newCamera()
		cam.push("first")
		return cam, nil
	}
	m, call := cameraTestCall(t, s, "incoming", true)
	if err := m.Answer(""); err != nil {
		t.Fatal(err)
	}
	m.mediaFlows(call)
	var wg sync.WaitGroup
	for _, id := range []string{"one", "two", "three"} {
		wg.Go(func() {
			for range 20 {
				m.SetCameraDevice(id)
				m.SetCameraDevice("")
			}
		})
	}
	wg.Go(func() {
		for i := range 20 {
			if err := m.SetCamera("", i%2 == 0); err != nil && !errors.Is(err, ErrCameraOff) && !errors.Is(err, ErrNoActiveCall) {
				t.Errorf("camera: %v", err)
			}
		}
	})
	wg.Wait()
	if err := m.SetCamera("", true); err != nil {
		t.Fatal(err)
	}
	wantCamera(t, m, true, false)
	m.endCall(call)
	voipTestWait(t, "all closed", func() bool { _, now := s.opens(); return now == 0 })
	if s.camerasMax != 1 {
		t.Fatalf("%d cameras at once", s.camerasMax)
	}
}

// Both sides asked for video at once: ours is announced with the first
// picture, also when it comes from another camera than the one asked for.
func TestSwitchKeepsHeldBackVideo(t *testing.T) {
	prev := acceptVideoFn
	t.Cleanup(func() { acceptVideoFn = prev })
	acceptVideoFn = func(*meowcaller.Call) error { return nil }
	s := voipTestInstall(t)
	m, call := cameraTestConnected(t, s, false)
	on := setCamera(m, true)
	voipTestWait(t, "the question", func() bool { return len(s.told()) == 1 })
	m.onVideoState(call, meowcaller.VideoState{Raw: signaling.VideoStateUpgradeRequest, Upgrade: true})
	s.wantAskedFor(t, "")
	m.SetCameraDevice("two")
	s.wantAskedFor(t, "", "two")
	s.camera(t, 1).push("first")
	wantResult(t, "on", on, nil)
	if got := s.told(); !slices.Equal(got, []string{"start", "enable"}) {
		t.Fatalf("told %v", got)
	}
}
