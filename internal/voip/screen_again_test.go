package voip

import (
	"testing"
	"time"

	meowcaller "github.com/purpshell/meowcaller"
)

// Sharing the screen again waits until the others know that the first time is
// over. Stopping it, the end of the call and quitting do not wait with it.
func TestShareAgainWhileTheNetworkIsStuck(t *testing.T) {
	for name, stop := range map[string]func(m *Manager, call *meowcaller.Call) error{
		"stopped":          func(m *Manager, _ *meowcaller.Call) error { return m.SetScreen("", false, false) },
		"the call is over": func(m *Manager, call *meowcaller.Call) error { waitingTestTell(call, "remote hangup"); return nil },
		"the user quits":   func(m *Manager, _ *meowcaller.Call) error { return m.Leave() },
		"stopped and again": func(m *Manager, _ *meowcaller.Call) error {
			_ = m.SetScreen("", false, false)
			setScreen(m, true)
			return m.SetScreen("", false, false)
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := screenTestInstall(t)
			m, call := cameraTestConnected(t, s.voipTestSeams, true)
			n := newLeaveTestNet(t)
			hangupFn = func(*meowcaller.Call) error { return nil }
			tell := announceShareFn
			announceShareFn = func(c *meowcaller.Call, on bool, id uint32) error {
				if !on {
					n.send()
				}
				return tell(c, on, id)
			}
			screenTestShared(t, s, m)
			if err := m.SetScreen("", false, false); err != nil {
				t.Fatal(err)
			}
			<-n.stuck
			again := setScreen(m, true)
			voipTestWait(t, "the second time", func() bool {
				m.mu.Lock()
				defer m.mu.Unlock()
				return m.screen != nil && m.screen.ctx.Err() == nil
			})
			if err := leaveTestSoon(t, name, func() error { return stop(m, call) }); err != nil {
				t.Error(err)
			}
			if err := leaveTestSoon(t, "sharing again", func() error { return <-again }); err == nil {
				t.Error("shared again")
			}
			if s.questions() != 1 {
				t.Errorf("the user was asked %d times", s.questions())
			}
		})
	}
}

// The others hear of each time in its order, also when one of them was stopped
// before it began.
func TestShareAgainKeepsTheOrder(t *testing.T) {
	s := screenTestInstall(t)
	m, _ := cameraTestConnected(t, s.voipTestSeams, false)
	m.mu.Lock()
	m.video = true
	m.mu.Unlock()
	free, stuck := make(chan struct{}), make(chan struct{}, 1)
	tell := announceShareFn
	announceShareFn = func(c *meowcaller.Call, on bool, n uint32) error {
		if !on && n == 2 {
			stuck <- struct{}{}
			<-free
		}
		return tell(c, on, n)
	}
	screenTestShared(t, s, m)
	if err := m.SetScreen("", false, false); err != nil {
		t.Fatal(err)
	}
	<-stuck
	second := setScreen(m, true)
	voipTestWait(t, "the second time", func() bool { m.mu.Lock(); defer m.mu.Unlock(); return m.screen != nil && m.screen.ctx.Err() == nil })
	if err := m.SetScreen("", false, false); err != nil {
		t.Fatal(err)
	}
	wantResult(t, "the second time", second, ErrShareStopped)
	third := setScreen(m, true)
	time.Sleep(10 * time.Millisecond)
	if s.questions() != 1 {
		t.Error("the third time did not wait for the first")
	}
	close(free)
	src := s.screen(t, 1)
	src.cam.push("screen")
	wantResult(t, "the third time", third, nil)
	wantShown(t, m, false, true)
}
