package voip

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	meowcaller "github.com/purpshell/meowcaller"
	"github.com/purpshell/meowcaller/signaling"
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

// What a caller does about video while they wait counts once the call is
// answered: it was shown as a voice call, so our camera stays off.
func TestVideoStateWhileWaiting(t *testing.T) {
	for _, how := range []string{"answered from the queue", "rings first", "set aside and back"} {
		t.Run(how, func(t *testing.T) {
			w := newWaitingTest(t)
			var b *meowcaller.Call
			if how == "set aside and back" {
				b = w.ring("B")
			} else {
				w.talk("A")
				b = w.ring("B")
			}
			// The library says of itself that it is a video call from now on.
			w.seams.mu.Lock()
			w.seams.video = true
			w.seams.mu.Unlock()
			waitingTestVideo(b, meowcaller.VideoState{Raw: signaling.VideoStateEnabled, Active: true})
			var err error
			switch how {
			case "answered from the queue":
				if s := w.Info().Second; s == nil || s.Video {
					t.Errorf("shown as %+v, want a voice call", s)
				}
				err = w.AnswerSecond("B")
			case "rings first":
				waitingTestEnd(w.call, "remote hangup")
				if i := w.Info(); i.ID != "B" || i.Video {
					t.Errorf("rings as %+v, want a voice call", i)
				}
				err = w.AnswerSecond("B")
			default:
				w.ring("C")
				if err = w.AnswerSecond("C"); err != nil {
					t.Fatal(err)
				}
				err = w.AnswerSecond("B")
			}
			if err != nil {
				t.Fatal(err)
			}
			w.Manager.mu.Lock()
			if w.camera != nil {
				t.Error("answering turned our camera on")
			}
			w.Manager.mu.Unlock()
			w.mediaFlows(b)
			voipTestWait(t, "their video", func() bool { i := w.Info(); return i.ID == "B" && i.Video && i.VideoActive })
		})
	}
}

// waitingTestVideo has the library tell what the peer does about their video.
func waitingTestVideo(call *meowcaller.Call, st meowcaller.VideoState) {
	mu := missedTestField[sync.Mutex](call, "mu")
	mu.Lock()
	fn := *missedTestField[func(meowcaller.VideoState)](call, "onVideoState")
	mu.Unlock()
	if fn != nil {
		fn(st)
	}
}

// The current call ends as the user mutes it or turns the camera on: neither is
// meant for the one that rings in its place.
func TestMuteAndCameraOfTheCallBefore(t *testing.T) {
	w := newWaitingTest(t)
	a := w.talk("A")
	w.ring("B")
	waitingTestEnd(a, "remote hangup")
	if err := w.SetMuted(true); !errors.Is(err, ErrNoActiveCall) {
		t.Errorf("mute: %v", err)
	}
	for _, on := range []bool{true, false} {
		done := make(chan error, 1)
		go func() { done <- w.SetCamera(on) }()
		select {
		case err := <-done:
			if !errors.Is(err, ErrNoActiveCall) {
				t.Errorf("camera %v: %v", on, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("camera %v: waits for the next call", on)
		}
	}
	w.Manager.mu.Lock()
	if w.muted || w.camera != nil || w.cameraChosen {
		t.Errorf("muted %v, camera %v, chosen %v", w.muted, w.camera, w.cameraChosen)
	}
	w.ringsSince = w.ringsSince.Add(-ringSettle)
	w.Manager.mu.Unlock()
	if err := w.SetMuted(true); err != nil || !w.Info().Muted { // now it is meant
		t.Errorf("mute: %v, %+v", err, w.Info())
	}
}

// Ending the current call takes a moment. Nobody who calls just then, and no
// call of our own, takes the place of the one that the user answers.
func TestCallsWhileAnotherIsAnswered(t *testing.T) {
	groupTestInstall(t)
	noticeDelay = 10 * time.Millisecond
	w := newWaitingTest(t)
	notices := &groupTestNotices{}
	w.SetOnNotice(notices.add)
	w.talk("A")
	w.ring("B")
	hangup := hangupFn
	hangupFn = func(c *meowcaller.Call) error {
		err := hangup(c) // the library ends the call first and then tells the server
		w.onCallEvent(groupTestNotice("G"))
		if w.engage(meowcaller.IncomingOffer{CallID: "G", Group: true}) {
			t.Error("took up a group call")
		}
		w.ring("D")
		if err := w.ensureIdle(); err == nil {
			t.Error("free for a call of our own")
		}
		return err
	}
	if err := w.AnswerSecond("B"); err != nil {
		t.Errorf("answer: %v", err)
	}
	w.wantCalls("B", "D")
	w.want("ops", w.did(), []string{"hangup A", "answer B"})
	voipTestWait(t, "a notice of the group call", func() bool { return len(notices.all()) == 1 })
}

// The user declines somebody who waits just as the current call ends: that is
// no missed call, whichever of the two the library tells first.
func TestDeclinedAsItsTurnComes(t *testing.T) {
	w := newWaitingTest(t)
	a := w.talk("A")
	w.ring("B")
	rejectFn = func(c *meowcaller.Call) error {
		waitingTestOver(c)
		waitingTestEnd(a, "remote hangup")
		waitingTestTell(c, "rejected")
		return nil
	}
	if err := w.RejectSecond("B"); err != nil {
		t.Error(err)
	}
	w.wantCalls("", "")
	w.want("missed", w.missedIDs(), nil)
	w.wantHistory(2, "end A ended remote hangup", "end B ended rejected")
	if m := w.states.missed(); len(m) != 0 {
		t.Errorf("told as missed: %+v", m)
	}
}

// waitingTestTell has the library tell whoever listens to call that it is over.
func waitingTestTell(call *meowcaller.Call, reason string) {
	mu := missedTestField[sync.Mutex](call, "mu")
	mu.Lock()
	fn := *missedTestField[func(string)](call, "onEnd")
	mu.Unlock()
	fn(reason)
}

// The first call ends as it is set aside: the library may have looked up who
// listens before that. Its end is still in the history once, and told once.
func TestCallEndsAsItIsSetAside(t *testing.T) {
	w := newWaitingTest(t)
	a := w.ring("A")
	w.ring("B")
	listener := *missedTestField[func(string)](a, "onEnd")
	waitingTestOver(a)
	if err := w.AnswerSecond("B"); err != nil {
		t.Fatal(err)
	}
	listener("remote hangup")
	w.wantCalls("B", "")
	w.want("history", w.history()[2:], []string{"end A missed remote hangup"})
	if n := len(w.missedIDs()) + len(w.states.missed()); n != 1 {
		t.Errorf("told %d times", n)
	}
}

// The call has rung here for as long as it may when the user takes another one.
// It is not hung up: that would end the ringing on the phone.
func TestCallStopsRingingAsItIsSetAside(t *testing.T) {
	w := newWaitingTest(t)
	a := w.ring("A")
	if !w.stopRinging(a, "timeout") {
		t.Fatal("does not ring")
	}
	if !w.setAside(a) {
		t.Error("to be hung up although it is not ours any more")
	}
	b := w.talk("B")
	waitingTestEnd(b, "remote hangup")
	if !w.setAside(b) {
		t.Error("to be hung up although it is over")
	}
	w.want("ops", w.did(), nil)
}

// Quitting or logging out in the middle of answering somebody who waits: that
// call is not taken any more, and it is left to the phone.
func TestLeaveWhileASecondCallIsAnswered(t *testing.T) {
	w := newWaitingTest(t)
	w.talk("A")
	b := w.ring("B")
	w.ring("C")
	w.onHangup = func() {
		w.onHangup = nil
		if err := w.Leave(); err != nil {
			t.Error(err)
		}
		// The stores may be closed as soon as Leave is done.
		w.wantHistory(3, "end A ended hangup", "end B missed left", "end C missed left")
		// The user declined B just before that. It is the phone's by now.
		if err := w.decline(b); !errors.Is(err, ErrNoActiveCall) {
			t.Errorf("declined after quitting: %v", err)
		}
	}
	if err := w.AnswerSecond("B"); err == nil {
		t.Error("answered after quitting")
	}
	w.wantCalls("", "")
	if slices.Contains(w.did(), "answer B") || slices.Contains(w.did(), "reject B") {
		t.Errorf("ops: %q", w.did())
	}
	w.want("missed", w.missedIDs(), nil)
	voipTestWait(t, "every device to be closed", func() bool { return len(w.seams.open(true))+len(w.seams.open(false)) == 0 })
}

// Nobody rings here any more after quitting or logging out, nor is anybody told
// anything: the phone rings. A call of our own that is just being placed ends.
func TestNoCallsAfterLeave(t *testing.T) {
	w := newWaitingTest(t)
	if err := w.Leave(); err != nil {
		t.Fatal(err)
	}
	for _, group := range []bool{false, true} {
		if w.engage(meowcaller.IncomingOffer{CallID: "D", Group: group}) {
			t.Errorf("took up an offer, group %v", group)
		}
	}
	w.ring("B") // it was taken up just before
	if err := w.adopt(missedTestCall("O"), "outgoing", "somebody"); err == nil {
		t.Error("began a call")
	}
	if err := w.ensureIdle(); err == nil {
		t.Error("free for a call of our own")
	}
	w.wantCalls("", "")
	w.want("ops", w.did(), nil)
	w.want("history", w.history(), nil)
}

// If nobody tells us that a call is over, it stops ringing and waiting by
// itself, without a word to the caller. How long is counted from the first ring.
func TestCallsRingOnlySoLong(t *testing.T) {
	soon := func(w *waitingTest, current string) {
		w.t.Helper()
		voipTestWait(w.t, "nobody to wait, and "+current+" to be the call", func() bool {
			i := w.Info()
			return i.ID == current && i.Second == nil
		})
	}
	limit := func(t *testing.T, d time.Duration) {
		prev := groupRingMax
		t.Cleanup(func() { groupRingMax = prev })
		groupRingMax = d
	}
	t.Run("waiting", func(t *testing.T) {
		w := newWaitingTest(t)
		w.talk("A")
		limit(t, 20*time.Millisecond)
		b := w.ring("B")
		soon(w, "A")
		w.wantHistory(2, "end B missed timeout")
		w.want("missed", w.missedIDs(), []string{"B"})
		w.want("ops", w.did(), nil)
		waitingTestEnd(b, "remote hangup") // told after all
		w.want("missed", w.missedIDs(), []string{"B"})
		w.wantHistory(2, "end B missed timeout")
	})
	t.Run("the current one", func(t *testing.T) {
		w := newWaitingTest(t)
		limit(t, 20*time.Millisecond)
		a := w.ring("A")
		soon(w, "")
		waitingTestEnd(a, "remote hangup")
		w.wantHistory(1, "end A missed timeout")
		if m := w.states.missed(); len(m) != 1 || m[0].ID != "A" {
			t.Errorf("told as missed: %+v", m)
		}
		w.want("ops", w.did(), nil)
	})
	t.Run("the next one rings", func(t *testing.T) {
		w := newWaitingTest(t)
		limit(t, 20*time.Millisecond)
		w.ring("A")
		groupRingMax = time.Hour
		w.ring("B")
		soon(w, "B")
	})
	t.Run("counted from the first ring", func(t *testing.T) {
		w := newWaitingTest(t)
		a := w.talk("A")
		limit(t, 500*time.Millisecond)
		w.ring("B")
		groupRingMax = time.Hour
		waitingTestEnd(a, "remote hangup")
		if i := w.Info(); i.ID != "B" || i.State != "ringing" {
			t.Fatalf("%+v", i)
		}
		soon(w, "")
	})
	t.Run("not once it is answered", func(t *testing.T) {
		w := newWaitingTest(t)
		limit(t, 300*time.Millisecond)
		w.talk("A")
		time.Sleep(350 * time.Millisecond)
		w.wantCalls("A", "")
		w.want("ops", w.did(), nil)
	})
	t.Run("nor a call that we place", func(t *testing.T) {
		w := newWaitingTest(t)
		limit(t, 10*time.Millisecond)
		if err := w.adopt(missedTestCall("O"), "outgoing", "somebody"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(40 * time.Millisecond)
		w.wantCalls("O", "")
	})
	t.Run("an answer that fails takes as long as it takes", func(t *testing.T) {
		pAgain := ringAgain
		t.Cleanup(func() { ringAgain = pAgain })
		ringAgain = 5 * time.Millisecond
		w := newWaitingTest(t)
		w.talk("A")
		limit(t, 200*time.Millisecond)
		w.ring("B")
		w.answerErr = errors.New("offline")
		answer := answerFn
		answerFn = func(c *meowcaller.Call) error {
			time.Sleep(250 * time.Millisecond)
			if i := w.Info(); i.ID != "B" {
				t.Errorf("dropped while it is being answered: %+v", i)
			}
			return answer(c)
		}
		if err := w.AnswerSecond("B"); err == nil {
			t.Error("no error")
		}
		soon(w, "")
	})
}

// endHook is a History that says when a call is about to be over in it.
type endHook struct {
	History
	onEnd func()
}

func (h endHook) CallEnded(id, state, reason string, connectedAt, endedAt int64) {
	h.onEnd()
	h.History.CallEnded(id, state, reason, connectedAt, endedAt)
}

// The user answers B, so that A, which only rings, is to wait, and quits: A may
// move while Leave looks at those who wait. It is not hung up for that.
func TestLeaveAsTheFirstCallIsSetAside(t *testing.T) {
	w := newWaitingTest(t)
	a := w.ring("A")
	w.ring("B")
	w.ring("C")
	w.Manager.mu.Lock()
	b := w.takeWaitingLocked(0)
	w.Manager.mu.Unlock()
	asked := false
	w.SetHistory(endHook{w, func() {
		if asked {
			return
		}
		asked = true
		if !w.setAside(a) {
			t.Error("to be hung up")
		}
	}})
	if err := w.Leave(); err != nil {
		t.Error(err)
	}
	w.finishTaking(b, w.ringWaiting(b))
	w.wantCalls("", "")
	w.want("ops", w.did(), nil)
	w.wantOneEnd("A", "B", "C")
}

// wantOneEnd: each of those calls is over in the history, once.
func (w *waitingTest) wantOneEnd(ids ...string) {
	w.t.Helper()
	for _, id := range ids {
		ends := func() (n int) {
			for _, s := range w.history() {
				if strings.HasPrefix(s, "end "+id+" ") {
					n++
				}
			}
			return n
		}
		voipTestWait(w.t, "the history to have the end of "+id, func() bool { return ends() > 0 })
		if n := ends(); n != 1 {
			w.t.Errorf("%s ends %d times: %q", id, n, w.history())
		}
	}
}

// Whatever happens as the user quits: no call is left, no device stays open,
// nobody who rings hears of it, and the history has every end once.
func TestLeaveRace(t *testing.T) {
	for i := range 80 {
		t.Run("", func(t *testing.T) {
			w := newWaitingTest(t)
			talks := i%2 == 0
			var a *meowcaller.Call
			if talks {
				a = w.talk("A")
			} else {
				w.ring("A")
			}
			w.ring("B")
			c := w.ring("C")
			var wg sync.WaitGroup
			for _, f := range []func(){
				func() { _ = w.Leave() },
				func() { _ = w.AnswerSecond("B") },
				func() {
					if talks {
						waitingTestEnd(a, "remote hangup")
					}
				},
				func() { waitingTestEnd(c, "remote hangup") },
			} {
				wg.Add(1)
				go func() { defer wg.Done(); f() }()
			}
			wg.Wait()
			w.wantCalls("", "")
			w.wantOneEnd("A", "B", "C")
			for _, op := range w.did() {
				if strings.HasPrefix(op, "reject") || !talks && op == "hangup A" {
					t.Errorf("ops: %q", w.did())
				}
			}
			voipTestWait(t, "every device to be closed", func() bool { return len(w.seams.open(true))+len(w.seams.open(false)) == 0 })
		})
	}
}
