package voip

import (
	"errors"
	"sync"
	"testing"
	"time"

	meowcaller "github.com/purpshell/meowcaller"
)

// leaveTestNet is a connection that takes what we send and never lets go of it,
// until the test is over.
type leaveTestNet struct {
	free  chan struct{}
	stuck chan struct{} // gets something for each that is sent
	wg    sync.WaitGroup
}

func newLeaveTestNet(t *testing.T) *leaveTestNet {
	t.Helper()
	n := &leaveTestNet{free: make(chan struct{}), stuck: make(chan struct{}, 8)}
	t.Cleanup(func() { close(n.free); n.wg.Wait() })
	return n
}

func (n *leaveTestNet) send() {
	n.wg.Add(1)
	defer n.wg.Done()
	n.stuck <- struct{}{}
	<-n.free
}

func leaveTestSoon(t *testing.T, what string, do func() error) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- do() }()
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		t.Fatalf("%s waits for the network", what)
		return nil
	}
}

func leaveTestShort(t *testing.T) {
	prev := leaveMax
	t.Cleanup(func() { leaveMax = prev })
	leaveMax = 20 * time.Millisecond
}

// Quitting hangs up, but does not wait for a connection that is stuck. By the
// time that anything is sent, nothing listens or films any more and the history
// is complete.
func TestLeaveWhileTheNetworkIsStuck(t *testing.T) {
	s := screenTestInstall(t)
	leaveTestShort(t)
	m, call := cameraTestConnected(t, s.voipTestSeams, true)
	h := &endHistory{}
	m.SetHistory(h)
	screenTestShared(t, s, m)
	voipTestWait(t, "the devices", func() bool { return len(s.open(true)) == 1 && len(s.open(false)) == 1 })
	n := newLeaveTestNet(t)
	hangupFn = func(c *meowcaller.Call) error {
		if c != call {
			t.Error("hung up on another call")
		}
		s.voipTestSeams.mu.Lock()
		films := s.camerasNow
		s.voipTestSeams.mu.Unlock()
		if open := len(s.open(true)) + len(s.open(false)) + films; open != 0 {
			t.Errorf("%d devices are open as we begin to hang up", open)
		}
		if got := h.ends(); len(got) != 1 || got[0] != "ended hangup" {
			t.Errorf("history %q as we begin to hang up", got)
		}
		n.send()
		return nil
	}
	if err := leaveTestSoon(t, "quitting", m.Leave); !errors.Is(err, errStuck) {
		t.Errorf("%v", err)
	}
	select {
	case <-n.stuck:
	default:
		t.Error("nobody was told that we leave")
	}
	if m.Info().State != "idle" {
		t.Errorf("%+v", m.Info())
	}
	if err := leaveTestSoon(t, "quitting again", m.Leave); err != nil {
		t.Error(err)
	}
}

// Neither does it wait for anything that was being sent already.
func TestLeaveWhileSomethingIsSent(t *testing.T) {
	t.Run("our answer", func(t *testing.T) {
		w := newWaitingTest(t)
		leaveTestShort(t)
		w.ring("A")
		n := newLeaveTestNet(t)
		answerFn = func(*meowcaller.Call) error { n.send(); return errors.New("offline") }
		n.wg.Go(func() { _ = w.Answer() })
		<-n.stuck
		if err := leaveTestSoon(t, "quitting", w.Leave); err != nil {
			t.Error(err)
		}
		w.wantHistory(1, "end A ended hangup")
		w.wantCalls("", "")
	})
	t.Run("the end of the call before", func(t *testing.T) {
		w := newWaitingTest(t)
		leaveTestShort(t)
		w.talk("A")
		w.ring("B")
		n := newLeaveTestNet(t)
		w.onHangup = n.send // before the library ends the call, which is worse than it is
		n.wg.Go(func() { _ = w.AnswerSecond("B") })
		<-n.stuck
		if err := leaveTestSoon(t, "quitting", w.Leave); !errors.Is(err, errStuck) {
			t.Error(err)
		}
		w.wantHistory(2, "end A ended hangup", "end B missed left")
		w.wantCalls("", "")
		if open := len(w.seams.open(true)) + len(w.seams.open(false)); open != 0 {
			t.Errorf("%d devices are open", open)
		}
	})
	t.Run("a camera or a screen that goes", func(t *testing.T) {
		s := screenTestInstall(t)
		m, _ := cameraTestConnected(t, s.voipTestSeams, true)
		n := newLeaveTestNet(t)
		hangupFn = func(*meowcaller.Call) error { return nil }
		disableVideoFn = func(*meowcaller.Call) error { n.send(); return nil }
		if err := m.SetCamera(false); err != nil {
			t.Fatal(err)
		}
		<-n.stuck
		if err := leaveTestSoon(t, "quitting", m.Leave); err != nil {
			t.Error(err)
		}
	})
}
