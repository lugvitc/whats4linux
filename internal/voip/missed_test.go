package voip

import (
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"
	"unsafe"

	meowcaller "github.com/purpshell/meowcaller"
	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

const missedTestID = "M1"

var missedTestAt = time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)

// missedTestField is a private field of the library's call.
func missedTestField[T any](call *meowcaller.Call, name string) *T {
	f := reflect.ValueOf(call).Elem().FieldByName(name)
	return (*T)(unsafe.Pointer(f.UnsafeAddr()))
}

// missedTestCall is a call that has an ID and can end like a real one.
func missedTestCall(id string) *meowcaller.Call {
	call := &meowcaller.Call{}
	*missedTestField[string](call, "id") = id
	*missedTestField[meowcaller.CallPhase](call, "phase") = meowcaller.CallPhaseRinging
	return call
}

// missedTestEnd ends call the way the library does.
func missedTestEnd(call *meowcaller.Call, reason string) {
	mu := missedTestField[sync.Mutex](call, "mu")
	mu.Lock()
	*missedTestField[meowcaller.CallPhase](call, "phase") = meowcaller.CallPhaseEnded
	mu.Unlock()
	if fn := *missedTestField[func(meowcaller.CallPhase)](call, "onState"); fn != nil {
		fn(meowcaller.CallPhaseEnded)
	}
	(*missedTestField[func(string)](call, "onEnd"))(reason)
}

// missedTestListens: somebody waits for the end of call.
func missedTestListens(call *meowcaller.Call) bool {
	mu := missedTestField[sync.Mutex](call, "mu")
	mu.Lock()
	defer mu.Unlock()
	return *missedTestField[func(string)](call, "onEnd") != nil
}

type missedTestStates struct {
	mu   sync.Mutex
	list []Info
}

func (s *missedTestStates) add(i Info) { s.mu.Lock(); s.list = append(s.list, i); s.mu.Unlock() }
func (s *missedTestStates) count() int { s.mu.Lock(); defer s.mu.Unlock(); return len(s.list) }
func (s *missedTestStates) all() []Info {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.list)
}
func (s *missedTestStates) missed() []Info {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Info
	for _, i := range s.list {
		if i.EndReason == EndMissed {
			out = append(out, i)
		}
	}
	return out
}
func (s *missedTestStates) last() Info {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.list) == 0 {
		return Info{}
	}
	return s.list[len(s.list)-1]
}

func missedTestMeta(id, from string, at time.Time) types.BasicCallMeta {
	j, err := types.ParseJID(from)
	if err != nil {
		panic(err)
	}
	return types.BasicCallMeta{CallID: id, From: j, CallCreator: j, Timestamp: at}
}

// Only a call that nobody took, here or on another device of ours, and that we
// did not decline, is a missed one.
func TestMissedCall(t *testing.T) {
	ended := missedTestAt.Add(time.Minute)
	terminate := func(id, reason string) func(*Manager, *meowcaller.Call) {
		return func(m *Manager, call *meowcaller.Call) {
			m.onCallEvent(&events.CallTerminate{BasicCallMeta: missedTestMeta(id, groupTestAna, ended), Reason: reason})
			missedTestEnd(call, reason)
		}
	}
	first := func(ev any, then func(*Manager, *meowcaller.Call)) func(*Manager, *meowcaller.Call) {
		return func(m *Manager, call *meowcaller.Call) { m.onCallEvent(ev); then(m, call) }
	}
	offer := func(reason string) *events.CallOffer {
		return &events.CallOffer{BasicCallMeta: missedTestMeta(missedTestID, groupTestAna, ended),
			Data: &waBinary.Node{Tag: "offer", Attrs: waBinary.Attrs{"terminate_reason": reason}}}
	}
	for name, tc := range map[string]struct {
		direction string // "": incoming
		end       func(*Manager, *meowcaller.Call)
		missed    bool
		at        time.Time
	}{
		"the caller gives up":        {end: terminate(missedTestID, ""), missed: true, at: ended},
		"nobody answers":             {end: terminate(missedTestID, "timeout"), missed: true, at: ended},
		"no word from the server":    {end: func(_ *Manager, c *meowcaller.Call) { missedTestEnd(c, "timeout") }, missed: true},
		"another call is over":       {end: first(&events.CallTerminate{BasicCallMeta: missedTestMeta("other", groupTestAna, ended), Reason: "accepted_elsewhere"}, terminate(missedTestID, "")), missed: true, at: ended},
		"answered on the phone":      {end: terminate(missedTestID, "accepted_elsewhere")},
		"declined on the phone":      {end: terminate(missedTestID, "rejected_elsewhere")},
		"we answer on another":       {end: first(&events.CallAccept{BasicCallMeta: missedTestMeta(missedTestID, groupTestMe, ended)}, terminate(missedTestID, ""))},
		"we decline on another":      {end: first(&events.CallReject{BasicCallMeta: missedTestMeta(missedTestID, groupTestMe, ended)}, terminate(missedTestID, ""))},
		"somebody else declines":     {end: first(&events.CallReject{BasicCallMeta: missedTestMeta(missedTestID, groupTestBen, ended)}, terminate(missedTestID, "")), missed: true, at: ended},
		"an offer says it was taken": {end: first(offer("accepted_elsewhere"), terminate(missedTestID, ""))},
		"an offer without content":   {end: first(&events.CallOffer{BasicCallMeta: missedTestMeta(missedTestID, groupTestAna, ended)}, terminate(missedTestID, "")), missed: true, at: ended},
		"declined here":              {end: func(_ *Manager, c *meowcaller.Call) { missedTestEnd(c, "rejected") }},
		"hung up here":               {end: func(_ *Manager, c *meowcaller.Call) { missedTestEnd(c, "hangup") }},
		"refused by the server":      {end: func(_ *Manager, c *meowcaller.Call) { missedTestEnd(c, "server:500") }},
		"while it is answered": {end: func(m *Manager, c *meowcaller.Call) {
			m.mu.Lock()
			m.record.answered = true
			m.mu.Unlock()
			missedTestEnd(c, "")
		}},
		"it was answered": {end: func(_ *Manager, c *meowcaller.Call) {
			(*missedTestField[func(meowcaller.CallPhase)](c, "onState"))(meowcaller.CallPhaseActive)
			missedTestEnd(c, "")
		}},
		"our own call": {direction: "outgoing", end: terminate(missedTestID, "timeout")},
	} {
		t.Run(name, func(t *testing.T) {
			groupTestInstall(t)
			m, states, hist := groupTestManager(), &missedTestStates{}, &groupHistoryStub{}
			m.SetOnChange(states.add)
			m.SetHistory(hist)
			call := missedTestCall(missedTestID)
			direction := tc.direction
			if direction == "" {
				direction = "incoming"
			}
			if err := m.adopt(call, direction, groupTestAna); err != nil {
				t.Fatal(err)
			}
			tc.end(m, call)
			got := states.missed()
			if !tc.missed {
				if len(got) != 0 {
					t.Fatalf("reported as missed: %+v", got)
				}
			} else if len(got) != 1 || got[0].ID != missedTestID || got[0].State != "ended" || !got[0].EndedAt.Equal(tc.at) {
				t.Fatalf("got %+v, want one, over at %v", got, tc.at)
			}
			if last := states.last(); last != (Info{State: "idle"}) {
				t.Fatalf("after the call %+v", last)
			}
			if len(hist.ended) != 1 {
				t.Fatalf("history %q", hist.ended)
			}
		})
	}
}

// The next call starts anew.
func TestMissedCallIsForgotten(t *testing.T) {
	groupTestInstall(t)
	m, states := groupTestManager(), &missedTestStates{}
	m.SetOnChange(states.add)
	call := missedTestCall(missedTestID)
	if err := m.adopt(call, "incoming", groupTestAna); err != nil {
		t.Fatal(err)
	}
	m.onCallEvent(&events.CallTerminate{BasicCallMeta: missedTestMeta(missedTestID, groupTestAna, missedTestAt), Reason: "accepted_elsewhere"})
	missedTestEnd(call, "accepted_elsewhere")
	next := missedTestCall("M2")
	if err := m.adopt(next, "incoming", groupTestAna); err != nil {
		t.Fatal(err)
	}
	missedTestEnd(next, "")
	if got := states.missed(); len(got) != 1 || got[0].ID != "M2" || !got[0].EndedAt.IsZero() {
		t.Fatalf("%+v", got)
	}
}

// A group call that stops ringing because nobody told us of its end is missed
// too. Its end is reckoned from the offer: that one may have waited for us at
// the server.
func TestMissedGroupCallWithoutAnEnd(t *testing.T) {
	groupTestInstall(t)
	groupRingMax = 10 * time.Millisecond
	m, states := groupTestManager(), &missedTestStates{}
	m.SetOnChange(states.add)
	offer := groupTestOffer(missedTestID, groupTestAna, groupTestJID, false)
	m.onCallEvent(offer)
	call := missedTestCall(missedTestID)
	s := func(who ...string) {
		callGroupStateFn = func(*meowcaller.Call) (meowcaller.GroupCallState, bool) { return groupTestState(1, who...), true }
	}
	s(groupTestAna, "connected")
	m.onIncoming(call)
	voipTestEnd(t, m, call)
	voipTestWait(t, "the call to be missed", func() bool { return len(states.missed()) == 1 && states.last().State == "idle" })
	got := states.missed()[0]
	if got.State != "ended" || got.Group == nil || got.ChatJID != groupTestJID || !got.EndedAt.Equal(offer.Timestamp.Add(groupRingMax)) {
		t.Fatalf("%+v, offered at %v", got, offer.Timestamp)
	}
}

// Quitting is no missed call, and neither is one that another device took
// before the ringing timed out.
func TestStoppedRingingIsNotMissed(t *testing.T) {
	groupTestInstall(t)
	callGroupStateFn = func(*meowcaller.Call) (meowcaller.GroupCallState, bool) {
		return groupTestState(1, groupTestAna, "connected"), true
	}
	m, states, hist := groupTestManager(), &missedTestStates{}, &groupHistoryStub{}
	m.SetOnChange(states.add)
	m.SetHistory(hist)
	m.onIncoming(missedTestCall("quit"))
	if err := m.Leave(); err != nil {
		t.Fatal(err)
	}
	m = groupTestManager()
	m.SetOnChange(states.add)
	m.SetHistory(hist)
	call := missedTestCall(missedTestID)
	m.onIncoming(call)
	offer := groupTestOffer(missedTestID, groupTestAna, groupTestJID, false)
	offer.Data.Attrs["terminate_reason"] = "accepted_elsewhere"
	m.onCallEvent(offer)
	if !m.stopRinging(call, "timeout") {
		t.Fatal("rings on")
	}
	if got := states.missed(); len(got) != 0 {
		t.Fatalf("%+v", got)
	}
	if !slices.Equal(hist.ended, []string{"missed", "ended"}) || states.last() != (Info{State: "idle"}) {
		t.Fatalf("history %q, last %+v", hist.ended, states.last())
	}
}

// The end of a call races with the event about it and with other news.
func TestMissedCallRaces(t *testing.T) {
	groupTestInstall(t)
	for range 20 {
		m, states := groupTestManager(), &missedTestStates{}
		m.SetOnChange(states.add)
		call := missedTestCall(missedTestID)
		if err := m.adopt(call, "incoming", groupTestAna); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		for _, f := range []func(){
			m.notify,
			func() {
				m.onCallEvent(&events.CallTerminate{BasicCallMeta: missedTestMeta(missedTestID, groupTestAna, missedTestAt)})
			},
			func() { missedTestEnd(call, "") },
			func() { _ = m.Info() },
		} {
			wg.Add(1)
			go func() { defer wg.Done(); f() }()
		}
		wg.Wait()
		voipTestWait(t, "one missed call", func() bool { return len(states.missed()) > 0 && states.last().State == "idle" })
	}
}
