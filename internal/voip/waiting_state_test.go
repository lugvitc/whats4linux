package voip

import (
	"testing"
	"time"

	meowcaller "github.com/purpshell/meowcaller"
	"github.com/purpshell/meowcaller/signaling"
	"go.mau.fi/whatsmeow/types/events"
)

// What the user chose while a call rang is still chosen when it rings again
// after another one.
func TestSetAsideKeepsWhatTheUserChose(t *testing.T) {
	w := newWaitingTest(t)
	w.seams.video = true
	w.ring("A")
	if err := w.SetMuted(true); err != nil {
		t.Fatal(err)
	}
	if err := w.SetCamera(false); err != nil {
		t.Fatal(err)
	}
	b := w.ring("B")
	if err := w.AnswerSecond("B"); err != nil {
		t.Fatal(err)
	}
	if i := w.Info(); i.ID != "B" || i.Muted {
		t.Errorf("B is %+v, want nobody to be muted", i)
	}
	waitingTestEnd(b, "remote hangup")
	if i := w.Info(); i.ID != "A" || !i.Muted {
		t.Errorf("A rings again as %+v, want it to be muted", i)
	}
	if err := w.AnswerSecond("A"); err != nil {
		t.Fatal(err)
	}
	w.Manager.mu.Lock()
	if !w.muted || w.cameraWantedLocked() {
		t.Errorf("answered with muted %v, camera %v", w.muted, w.cameraWantedLocked())
	}
	w.Manager.mu.Unlock()
	voipTestWait(t, "a muted microphone", func() bool { m := w.seams.open(true); return len(m) == 1 && m[0].isMuted() })
	voipTestWait(t, "A to be told", func() bool {
		w.seams.mu.Lock()
		defer w.seams.mu.Unlock()
		return len(w.seams.mutes) == 1 && w.seams.mutes[0].muted && w.seams.mutes[0].call.ID() == "A"
	})
}

// So does what the caller did about their video, before and while they waited.
func TestSetAsideKeepsTheCallersVideo(t *testing.T) {
	off := meowcaller.VideoState{Raw: signaling.VideoStateStopped}
	on := meowcaller.VideoState{Raw: signaling.VideoStateEnabled, Active: true}
	for name, tc := range map[string]struct {
		before, during *meowcaller.VideoState
		want           bool
	}{
		"nothing":           {nil, nil, true},
		"off before":        {&off, nil, false},
		"off while waiting": {nil, &off, false},
		"and on again":      {&off, &on, true},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWaitingTest(t)
			w.seams.video = true
			a := w.ring("A")
			if tc.before != nil {
				waitingTestVideo(a, *tc.before)
			}
			b := w.ring("B")
			if err := w.AnswerSecond("B"); err != nil {
				t.Fatal(err)
			}
			if tc.during != nil {
				waitingTestVideo(a, *tc.during)
			}
			waitingTestEnd(b, "remote hangup")
			if i := w.Info(); i.ID != "A" || !i.Video || i.VideoActive != tc.want {
				t.Errorf("A rings again with video %v, active %v, want it %v", i.Video, i.VideoActive, tc.want)
			}
			if err := w.AnswerSecond("A"); err != nil {
				t.Fatal(err)
			}
			if i := w.Info(); i.VideoActive != tc.want {
				t.Errorf("answered with active %v, want %v", i.VideoActive, tc.want)
			}
		})
	}
}

// The phone takes a call that waits here: the history says so, and how, whether
// the news comes before the end or after.
func TestWaitingCallTakenElsewhere(t *testing.T) {
	for name, news := range unansweredTestNews("B") {
		how := EndAcceptedElsewhere
		if name[:len(how)] != how {
			how = EndRejectedElsewhere
		}
		t.Run(name+" first", func(t *testing.T) {
			w := newWaitingTest(t)
			w.self = groupTestManager().self
			w.talk("A")
			b := w.ring("B")
			w.onCallEvent(news)
			waitingTestEnd(b, "timeout")
			w.wantHistory(2, "end B ended "+how)
			w.want("missed", w.missedIDs(), nil)
		})
		t.Run(name+" last", func(t *testing.T) {
			w := newWaitingTest(t)
			w.self = groupTestManager().self
			w.talk("A")
			b, c := w.ring("B"), w.ring("C")
			waitingTestEnd(b, "timeout")
			waitingTestEnd(c, "timeout")
			w.onCallEvent(news) // about B, though C was the last one
			w.onCallEvent(news) // changes nothing more
			w.wantHistory(3, "end B missed timeout", "end C missed timeout", "end B ended "+how)
			time.Sleep(5 * time.Millisecond)
			w.wantHistory(6)
		})
	}
	t.Run("before it waits", func(t *testing.T) {
		w := newWaitingTest(t)
		w.self = groupTestManager().self
		w.talk("A")
		w.onCallEvent(&events.CallReject{BasicCallMeta: missedTestMeta("B", groupTestMe, missedTestAt)})
		waitingTestEnd(w.ring("B"), "")
		w.wantHistory(2, "end B ended rejected_elsewhere")
	})
}

// The library knows that a call is over as soon as we decline it, and says so a
// moment later. What happens in between does not make it a missed call.
func TestDeclinedCallIsNeverMissed(t *testing.T) {
	for name, meanwhile := range map[string]func(w *waitingTest, a *meowcaller.Call){
		"nothing":                    func(*waitingTest, *meowcaller.Call) {},
		"the user answers the other": func(w *waitingTest, _ *meowcaller.Call) { _ = w.AnswerSecond("C") },
		"it rings no longer":         func(w *waitingTest, _ *meowcaller.Call) { w.stopRinging(w.call, "timeout") },
	} {
		t.Run("the current one, "+name, func(t *testing.T) {
			w := newWaitingTest(t)
			b := w.ring("B")
			w.ring("C")
			rejectFn = func(c *meowcaller.Call) error {
				waitingTestOver(c)
				meanwhile(w, b)
				waitingTestTell(c, "rejected")
				return nil
			}
			if err := w.Reject(); err != nil {
				t.Fatal(err)
			}
			w.wantDeclined("B")
		})
	}
	for name, meanwhile := range map[string]func(w *waitingTest, a *meowcaller.Call){
		"nothing":            func(*waitingTest, *meowcaller.Call) {},
		"the call ends":      func(_ *waitingTest, a *meowcaller.Call) { waitingTestEnd(a, "remote hangup") },
		"the user hangs up":  func(w *waitingTest, _ *meowcaller.Call) { _ = w.Hangup() },
		"another one begins": func(w *waitingTest, _ *meowcaller.Call) { w.ring("C") },
	} {
		t.Run("one that waits, "+name, func(t *testing.T) {
			w := newWaitingTest(t)
			a := w.talk("A")
			w.ring("B")
			rejectFn = func(c *meowcaller.Call) error {
				waitingTestOver(c)
				meanwhile(w, a)
				waitingTestTell(c, "rejected")
				return nil
			}
			if err := w.RejectSecond("B"); err != nil {
				t.Fatal(err)
			}
			w.wantDeclined("B")
		})
	}
}

func (w *waitingTest) wantDeclined(id string) {
	w.t.Helper()
	w.wantOneEnd(id)
	for _, s := range w.history() {
		if s == "end "+id+" ended rejected" {
			w.want("missed", w.missedIDs(), nil)
			if m := w.states.missed(); len(m) != 0 {
				w.t.Errorf("told as missed: %+v", m)
			}
			return
		}
	}
	w.t.Errorf("history %q, want %s to be declined", w.history(), id)
}
