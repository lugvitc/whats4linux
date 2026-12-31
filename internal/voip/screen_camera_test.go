package voip

import (
	"sync"
	"testing"
	"time"

	meowcaller "github.com/purpshell/meowcaller"
)

// Between the shared screen and the camera that comes back after it nobody is
// told that the camera is off.
func TestCameraStartingAfterSharing(t *testing.T) {
	s := screenTestInstall(t)
	m, _ := cameraTestConnected(t, s.voipTestSeams, true)
	if m.Info().CameraStarting {
		t.Error("the camera is on, not starting")
	}
	screenTestShared(t, s, m)
	if m.Info().CameraStarting {
		t.Error("the screen has its place")
	}
	var mu sync.Mutex
	var got []Info
	m.SetOnChange(func(i Info) { mu.Lock(); got = append(got, i); mu.Unlock() })
	if err := m.SetScreen("", false, false); err != nil {
		t.Fatal(err)
	}
	voipTestWait(t, "the camera opens again", func() bool { n, _ := s.opens(); return n == 3 })
	if i := m.Info(); !i.CameraStarting || i.CameraOn {
		t.Errorf("starting %v, on %v", i.CameraStarting, i.CameraOn)
	}
	s.camera(t, 2).push("me")
	voipTestWait(t, "told that it is on", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(got) > 0 && got[len(got)-1].CameraOn
	})
	mu.Lock()
	defer mu.Unlock()
	for n, i := range got {
		if !i.Sharing && i.CameraOn == i.CameraStarting {
			t.Errorf("notification %d of %d: starting %v, on %v", n+1, len(got), i.CameraStarting, i.CameraOn)
		}
	}
}

func TestCameraStarting(t *testing.T) {
	want := func(t *testing.T, m *Manager, starting bool) {
		t.Helper()
		if i := m.Info(); i.CameraStarting != starting {
			t.Errorf("starting %v, on %v", i.CameraStarting, i.CameraOn)
		}
	}
	t.Run("by hand", func(t *testing.T) {
		s := screenTestInstall(t)
		m, _ := cameraTestConnected(t, s.voipTestSeams, true)
		if err := m.SetCamera("", false); err != nil {
			t.Fatal(err)
		}
		want(t, m, false)
		on := setCamera(m, true)
		voipTestWait(t, "camera open", func() bool { n, _ := s.opens(); return n == 2 })
		want(t, m, true)
		s.camera(t, 1).push("me")
		wantResult(t, "on", on, nil)
		want(t, m, false)
	})
	t.Run("it was off", func(t *testing.T) {
		s := screenTestInstall(t)
		m, _ := cameraTestConnected(t, s.voipTestSeams, true)
		if err := m.SetCamera("", false); err != nil {
			t.Fatal(err)
		}
		s.wantWire(t, "disable")
		screenTestShared(t, s, m)
		if err := m.SetScreen("", false, false); err != nil {
			t.Fatal(err)
		}
		want(t, m, false)
		s.wantWire(t, "disable", "enable", "share 1", "unshare 2", "disable")
		want(t, m, false)
	})
	t.Run("a voice call by now", func(t *testing.T) {
		s := screenTestInstall(t)
		m, _ := cameraTestConnected(t, s.voipTestSeams, true)
		screenTestShared(t, s, m)
		m.mu.Lock()
		m.video = false
		m.mu.Unlock()
		if err := m.SetScreen("", false, false); err != nil {
			t.Fatal(err)
		}
		want(t, m, false)
		voipTestWait(t, "all over", func() bool { m.mu.Lock(); defer m.mu.Unlock(); return m.screen == nil })
		want(t, m, false)
	})
	t.Run("no manager", func(t *testing.T) { want(t, nil, false) })
}

// Whoever calls the camera off when the screen is not shared any more keeps it
// closed, at whatever point of its return.
func TestCameraCalledOffAfterSharing(t *testing.T) {
	for _, c := range []struct {
		name  string
		opens int // camera, screen and, if it got that far, the camera again
	}{{"before it opens", 2}, {"while it opens", 3}} {
		t.Run(c.name, func(t *testing.T) {
			s := screenTestInstall(t)
			telling, told := make(chan struct{}), make(chan struct{})
			tell := announceShareFn
			announceShareFn = func(call *meowcaller.Call, on bool, change uint32) error { // screenTestInstall puts it back
				if !on && c.opens == 2 {
					close(telling)
					<-told
				}
				return tell(call, on, change)
			}
			m, _ := cameraTestConnected(t, s.voipTestSeams, true)
			screenTestShared(t, s, m)
			if err := m.SetScreen("", false, false); err != nil {
				t.Fatal(err)
			}
			if c.opens == 2 {
				<-telling
			} else {
				voipTestWait(t, "the camera opens again", func() bool { n, _ := s.opens(); return n == 3 })
			}
			if !m.Info().CameraStarting {
				t.Error("nobody is told that the camera comes back")
			}
			wantResult(t, "off", setCamera(m, false), nil)
			if i := m.Info(); i.CameraStarting || i.CameraOn {
				t.Errorf("called off: starting %v, on %v", i.CameraStarting, i.CameraOn)
			}
			close(told)
			voipTestWait(t, "all over", func() bool { m.mu.Lock(); defer m.mu.Unlock(); return m.screen == nil })
			s.wantWire(t, "share 1", "unshare 2", "disable")
			time.Sleep(20 * time.Millisecond)
			if n, now := s.opens(); n != c.opens || now != 0 {
				t.Errorf("%d devices opened, %d open now", n, now)
			}
			wantShown(t, m, false, false)
			// It can be turned on again.
			on := setCamera(m, true)
			voipTestWait(t, "camera open", func() bool { n, _ := s.opens(); return n == c.opens+1 })
			s.camera(t, c.opens).push("me")
			wantResult(t, "on", on, nil)
		})
	}
}
