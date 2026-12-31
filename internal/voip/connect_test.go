package voip

import (
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	meowcaller "github.com/purpshell/meowcaller"
)

// connectTestLine is a manager whose calls get no media, on a fake clock.
type connectTestLine struct {
	*statusTestSeams
	*Manager
	call   *meowcaller.Call
	states *missedTestStates
	hist   *unansweredTestHistory
	accept func() // the other side picks up
	hungUp atomic.Int32
}

func connectTest(t *testing.T, name string, f func(t *testing.T, l *connectTestLine)) {
	t.Run(name, func(t *testing.T) {
		l := &connectTestLine{statusTestSeams: statusTestInstall(t), Manager: groupTestManager(),
			states: &missedTestStates{}, hist: &unansweredTestHistory{}}
		pAccept := watchAcceptFn
		t.Cleanup(func() { watchAcceptFn = pAccept })
		watchAcceptFn = func(_ *meowcaller.Call, fn func()) { l.accept = fn }
		hangupFn = func(c *meowcaller.Call) error {
			l.hungUp.Add(1)
			missedTestEnd(c, "hangup")
			return errors.New("the server does not answer")
		}
		l.SetOnChange(l.states.add)
		l.SetHistory(l.hist)
		synctest.Test(t, func(t *testing.T) {
			f(t, l)
			if l.call != nil && groupTestCurrent(l.Manager) == l.call {
				missedTestEnd(l.call, "")
			}
		})
	})
}

func (l *connectTestLine) begin(t *testing.T, direction, chat string) {
	t.Helper()
	l.call = missedTestCall(missedTestID)
	if err := l.adopt(l.call, direction, chat); err != nil {
		t.Fatal(err)
	}
}

func (l *connectTestLine) answer() {
	(*missedTestField[func(meowcaller.CallPhase)](l.call, "onState"))(meowcaller.CallPhaseConnecting)
	l.startAudio(l.call, false)
}

// endsAfter: the call goes on for all but the last second of d, and then ends
// because it did not connect.
func (l *connectTestLine) endsAfter(t *testing.T, d time.Duration) {
	t.Helper()
	l.goesOn(t, d-time.Second/2)
	time.Sleep(time.Second)
	synctest.Wait()
	if l.hungUp.Load() != 1 || groupTestCurrent(l.Manager) != nil {
		t.Fatalf("goes on after %v", d)
	}
	if got := l.hist.list(); !slices.Equal(got, []string{missedTestID + " ended " + EndNoConnection}) {
		t.Errorf("history %q", got)
	}
	if !slices.ContainsFunc(l.states.all(), func(i Info) bool { return i.State == "ended" && i.EndReason == EndNoConnection }) {
		t.Errorf("the listener does not hear why: %+v", l.states.all())
	}
}

func (l *connectTestLine) goesOn(t *testing.T, d time.Duration) {
	t.Helper()
	time.Sleep(d)
	synctest.Wait()
	if l.hungUp.Load() != 0 || groupTestCurrent(l.Manager) != l.call {
		t.Fatalf("over within %v", d)
	}
}

const connectTestLong = 10 * time.Minute

func TestCallThatNeverConnects(t *testing.T) {
	connectTest(t, "we answered", func(t *testing.T, l *connectTestLine) {
		l.begin(t, "incoming", groupTestAna)
		l.goesOn(t, groupRingMax-time.Second) // rings
		l.answer()
		l.endsAfter(t, connectMax)
	})
	connectTest(t, "they picked up", func(t *testing.T, l *connectTestLine) {
		l.begin(t, "outgoing", groupTestAna)
		l.answer()                   // our microphone is on from the start
		l.goesOn(t, connectTestLong) // and it may say "connecting" while it rings there
		l.accept()
		l.endsAfter(t, connectMax)
	})
	connectTest(t, "somebody picked up in a group", func(t *testing.T, l *connectTestLine) {
		statusTestGroup(groupTestAna, "receipt", groupTestBen, "receipt")
		l.begin(t, "outgoing", groupTestJID)
		l.answer()
		l.goesOn(t, connectTestLong) // nobody is there yet
		l.onGroupState(l.call, groupTestState(2, groupTestAna, "connected", groupTestBen, "receipt"))
		l.goesOn(t, connectMax-5*time.Second)
		l.onGroupState(l.call, groupTestState(3, groupTestAna, "terminated", groupTestBen, "receipt"))
		l.goesOn(t, connectTestLong) // we wait for the others again
		l.onGroupState(l.call, groupTestState(4, groupTestAna, "terminated", groupTestBen, "connected"))
		l.endsAfter(t, connectMax)
	})
	connectTest(t, "they hold the call for a while", func(t *testing.T, l *connectTestLine) {
		l.begin(t, "incoming", groupTestAna)
		l.answer()
		l.goesOn(t, connectMax-5*time.Second)
		l.hold(statusTestJID(groupTestAna), true)
		l.goesOn(t, connectTestLong)
		l.hold(statusTestJID(groupTestAna), false)
		l.endsAfter(t, connectMax)
	})
}

// One side gives up first, here because the library cannot reach the relay.
func TestCallThatFailsToConnect(t *testing.T) {
	const talked = " after talking"
	for _, tc := range []struct {
		name  string
		begin func(t *testing.T, l *connectTestLine)
		end   string // the library's word
		want  string // in the history
	}{
		{"our relay", func(t *testing.T, l *connectTestLine) { l.begin(t, "incoming", groupTestAna); l.answer() }, "media_lost", " ended " + EndNoConnection},
		{"our relay before they pick up", func(t *testing.T, l *connectTestLine) { l.begin(t, "outgoing", groupTestAna); l.answer() }, "media_lost", " ended " + EndNoConnection},
		{"our relay in a group", func(t *testing.T, l *connectTestLine) {
			statusTestGroup(groupTestAna, "connected", groupTestBen, "receipt")
			l.begin(t, "outgoing", groupTestJID)
			l.answer()
		}, "media_lost", " ended " + EndNoConnection},
		{"theirs, when they called", func(t *testing.T, l *connectTestLine) { l.begin(t, "incoming", groupTestAna); l.answer() }, "", " ended " + EndNoConnection},
		{"theirs, when we did", func(t *testing.T, l *connectTestLine) {
			l.begin(t, "outgoing", groupTestAna)
			l.answer()
			l.accept()
		}, "remote hangup", " ended " + EndNoConnection},

		{"we hang up", func(t *testing.T, l *connectTestLine) { l.begin(t, "incoming", groupTestAna); l.answer() }, EndHangup, " ended " + EndHangup},
		{"they do not pick up", func(t *testing.T, l *connectTestLine) { l.begin(t, "outgoing", groupTestAna); l.answer() }, "timeout", " ended timeout"},
		{"they decline", func(t *testing.T, l *connectTestLine) { l.begin(t, "outgoing", groupTestAna); l.answer() }, EndRejected, " ended " + EndRejected},
		{"nobody answered here", func(t *testing.T, l *connectTestLine) { l.begin(t, "incoming", groupTestAna) }, "media_lost", " missed media_lost"},
		{"our phone answered", func(t *testing.T, l *connectTestLine) { l.begin(t, "incoming", groupTestAna); l.answer() }, EndAcceptedElsewhere, " ended " + EndAcceptedElsewhere},
		{"they were quiet", func(t *testing.T, l *connectTestLine) {
			l.begin(t, "incoming", groupTestAna)
			l.answer()
			l.set(func() { l.stats.LastRelay = time.Now() })
		}, "", " ended "},
		{"lost later", func(t *testing.T, l *connectTestLine) {
			l.begin(t, "incoming", groupTestAna)
			l.answer()
			l.mediaFlows(l.call)
		}, "media_lost", " ended" + talked + " media_lost"},
	} {
		connectTest(t, tc.name, func(t *testing.T, l *connectTestLine) {
			tc.begin(t, l)
			missedTestEnd(l.call, tc.end)
			if got := l.hist.list(); !slices.Equal(got, []string{missedTestID + tc.want}) {
				t.Errorf("history %q", got)
			}
			failed := strings.HasSuffix(tc.want, EndNoConnection)
			if told := slices.ContainsFunc(l.states.all(), func(i Info) bool { return i.EndReason == EndNoConnection }); told != failed {
				t.Errorf("told why: %v", told)
			}
		})
	}
}

// From the first byte on, the library sees to it that a dead call ends.
func TestCallThatConnects(t *testing.T) {
	connectTest(t, "with sound", func(t *testing.T, l *connectTestLine) {
		l.begin(t, "incoming", groupTestAna)
		l.answer()
		l.goesOn(t, connectMax-2*time.Second)
		l.mediaFlows(l.call)
		if l.connect.stop != nil {
			t.Error("the watch goes on")
		}
		l.goesOn(t, connectTestLong)
	})
	connectTest(t, "with sound before the microphone is on", func(t *testing.T, l *connectTestLine) {
		l.begin(t, "incoming", groupTestAna)
		l.mediaFlows(l.call)
		l.answer()
		if l.connect.stop != nil {
			t.Error("it is watched")
		}
		l.goesOn(t, connectTestLong)
	})
	connectTest(t, "to a relay where all are quiet", func(t *testing.T, l *connectTestLine) {
		l.begin(t, "incoming", groupTestAna)
		l.answer()
		l.goesOn(t, connectMax-2*time.Second)
		l.set(func() { l.stats.LastRelay = time.Now() })
		l.goesOn(t, connectTestLong)
	})
	connectTest(t, "too late", func(t *testing.T, l *connectTestLine) {
		l.begin(t, "incoming", groupTestAna)
		l.answer()
		stop := l.connect.stop
		l.mediaFlows(l.call)
		l.giveUpConnecting(l.call, stop) // had already decided to
		l.goesOn(t, time.Second)
	})
}

// The next call has its own time.
func TestConnectingEndsWithTheCall(t *testing.T) {
	connectTest(t, "hung up", func(t *testing.T, l *connectTestLine) {
		l.begin(t, "outgoing", groupTestAna)
		l.answer()
		l.accept()
		l.goesOn(t, connectMax-5*time.Second)
		old := l.accept
		missedTestEnd(l.call, "hangup")
		if l.connect != (connectWatch{}) {
			t.Errorf("left over: %+v", l.connect)
		}
		l.begin(t, "outgoing", groupTestAna)
		l.answer()
		old() // is about the call before
		l.goesOn(t, connectTestLong)
	})
}
