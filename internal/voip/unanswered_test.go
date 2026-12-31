package voip

import (
	"slices"
	"sync"
	"testing"
	"time"

	meowcaller "github.com/purpshell/meowcaller"
	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/types/events"
)

// unansweredTestHistory remembers how calls ended.
type unansweredTestHistory struct {
	mu    sync.Mutex
	ends  []string
	start chan struct{} // if set, a call is written down only once it is closed
}

func (h *unansweredTestHistory) CallStarted(string, string, string, string, string, int64, bool) {
	if h.start != nil {
		<-h.start
	}
}
func (h *unansweredTestHistory) CallEnded(id, state, reason string, connectedAt, _ int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if connectedAt != 0 {
		state += " after talking"
	}
	h.ends = append(h.ends, id+" "+state+" "+reason)
}
func (h *unansweredTestHistory) list() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.ends)
}

// unansweredTestNews are the ways to hear that another device of ours took the
// call, or declined it.
func unansweredTestNews(id string) map[string]any {
	theirs, ours := missedTestMeta(id, groupTestAna, missedTestAt), missedTestMeta(id, groupTestMe, missedTestAt)
	offer := func(reason string) *events.CallOffer {
		return &events.CallOffer{BasicCallMeta: theirs, Data: &waBinary.Node{Tag: "offer",
			Attrs: waBinary.Attrs{"is_call_ended": "1", "terminate_reason": reason}}}
	}
	return map[string]any{
		"accepted_elsewhere, the end":    &events.CallTerminate{BasicCallMeta: theirs, Reason: "accepted_elsewhere"},
		"rejected_elsewhere, the end":    &events.CallTerminate{BasicCallMeta: theirs, Reason: "rejected_elsewhere"},
		"accepted_elsewhere, the notice": offer("accepted_elsewhere"),
		"rejected_elsewhere, the notice": offer("rejected_elsewhere"),
		"accepted_elsewhere, our phone":  &events.CallAccept{BasicCallMeta: ours},
		"rejected_elsewhere, our phone":  &events.CallReject{BasicCallMeta: ours},
	}
}

func unansweredTestCall(t *testing.T, h History) (*Manager, *meowcaller.Call) {
	t.Helper()
	groupTestInstall(t)
	m, call := groupTestManager(), missedTestCall(missedTestID)
	m.SetHistory(h)
	if err := m.adopt(call, "incoming", groupTestAna); err != nil {
		t.Fatal(err)
	}
	return m, call
}

// A call that the user took or declined on the phone is not missed, whether we
// hear so before its end or after.
func TestCallTakenElsewhereIsNotMissed(t *testing.T) {
	const how = len("accepted_elsewhere")
	for name, news := range unansweredTestNews(missedTestID) {
		want := missedTestID + " ended " + name[:how]
		t.Run(name+" first", func(t *testing.T) {
			h := &unansweredTestHistory{}
			m, call := unansweredTestCall(t, h)
			m.onCallEvent(news)
			missedTestEnd(call, "timeout")
			if got := h.list(); !slices.Equal(got, []string{want}) {
				t.Fatalf("%q", got)
			}
		})
		t.Run(name+" last", func(t *testing.T) {
			h := &unansweredTestHistory{}
			m, call := unansweredTestCall(t, h)
			missedTestEnd(call, "timeout")
			m.onCallEvent(news)
			m.onCallEvent(news) // changes nothing more
			voipTestWait(t, "the correction", func() bool { return len(h.list()) > 1 })
			time.Sleep(5 * time.Millisecond)
			if got := h.list(); !slices.Equal(got, []string{missedTestID + " missed timeout", want}) {
				t.Fatalf("%q", got)
			}
		})
	}
}

func TestUnansweredEnd(t *testing.T) {
	for _, tc := range []struct {
		reason    string
		elsewhere bool
		state     string
		why       string
	}{
		{"", false, "missed", ""},
		{"timeout", false, "missed", "timeout"},
		{"rejected", false, "ended", EndRejected}, // here
		{"rejected", true, "ended", EndRejected},
		{"left", false, "missed", "left"},
		{"accepted_elsewhere", false, "ended", EndAcceptedElsewhere},
		{"rejected_elsewhere", false, "ended", EndRejectedElsewhere},
		{"rejected_elsewhere", true, "ended", EndRejectedElsewhere},
		{"timeout", true, "ended", EndElsewhere},
		{"", true, "ended", EndElsewhere},
	} {
		if state, why := unansweredEnd(tc.reason, tc.elsewhere); state != tc.state || why != tc.why {
			t.Errorf("%q, %v: %q %q", tc.reason, tc.elsewhere, state, why)
		}
	}
}

// What says nothing of our other devices changes nothing.
func TestMissedStaysMissed(t *testing.T) {
	h := &unansweredTestHistory{}
	m, call := unansweredTestCall(t, h)
	theirs := missedTestMeta(missedTestID, groupTestAna, missedTestAt)
	other := []any{
		&events.CallTerminate{BasicCallMeta: theirs, Reason: "timeout"},
		&events.CallTerminate{BasicCallMeta: missedTestMeta("other", groupTestAna, missedTestAt), Reason: "accepted_elsewhere"},
		&events.CallAccept{BasicCallMeta: theirs},
		&events.CallReject{BasicCallMeta: theirs},
		&events.CallOffer{BasicCallMeta: theirs},
		&events.CallOffer{BasicCallMeta: theirs, Data: &waBinary.Node{Tag: "offer", Attrs: waBinary.Attrs{"is_call_ended": "1"}}},
		&events.CallPreAccept{BasicCallMeta: theirs},
	}
	for _, ev := range other {
		m.onCallEvent(ev)
	}
	missedTestEnd(call, "")
	for _, ev := range other {
		m.onCallEvent(ev)
	}
	time.Sleep(5 * time.Millisecond)
	if got := h.list(); !slices.Equal(got, []string{missedTestID + " missed "}) {
		t.Fatalf("%q", got)
	}
}

// A voice chat can ring again under the same ID: what became of it before says
// nothing of now.
func TestRingsAgainAfterItWasTaken(t *testing.T) {
	h := &unansweredTestHistory{}
	m, call := unansweredTestCall(t, h)
	taken := &events.CallTerminate{BasicCallMeta: missedTestMeta(missedTestID, groupTestAna, missedTestAt), Reason: "accepted_elsewhere"}
	m.onCallEvent(taken)
	missedTestEnd(call, "")
	for range 2 {
		m.onCallEvent(groupTestOffer(missedTestID, groupTestAna, groupTestJID, false))
		call = missedTestCall(missedTestID)
		if err := m.adopt(call, "incoming", groupTestJID); err != nil {
			t.Fatal(err)
		}
		missedTestEnd(call, "")
	}
	m.onCallEvent(groupTestOffer(missedTestID, groupTestAna, groupTestJID, false))
	m.onCallEvent(taken) // about the ringing that has just begun
	time.Sleep(5 * time.Millisecond)
	if got := h.list(); !slices.Equal(got, []string{missedTestID + " ended accepted_elsewhere", missedTestID + " missed ", missedTestID + " missed "}) {
		t.Fatalf("%q", got)
	}
}

// A call that was answered here keeps its own end.
func TestAnsweredHereAndElsewhere(t *testing.T) {
	h := &unansweredTestHistory{}
	m, call := unansweredTestCall(t, h)
	(*missedTestField[func(meowcaller.CallPhase)](call, "onState"))(meowcaller.CallPhaseActive)
	m.onCallEvent(&events.CallAccept{BasicCallMeta: missedTestMeta(missedTestID, groupTestMe, missedTestAt)})
	missedTestEnd(call, "hangup")
	if got := h.list(); !slices.Equal(got, []string{missedTestID + " ended after talking hangup"}) {
		t.Fatalf("%q", got)
	}
}

// Without a history there is nothing to correct.
func TestTakenElsewhereWithoutHistory(t *testing.T) {
	m, call := unansweredTestCall(t, nil)
	missedTestEnd(call, "")
	m.onCallEvent(&events.CallAccept{BasicCallMeta: missedTestMeta(missedTestID, groupTestMe, missedTestAt)})
	if m.missedEntry != nil || m.taken != (takenCall{missedTestID, EndAcceptedElsewhere}) {
		t.Fatalf("%+v, %+v", m.missedEntry, m.taken)
	}
}

// The beginning of the call is still being written when it ends and the news
// comes: the entries keep their order.
func TestCorrectionWaitsForTheEntry(t *testing.T) {
	groupTestInstall(t)
	h := &unansweredTestHistory{start: make(chan struct{})}
	m, call := groupTestManager(), missedTestCall(missedTestID)
	m.SetHistory(h)
	adopted := make(chan error, 1)
	go func() { adopted <- m.adopt(call, "incoming", groupTestAna) }()
	voipTestWait(t, "the call", func() bool { return groupTestCurrent(m) == call && missedTestListens(call) })
	go missedTestEnd(call, "")
	voipTestWait(t, "its end", func() bool { return groupTestCurrent(m) == nil })
	m.onCallEvent(&events.CallReject{BasicCallMeta: missedTestMeta(missedTestID, groupTestMe, missedTestAt)})
	time.Sleep(5 * time.Millisecond)
	if got := h.list(); len(got) != 0 {
		t.Fatalf("written before the beginning: %q", got)
	}
	close(h.start)
	if err := <-adopted; err != nil {
		t.Fatal(err)
	}
	voipTestWait(t, "both entries", func() bool { return len(h.list()) == 2 })
	if got := h.list(); !slices.Equal(got, []string{missedTestID + " missed ", missedTestID + " ended rejected_elsewhere"}) {
		t.Fatalf("%q", got)
	}
}

// Whichever comes first, the last entry is right.
func TestTakenElsewhereRaces(t *testing.T) {
	for range 20 {
		h := &unansweredTestHistory{}
		m, call := unansweredTestCall(t, h)
		var wg sync.WaitGroup
		for _, f := range []func(){
			func() { missedTestEnd(call, "") },
			func() {
				m.onCallEvent(&events.CallAccept{BasicCallMeta: missedTestMeta(missedTestID, groupTestMe, missedTestAt)})
			},
			m.notify,
		} {
			wg.Add(1)
			go func() { defer wg.Done(); f() }()
		}
		wg.Wait()
		voipTestWait(t, "the right entry", func() bool {
			got := h.list()
			return len(got) > 0 && got[len(got)-1] == missedTestID+" ended accepted_elsewhere"
		})
	}
}
