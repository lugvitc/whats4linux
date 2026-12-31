package voip

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	meowcaller "github.com/purpshell/meowcaller"
	"go.mau.fi/whatsmeow"
)

func TestNamedCall(t *testing.T) {
	w := newWaitingTest(t)
	named := func(id string) string {
		w.Manager.mu.Lock()
		defer w.Manager.mu.Unlock()
		if c := w.namedLocked(id); c != nil {
			return c.ID()
		}
		return "none"
	}
	want := func(when string, ids map[string]string) {
		t.Helper()
		for id, call := range ids {
			if got := named(id); got != call {
				t.Errorf("%s, %q: %s, want %s", when, id, got, call)
			}
		}
	}
	want("no call", map[string]string{"": "none", "A": "none"})
	a := w.talk("A")
	w.ring("B")
	want("two calls", map[string]string{"": "A", "A": "A", "B": "none"})
	waitingTestOver(a)
	want("it is over", map[string]string{"": "none", "A": "none", "B": "none"})
	waitingTestTell(a, "remote hangup")
	want("the next one", map[string]string{"": "B", "A": "none", "B": "B"})
}

// namedTestControls are all things that the user can do to the call they see.
var namedTestControls = map[string]func(m *Manager, id string) error{
	"answer":     (*Manager).Answer,
	"reject":     (*Manager).Reject,
	"hang up":    (*Manager).Hangup,
	"mute":       func(m *Manager, id string) error { return m.SetMuted(id, true) },
	"unmute":     func(m *Manager, id string) error { return m.SetMuted(id, false) },
	"camera on":  func(m *Manager, id string) error { return m.SetCamera(id, true) },
	"camera off": func(m *Manager, id string) error { return m.SetCamera(id, false) },
	"screen on":  func(m *Manager, id string) error { return m.SetScreen(id, true, true) },
	"screen off": func(m *Manager, id string) error { return m.SetScreen(id, false, false) },
	"react":      func(m *Manager, id string) error { return m.SendReaction(id, "👍") },
	"raise hand": func(m *Manager, id string) error { return m.RaiseHand(id, true) },
	"add people": func(m *Manager, id string) error {
		return m.AddPeople(context.Background(), id, []string{groupTestCem})
	},
	"ring again": func(m *Manager, id string) error { return m.RingAgain(context.Background(), id, groupTestBen) },
	"pictures":   func(m *Manager, id string) error { return m.SetPictures(id, MaxPictures) },
	"let in":     func(m *Manager, id string) error { return m.Admit(context.Background(), id, groupTestDan, true) },
}

// The user sees one call and clicks, and meanwhile another one took its place:
// nothing happens to that one.
func TestControlsAfterTheCallChanged(t *testing.T) {
	for name, do := range namedTestControls {
		for _, state := range []string{"rings", "runs"} {
			t.Run(name+" as the next one "+state, func(t *testing.T) {
				peopleTestInstall(t)
				w := newWaitingTest(t)
				touch := func(what string) { w.add(&w.ops, what) }
				namedTestSeams(t, touch)
				a := w.talk("A")
				b := w.ring("B")
				waitingTestEnd(a, "remote hangup")
				if state == "runs" {
					if err := w.Answer("B"); err != nil {
						t.Fatal(err)
					}
					waitingTestPhase(b, meowcaller.CallPhaseActive)
					w.mediaFlows(b)
					voipTestWait(t, "the devices", func() bool { return len(w.seams.open(true)) == 1 && len(w.seams.open(false)) == 1 })
				}
				w.Manager.mu.Lock()
				w.group = &groupCall{people: []Person{{JID: groupTestBen, State: PersonLeft}}}
				w.video, w.muted = true, name == "unmute"
				w.link = &linkCall{call: b, in: true, waiting: []Person{{JID: groupTestDan}}, answering: map[string]bool{}}
				w.Manager.mu.Unlock()
				w.mu.Lock()
				w.ops = nil
				w.mu.Unlock()
				before := w.Info()
				done := make(chan error, 1)
				go func() { done <- do(w.Manager, "A") }()
				select {
				case err := <-done:
					if !errors.Is(err, ErrNoActiveCall) {
						t.Errorf("error %v", err)
					}
				case <-time.After(5 * time.Second):
					t.Error("is at work on the next call")
				}
				w.want("ops", w.did(), nil)
				if now := w.Info(); !reflect.DeepEqual(now, before) {
					t.Errorf("the next call is %+v, was %+v", now, before)
				}
				w.Manager.mu.Lock()
				if w.pictures != 0 || w.cameraChosen || w.camera != nil || w.screen != nil || len(w.asked) != 0 {
					t.Error("something is left behind in the next call")
				}
				w.group, w.link = nil, nil
				w.Manager.mu.Unlock()
				waitingTestEnd(b, "remote hangup")
			})
		}
	}
}

const groupTestDan = peopleTestDan

// namedTestSeams reports what is asked of the library, the system and the server.
func namedTestSeams(t *testing.T, touch func(string)) {
	pReact, pHand, pAdmit, pChoose := reactFn, raiseHandFn, admitFn, chooseScreenFn
	t.Cleanup(func() { reactFn, raiseHandFn, admitFn, chooseScreenFn = pReact, pHand, pAdmit, pChoose })
	reactFn = func(*meowcaller.Call, string) error { touch("react"); return nil }
	raiseHandFn = func(*meowcaller.Call, bool) error { touch("hand"); return nil }
	admitFn = func(context.Context, *meowcaller.Call, string, bool) error { touch("admit"); return nil }
	chooseScreenFn = func(context.Context, bool) (screenSource, error) { touch("screen"); return nil, errors.New("test") }
	reachableFn = func(_ context.Context, _ *whatsmeow.Client, who []string) ([]string, error) {
		touch("look up")
		return who, nil
	}
	addPersonFn = func(context.Context, *meowcaller.Call, string) error { touch("add"); return nil }
	ringPersonFn = func(context.Context, *meowcaller.Call, string) error { touch("ring"); return nil }
}

// The same while the calls change places: whatever comes first, the next caller
// rings, is neither answered nor declined, and hears nothing of a muted
// microphone.
func TestControlsWhileTheCallChanges(t *testing.T) {
	for range 60 {
		t.Run("", func(t *testing.T) {
			w := newWaitingTest(t)
			a := w.talk("A")
			w.ring("B")
			var wg sync.WaitGroup
			for _, do := range []func(){
				func() { waitingTestEnd(a, "remote hangup") },
				func() { _ = w.SetMuted("A", true) },
				func() { _ = w.SetCamera("A", false) },
				func() { _ = w.Hangup("A") },
				func() { _ = w.Answer("A") },
				func() { _ = w.Reject("A") },
				func() { _ = w.SetPictures("A", MaxPictures) },
			} {
				wg.Add(1)
				go func() { defer wg.Done(); do() }()
			}
			wg.Wait()
			voipTestWait(t, "B to ring", func() bool { return w.Info().ID == "B" })
			w.Manager.mu.Lock()
			defer w.Manager.mu.Unlock()
			if w.muted || w.cameraChosen || w.pictures != 0 || w.answeredLocked() {
				t.Errorf("muted %v, camera chosen %v, %d pictures, answering %v", w.muted, w.cameraChosen, w.pictures, w.answeredLocked())
			}
			if ops := w.did(); slices.ContainsFunc(ops, func(op string) bool { return strings.HasSuffix(op, " B") }) {
				t.Errorf("ops: %q", ops)
			}
		})
	}
}

// Two clicks on Answer, from the card and from the notification, answer once.
func TestAnswerTwice(t *testing.T) {
	w := newWaitingTest(t)
	w.ring("A")
	answer := answerFn
	answerFn = func(c *meowcaller.Call) error {
		if err := w.Answer("A"); !errors.Is(err, errAnswered) {
			t.Errorf("again: %v", err)
		}
		return answer(c)
	}
	if err := w.Answer("A"); err != nil {
		t.Fatal(err)
	}
	if err := w.Reject("A"); !errors.Is(err, errAnswered) {
		t.Errorf("declined afterwards: %v", err)
	}
	w.want("ops", w.did(), []string{"answer A"})
}

// The call that waits is declined just as its turn comes: it is declined all the
// same, and the history has it so.
func TestRejectWhileItsTurnComes(t *testing.T) {
	w := newWaitingTest(t)
	a := w.talk("A")
	w.ring("B")
	state := callGroupStateFn
	t.Cleanup(func() { callGroupStateFn = state })
	callGroupStateFn = func(c *meowcaller.Call) (meowcaller.GroupCallState, bool) {
		if len(w.did()) == 0 { // on its way from the queue
			if err := w.Reject("B"); err != nil {
				t.Error(err)
			}
		}
		return state(c)
	}
	waitingTestEnd(a, "remote hangup")
	voipTestWait(t, "no call", func() bool { return w.Info().ID == "" && len(w.did()) == 1 })
	w.want("ops", w.did(), []string{"reject B"})
	w.want("missed", w.missedIDs(), nil)
}
