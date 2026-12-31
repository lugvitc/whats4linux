package voip

import (
	"errors"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	meowcaller "github.com/purpshell/meowcaller"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// waitingTest is a Manager whose calls end like real ones, and what it did.
type waitingTest struct {
	*Manager
	t      *testing.T
	seams  *voipTestSeams
	states missedTestStates

	mu        sync.Mutex
	ops       []string // answer, reject and hangup, with the call's ID
	missed    []string
	hist      []string
	hangupErr error
	rejectErr error
	answerErr error
	onHangup  func()
}

func (w *waitingTest) add(list *[]string, s string) {
	w.mu.Lock()
	*list = append(*list, s)
	w.mu.Unlock()
}
func (w *waitingTest) did() []string { w.mu.Lock(); defer w.mu.Unlock(); return slices.Clone(w.ops) }
func (w *waitingTest) history() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.hist)
}
func (w *waitingTest) missedIDs() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.missed)
}

func (w *waitingTest) CallStarted(id, _, _, direction, state string, _ int64, _ bool) {
	w.add(&w.hist, "start "+id+" "+direction+" "+state)
}
func (w *waitingTest) SetCallVideo(string, bool) {}
func (w *waitingTest) CallEnded(id, state, reason string, _, _ int64) {
	w.add(&w.hist, "end "+id+" "+state+" "+reason)
}

func (s *voipTestSeams) speakersNow() []*voipTestDev {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.speakers)
}

func newWaitingTest(t *testing.T) *waitingTest {
	w := &waitingTest{Manager: &Manager{}, t: t, seams: voipTestInstall(t)}
	pReject, pStats := rejectFn, callStatsFn
	callStatsFn = func(*meowcaller.Call) meowcaller.MediaStats { return meowcaller.MediaStats{LastRelay: time.Now()} }
	t.Cleanup(func() {
		// Whoever still opens devices would find the real ones.
		voipTestWait(t, "nobody to open devices any more", func() bool {
			buf := make([]byte, 1<<20)
			return !strings.Contains(string(buf[:runtime.Stack(buf, true)]), "(*Manager).startAudio.func")
		})
		for _, busy := range []*sync.Mutex{&w.micMu, &w.speakerMu} {
			busy.Lock()
			busy.Unlock() //nolint:staticcheck // barrier
		}
		rejectFn, callStatsFn = pReject, pStats
	})
	answerFn = func(c *meowcaller.Call) error {
		w.add(&w.ops, "answer "+c.ID())
		w.mu.Lock()
		err := w.answerErr
		w.mu.Unlock()
		if err == nil {
			waitingTestPhase(c, meowcaller.CallPhaseConnecting)
		}
		return err
	}
	hangupFn = func(c *meowcaller.Call) error {
		w.add(&w.ops, "hangup "+c.ID())
		if w.onHangup != nil {
			w.onHangup()
		}
		waitingTestEnd(c, "hangup")
		return w.hangupErr
	}
	rejectFn = func(c *meowcaller.Call) error {
		w.add(&w.ops, "reject "+c.ID())
		waitingTestEnd(c, "rejected")
		return w.rejectErr
	}
	w.SetHistory(w)
	w.SetOnChange(w.states.add)
	w.SetOnMissed(func(i Info) { w.add(&w.missed, i.ID) })
	return w
}

// waitingTestPhase moves a call that is not over to phase, as the library does.
func waitingTestPhase(call *meowcaller.Call, phase meowcaller.CallPhase) {
	mu, now := missedTestField[sync.Mutex](call, "mu"), missedTestField[meowcaller.CallPhase](call, "phase")
	mu.Lock()
	over := *now == meowcaller.CallPhaseEnded
	if !over {
		*now = phase
	}
	fn := *missedTestField[func(meowcaller.CallPhase)](call, "onState")
	mu.Unlock()
	if !over && fn != nil {
		fn(phase)
	}
}

// waitingTestEnd ends call once, however often it is told to.
func waitingTestEnd(call *meowcaller.Call, reason string) {
	mu, now := missedTestField[sync.Mutex](call, "mu"), missedTestField[meowcaller.CallPhase](call, "phase")
	mu.Lock()
	over := *now == meowcaller.CallPhaseEnded
	*now = meowcaller.CallPhaseEnded
	state := *missedTestField[func(meowcaller.CallPhase)](call, "onState")
	mu.Unlock()
	if over {
		return
	}
	if state != nil {
		state(meowcaller.CallPhaseEnded)
	}
	mu.Lock()
	end := *missedTestField[func(string)](call, "onEnd")
	mu.Unlock()
	if end != nil {
		end(reason)
	}
}

// ring makes a call with that ID come in.
func (w *waitingTest) ring(id string) *meowcaller.Call {
	w.t.Helper()
	c := missedTestCall(id)
	voipTestEnd(w.t, w.Manager, c)
	w.onIncoming(c)
	return c
}

func (w *waitingTest) talk(id string) *meowcaller.Call {
	w.t.Helper()
	c := w.ring(id)
	if err := w.Answer(""); err != nil {
		w.t.Fatal(err)
	}
	voipTestWait(w.t, "the devices", func() bool { return len(w.seams.speakersNow()) == 1 && len(w.seams.open(true)) == 1 })
	w.mu.Lock()
	w.ops = nil
	w.mu.Unlock()
	return c
}

func (w *waitingTest) want(what string, got, want []string) {
	w.t.Helper()
	if !slices.Equal(got, want) {
		w.t.Errorf("%s: %q, want %q", what, got, want)
	}
}

// wantHistory checks the entries after the first skip, in any order: they are
// written in the background.
func (w *waitingTest) wantHistory(skip int, want ...string) {
	w.t.Helper()
	voipTestWait(w.t, "the history", func() bool { return len(w.history()) >= skip+len(want) })
	got := w.history()[skip:]
	slices.Sort(got)
	slices.Sort(want)
	w.want("history", got, want)
}

func (w *waitingTest) wantCalls(current, second string) {
	w.t.Helper()
	i := w.Info()
	got := ""
	if i.Second != nil {
		got = i.Second.ID
	}
	if i.ID != current || got != second {
		w.t.Errorf("in call %q with %q waiting, want %q and %q", i.ID, got, current, second)
	}
}

func TestSecondCallerWaits(t *testing.T) {
	w := newWaitingTest(t)
	w.talk("A")
	w.seams.mu.Lock()
	w.seams.video = true
	w.seams.mu.Unlock()
	w.ring("B")
	w.wantCalls("A", "B")
	if s := w.Info().Second; s == nil || !s.Video {
		t.Errorf("second %+v, want a video call", s)
	}
	voipTestWait(t, "the user to be told", func() bool {
		last := w.states.last()
		return last.ID == "A" && last.Second != nil && last.Second.ID == "B"
	})
	w.ring("C") // the third one waits behind
	w.wantCalls("A", "B")
	w.want("ops", w.did(), nil)
	w.want("history", w.history(), []string{"start A incoming ringing", "start B incoming ringing", "start C incoming ringing"})
}

func TestSecondCallerGivesUp(t *testing.T) {
	w := newWaitingTest(t)
	w.talk("A")
	b, c := w.ring("B"), w.ring("C")
	waitingTestEnd(b, "remote hangup")
	w.wantCalls("A", "C")
	w.want("missed", w.missedIDs(), []string{"B"})
	waitingTestEnd(c, "accepted_elsewhere")
	w.wantCalls("A", "")
	w.want("missed", w.missedIDs(), []string{"B"})
	w.wantHistory(3, "end B missed remote hangup", "end C ended accepted_elsewhere")
	if w.Info().State != "connecting" || len(w.states.missed()) != 0 {
		t.Errorf("the current call is told to be over: %+v", w.states.missed())
	}
}

// Another device takes the second call: whatsmeow's event says so first, the
// end of the call need not.
func TestSecondCallTakenElsewhere(t *testing.T) {
	w := newWaitingTest(t)
	w.self = func() []types.JID { return []types.JID{types.NewJID("1", types.DefaultUserServer)} }
	w.talk("A")
	b := w.ring("B")
	w.onCallOver(&events.CallAccept{BasicCallMeta: types.BasicCallMeta{CallID: "B", From: types.NewJID("1", types.DefaultUserServer)}})
	waitingTestEnd(b, "remote hangup")
	w.want("missed", w.missedIDs(), nil)
	w.wantCalls("A", "")
}

func TestRejectSecond(t *testing.T) {
	w := newWaitingTest(t)
	w.talk("A")
	w.ring("B")
	if err := w.Reject("B"); err != nil {
		t.Fatal(err)
	}
	w.wantCalls("A", "")
	w.want("ops", w.did(), []string{"reject B"})
	w.want("missed", w.missedIDs(), nil)
	if err := w.Reject("B"); !errors.Is(err, ErrNoActiveCall) {
		t.Errorf("nobody waits: %v", err)
	}
	w.ring("C")
	w.rejectErr = errors.New("offline")
	if err := w.Reject("C"); err == nil {
		t.Error("the error is lost")
	}
}

// The first of those who wait gives up as the user clicks: the click is not for
// the next one.
func TestSecondIsTheOneTheUserSaw(t *testing.T) {
	w := newWaitingTest(t)
	w.talk("A")
	b := w.ring("B")
	w.ring("C")
	waitingTestEnd(b, "remote hangup")
	if err := w.Reject("B"); !errors.Is(err, ErrNoActiveCall) {
		t.Errorf("reject: %v", err)
	}
	if err := w.Answer("B"); !errors.Is(err, ErrNoActiveCall) {
		t.Errorf("answer: %v", err)
	}
	w.wantCalls("A", "C")
	w.want("ops", w.did(), nil)
	w.ring("D") // whoever waits behind can be meant too
	if err := w.Reject("D"); err != nil {
		t.Error(err)
	}
	w.want("ops", w.did(), []string{"reject D"})
}

// The current call ends as the user clicks: the other one rings already, and
// what they do to it is meant for it. What they do to the one that ended is not
// (TestControlsAfterTheCallChanged).
func TestSecondIsTheCurrentCallByNow(t *testing.T) {
	for _, do := range []string{"answer B", "reject B"} {
		t.Run(do, func(t *testing.T) {
			w := newWaitingTest(t)
			a := w.talk("A")
			w.ring("B")
			waitingTestEnd(a, "remote hangup")
			w.wantCalls("B", "")
			run := w.Answer
			if do == "reject B" {
				run = w.Reject
			}
			if err := run("B"); err != nil {
				t.Error(err)
			}
			w.want("ops", w.did(), []string{do})
		})
	}
}

func TestAnswerSecond(t *testing.T) {
	w := newWaitingTest(t)
	w.talk("A")
	w.ring("B")
	w.ring("C")
	w.onHangup = func() { w.wantCalls("A", "") } // nobody else takes B meanwhile
	if err := w.Answer("B"); err != nil {
		t.Fatal(err)
	}
	w.onHangup = nil
	w.wantCalls("B", "C")
	voipTestWait(t, "the user to be told of C", func() bool { l := w.states.last(); return l.ID == "B" && l.Second != nil })
	w.want("ops", w.did(), []string{"hangup A", "answer B"})
	w.wantHistory(3, "end A ended hangup")
	voipTestWait(t, "the devices of the second call", func() bool { return len(w.seams.speakersNow()) == 2 })
	if s := w.seams.speakersNow(); !s[0].isClosed() || s[1].isClosed() {
		t.Errorf("speakers closed: %v %v, want the first only", s[0].isClosed(), s[1].isClosed())
	}
	for _, i := range w.states.all() {
		if i.ID == "B" && i.Second != nil && i.Second.ID == "B" {
			t.Errorf("B waits for itself: %+v", i)
		}
	}
	w.want("missed", w.missedIDs(), nil)
}

func TestAnswerSecondWhenTheHangupIsNotSent(t *testing.T) {
	w := newWaitingTest(t)
	w.talk("A")
	w.ring("B")
	w.hangupErr = errors.New("offline")
	if err := w.Answer("B"); err != nil {
		t.Fatal(err)
	}
	w.wantCalls("B", "")
}

func TestAnswerSecondNobodyWaits(t *testing.T) {
	w := newWaitingTest(t)
	w.talk("A")
	if err := w.Answer("B"); !errors.Is(err, ErrNoActiveCall) {
		t.Errorf("%v", err)
	}
	var none *Manager
	if none.Answer("B") == nil || none.Reject("B") == nil {
		t.Error("no manager, no error")
	}
	none.SetOnMissed(nil)
	w.want("ops", w.did(), nil)
}

// The second caller gives up while the first call is being ended.
func TestSecondCallerGivesUpWhileAnswering(t *testing.T) {
	w := newWaitingTest(t)
	w.talk("A")
	b := w.ring("B")
	w.onHangup = func() { waitingTestEnd(b, "remote hangup") }
	if err := w.Answer("B"); err == nil {
		t.Error("answered a call that is over")
	}
	voipTestWait(t, "both calls to be over", func() bool { return w.Info().State == "idle" })
	w.wantHistory(2, "end A ended hangup", "end B missed remote hangup")
	w.want("missed", w.missedIDs(), []string{"B"}) // with its way to call back
}

// It is over already, only its end is not told yet: the call that goes on must
// not be ended for nothing.
func TestAnswerSecondThatIsOver(t *testing.T) {
	w := newWaitingTest(t)
	w.talk("A")
	b := w.ring("B")
	*missedTestField[meowcaller.CallPhase](b, "phase") = meowcaller.CallPhaseEnded
	if err := w.Answer("B"); !errors.Is(err, ErrNoActiveCall) {
		t.Errorf("answered a call that is over: %v", err)
	}
	w.want("ops", w.did(), nil)
	w.wantCalls("A", "") // B can only be lost
	(*missedTestField[func(string)](b, "onEnd"))("remote hangup")
	w.wantCalls("A", "")
	w.want("missed", w.missedIDs(), []string{"B"})
}

func TestAnswerSecondFails(t *testing.T) {
	w := newWaitingTest(t)
	w.talk("A")
	w.ring("B")
	w.mu.Lock()
	w.answerErr = errors.New("offline")
	w.mu.Unlock()
	if err := w.Answer("B"); err == nil {
		t.Error("the error is lost")
	}
	if i := w.Info(); i.ID != "B" || i.State != "ringing" {
		t.Errorf("%+v, want B to ring on", i)
	}
}

// The first call only rings: it goes on ringing, on the phone and here.
func TestAnswerSecondWhileTheFirstRings(t *testing.T) {
	w := newWaitingTest(t)
	a := w.ring("A")
	w.ring("B")
	w.wantCalls("A", "B")
	if err := w.Answer("B"); err != nil {
		t.Fatal(err)
	}
	w.wantCalls("B", "A")
	w.want("ops", w.did(), []string{"answer B"})
	waitingTestEnd(a, "remote hangup")
	w.wantCalls("B", "")
	w.want("missed", w.missedIDs(), []string{"A"})
	w.wantHistory(2, "end A missed remote hangup")
}

// Whoever waits rings as any call once the current one is over.
func TestWaitingCallRingsNext(t *testing.T) {
	w := newWaitingTest(t)
	a := w.talk("A")
	w.ring("B")
	c := w.ring("C")
	waitingTestEnd(a, "remote hangup")
	w.wantCalls("B", "C")
	if i := w.Info(); i.State != "ringing" || i.Direction != "incoming" {
		t.Errorf("%+v", i)
	}
	waitingTestEnd(c, "remote hangup")
	if err := w.Reject("B"); err != nil {
		t.Fatal(err)
	}
	w.wantCalls("", "")
	w.want("ops", w.did(), []string{"reject B"})
	w.wantHistory(3, "end A ended remote hangup", "end C missed remote hangup", "end B ended rejected")
}

// Its offer may come again: the library would forget the call that waits.
func TestOfferOfAWaitingCallIsRepeated(t *testing.T) {
	w := newWaitingTest(t)
	w.talk("A")
	w.ring("B")
	if w.engage(meowcaller.IncomingOffer{CallID: "B"}) {
		t.Error("took up the offer of a call that waits")
	}
	w.onHangup = func() {
		if w.engage(meowcaller.IncomingOffer{CallID: "B"}) {
			t.Error("took up the offer of the call that is being answered")
		}
	}
	if err := w.Answer("B"); err != nil {
		t.Fatal(err)
	}
	if !w.engage(meowcaller.IncomingOffer{CallID: "D"}) {
		t.Error("refused another call")
	}
}

// The offer of a call that is over comes once more: nobody is there any more, and
// what became of the call must stay in the history.
func TestOfferOfACallThatIsOverIsRepeated(t *testing.T) {
	for name, end := range map[string]func(w *waitingTest, a *meowcaller.Call) error{
		"answered": func(w *waitingTest, _ *meowcaller.Call) error { return errors.Join(w.Answer("A"), w.Hangup("A")) },
		"declined": func(w *waitingTest, _ *meowcaller.Call) error { return w.Reject("A") },
		"missed":   func(_ *waitingTest, a *meowcaller.Call) error { waitingTestEnd(a, "timeout"); return nil },
		"rang for too long": func(w *waitingTest, a *meowcaller.Call) error {
			if !w.stopRinging(a, "timeout") {
				return errors.New("it did not ring")
			}
			return nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWaitingTest(t)
			a := w.ring("A")
			if err := end(w, a); err != nil {
				t.Fatal(err)
			}
			again := voiceChatOffer("A", false)
			again.Data.Content = nil
			delete(again.Data.Attrs, "lightweight")
			w.onCallEvent(again)
			if w.engage(meowcaller.IncomingOffer{CallID: "A"}) {
				t.Error("it rings again")
			}
			if !w.engage(meowcaller.IncomingOffer{CallID: "B"}) {
				t.Error("refused another call")
			}
			// We may be asked into it once it has become a group call.
			w.onCallEvent(groupTestOffer("A", groupTestAna, groupTestJID, false))
			if !w.engage(meowcaller.IncomingOffer{CallID: "A", Group: true}) {
				t.Error("refused to be asked into a group call")
			}
		})
	}
}

// Quitting leaves those who wait to the phone.
func TestLeaveWhileSomebodyWaits(t *testing.T) {
	w := newWaitingTest(t)
	w.talk("A")
	b := w.ring("B")
	if err := w.Leave(); err != nil {
		t.Fatal(err)
	}
	w.wantCalls("", "")
	w.want("ops", w.did(), []string{"hangup A"})
	waitingTestEnd(b, "remote hangup") // told all the same
	w.wantHistory(2, "end B missed left", "end A ended hangup")
	w.want("missed", w.missedIDs(), nil)
}

func TestWaitingRace(t *testing.T) {
	for range 40 {
		t.Run("", waitingRace)
	}
}

func waitingRace(t *testing.T) {
	w := newWaitingTest(t)
	a := w.talk("A")
	b := w.ring("B")
	var wg sync.WaitGroup
	for _, f := range []func(){
		func() { waitingTestEnd(a, "remote hangup") },
		func() { _ = w.Answer("B") },
		func() { waitingTestEnd(b, "remote hangup") },
		func() { _ = w.Reject("B") },
	} {
		wg.Add(1)
		go func() { defer wg.Done(); f() }()
	}
	wg.Wait()
	voipTestWait(t, "everything to be over", func() bool { i := w.Info(); return i.State == "idle" && i.Second == nil })
	w.wantOneEnd("A", "B")
}
