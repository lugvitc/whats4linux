package voip

import (
	"sync"
	"testing"

	meowcaller "github.com/purpshell/meowcaller"
)

// waitingTestOver has the library know that call is over, but tell nobody yet.
func waitingTestOver(call *meowcaller.Call) {
	mu := missedTestField[sync.Mutex](call, "mu")
	mu.Lock()
	*missedTestField[meowcaller.CallPhase](call, "phase") = meowcaller.CallPhaseEnded
	mu.Unlock()
}

// The caller that the user answers, or whose turn it is, gives up at that
// moment: whoever waits behind rings.
func TestNextCallerRingsWhenOneGivesUp(t *testing.T) {
	t.Run("as the user answers", func(t *testing.T) {
		w := newWaitingTest(t)
		w.talk("A")
		b := w.ring("B")
		w.ring("C")
		w.onHangup = func() { waitingTestEnd(b, "remote hangup") }
		if err := w.AnswerSecond("B"); err == nil {
			t.Error("answered a call that is over")
		}
		w.wantCalls("C", "")
	})
	t.Run("as the call before ends", func(t *testing.T) {
		w := newWaitingTest(t)
		a := w.talk("A")
		b := w.ring("B")
		w.ring("C")
		waitingTestOver(b)
		waitingTestEnd(a, "remote hangup")
		w.wantCalls("C", "")
	})
	t.Run("and the call before only rang", func(t *testing.T) {
		w := newWaitingTest(t)
		w.ring("A")
		b := w.ring("B")
		// Setting A aside takes as long as closing its camera.
		cam := &cameraRun{released: make(chan struct{}), stop: func(error) {}}
		w.Manager.mu.Lock()
		w.camera = cam
		w.Manager.mu.Unlock()
		answered := make(chan error, 1)
		go func() { answered <- w.AnswerSecond("B") }()
		voipTestWait(t, "A to be set aside", func() bool { return w.Info().State == "idle" })
		waitingTestEnd(b, "remote hangup")
		close(cam.released)
		if err := <-answered; err == nil {
			t.Error("answered a call that is over")
		}
		w.wantCalls("A", "")
		w.want("ops", w.did(), nil)
	})
}
