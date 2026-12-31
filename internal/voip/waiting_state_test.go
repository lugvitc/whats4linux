package voip

import (
	"testing"
	"time"

	meowcaller "github.com/purpshell/meowcaller"
	"go.mau.fi/whatsmeow/types/events"
)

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
