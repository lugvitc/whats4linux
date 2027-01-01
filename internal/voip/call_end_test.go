package voip

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	meowcaller "github.com/purpshell/meowcaller"
	"go.mau.fi/whatsmeow"
	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// callEndTest is a Manager that calls can reach in every way there is. They all
// have the ID "X"; one that is let in beside them is "A".
type callEndTest struct {
	*waitingTest
	// place makes the library's next call, which is X.
	place func() *meowcaller.Call
}

func newCallEndTest(t *testing.T) *callEndTest {
	w := &callEndTest{waitingTest: newWaitingTest(t)}
	w.client = &meowcaller.Client{}
	w.self = func() []types.JID { return []types.JID{types.NewJID("100000000000009", types.HiddenUserServer)} }
	w.place = func() *meowcaller.Call { return missedTestCall("X") }
	pAsk, pLink, pChat, pUnheard := askLinkFn, joinLinkFn, joinVoiceChatFn, unheardEnd
	t.Cleanup(func() { askLinkFn, joinLinkFn, joinVoiceChatFn, unheardEnd = pAsk, pLink, pChat, pUnheard })
	unheardEnd = 10 * time.Millisecond
	askLinkFn = func(context.Context, *whatsmeow.Client, func(string) (waBinary.Node, error)) (*waBinary.Node, error) {
		return linkTestAck("link_query", waBinary.Attrs{"token": linkTestToken, "media": "audio"}, false), nil
	}
	joinLinkFn = func(context.Context, *meowcaller.Client, string, bool) (*meowcaller.Call, error) {
		return w.place(), nil
	}
	joinVoiceChatFn = func(context.Context, *meowcaller.Client, string) (*meowcaller.Call, error) { return w.place(), nil }
	return w
}

// callEndWays are the ways in which a call begins here.
var callEndWays = map[string]func(w *callEndTest) error{
	"it rings": func(w *callEndTest) error { w.onIncoming(w.place()); return nil },
	"it waits": func(w *callEndTest) error { w.ring("A"); w.onIncoming(w.place()); return nil },
	"we call": func(w *callEndTest) error {
		return w.start(w.t.Context(), "peer@s.whatsapp.net", false, func() (*meowcaller.Call, error) { return w.place(), nil })
	},
	"by a link": func(w *callEndTest) error { return w.JoinLink(w.t.Context(), linkTestToken, false) },
	"a voice chat of others": func(w *callEndTest) error {
		w.onCallEvent(voiceChatOffer("X", false))
		return w.JoinVoiceChat(w.t.Context(), groupTestJID, "X")
	},
}

// wantOver: X is over and forgotten, the history has its end once, and nothing
// is open for it.
func (w *callEndTest) wantOver(way string) {
	w.t.Helper()
	left := ""
	if way == "it waits" {
		left = "A"
	}
	voipTestWait(w.t, "the call to be forgotten", func() bool {
		w.Manager.mu.Lock()
		defer w.Manager.mu.Unlock()
		return len(w.waiting) == 0 && (w.call == nil && left == "" || w.call != nil && w.call.ID() == left)
	})
	w.wantOneEnd("X")
	voipTestWait(w.t, "every device to be closed", func() bool { return len(w.seams.open(true))+len(w.seams.open(false)) == 0 })
}

// The library tells the end of a call to whoever listens at that moment, and
// never again. So the call can be over before anybody could hear of it.
func TestCallThatWasOverBeforeWeListened(t *testing.T) {
	for way, begin := range callEndWays {
		t.Run(way, func(t *testing.T) {
			w := newCallEndTest(t)
			w.place = func() *meowcaller.Call {
				c := missedTestCall("X")
				waitingTestOver(c)
				return c
			}
			if err := begin(w); err != nil {
				t.Fatal(err)
			}
			w.wantOver(way)
			if mics, speakers := w.seams.opened(); len(mics)+len(speakers) != 0 {
				t.Errorf("opened %q and %q for a call that was over", mics, speakers)
			}
		})
	}
}

// It ends while it is made the current call, or one that waits: before anybody
// else can know it, and while the history hears of it.
func TestCallEndsAsItBegins(t *testing.T) {
	for way, begin := range callEndWays {
		t.Run(way+", at once", func(t *testing.T) {
			w := newCallEndTest(t)
			var x *meowcaller.Call
			w.place = func() *meowcaller.Call { x = missedTestCall("X"); return x }
			group := callGroupStateFn
			t.Cleanup(func() { callGroupStateFn = group })
			looks := 1
			if way == "it rings" || way == "it waits" {
				looks = 2 // onIncoming looks first
			}
			callGroupStateFn = func(c *meowcaller.Call) (meowcaller.GroupCallState, bool) {
				if c == x {
					if looks--; looks == 0 { // about to be the current call
						waitingTestEnd(c, "remote hangup")
					}
				}
				return meowcaller.GroupCallState{}, false
			}
			if err := begin(w); err != nil {
				t.Fatal(err)
			}
			w.wantOver(way)
			if h := w.history(); !slices.ContainsFunc(h, func(s string) bool {
				return s == "end X ended remote hangup" || s == "end X missed remote hangup"
			}) {
				t.Errorf("history %q, want the library's reason", h)
			}
		})
		// The library tells whatever is new to whoever registers a listener just
		// then, before that returns.
		t.Run(way+", as we begin to listen", func(t *testing.T) {
			if way == "it waits" {
				t.Skip("nothing more is listened to until it rings")
			}
			w := newCallEndTest(t)
			var x *meowcaller.Call
			w.place = func() *meowcaller.Call { x = missedTestCall("X"); return x }
			mutes := watchMutesFn
			t.Cleanup(func() { watchMutesFn = mutes })
			watchMutesFn = func(c *meowcaller.Call, _ func(types.JID, bool)) {
				if c == x {
					waitingTestEnd(c, "remote hangup")
				}
			}
			begun := make(chan error, 1)
			go func() { begun <- begin(w) }()
			select {
			case err := <-begun:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("hangs")
			}
			w.wantOver(way)
		})
		t.Run(way+", while it is written down", func(t *testing.T) {
			w := newCallEndTest(t)
			var x *meowcaller.Call
			w.place = func() *meowcaller.Call { x = missedTestCall("X"); return x }
			var wg sync.WaitGroup
			w.SetHistory(startHook{w, func(id string) {
				if id == "X" {
					wg.Go(func() { waitingTestEnd(x, "remote hangup") })
					time.Sleep(2 * time.Millisecond)
				}
			}})
			if err := begin(w); err != nil {
				t.Fatal(err)
			}
			wg.Wait()
			w.wantOver(way)
		})
	}
}

// startHook is a History that says when a call is about to be written down.
type startHook struct {
	History
	onStart func(id string)
}

func (h startHook) CallStarted(id, peer, chatJID, direction, state string, startedAt int64, video bool) {
	h.onStart(id)
	h.History.CallStarted(id, peer, chatJID, direction, state, startedAt, video)
}

// Whoever waits can become the current call the moment they are in the queue.
// Two would listen for the end then, each in the place of the other.
func TestWaitingCallIsFollowedBeforeItWaits(t *testing.T) {
	over := callEndedFn
	t.Cleanup(func() { callEndedFn = over }) // after those of newWaitingTest
	w := newWaitingTest(t)
	a, b := missedTestCall("A"), missedTestCall("B")
	mu := missedTestField[sync.Mutex](b, "mu")
	looks := 0
	callIsVideoFn = func(c *meowcaller.Call) bool {
		if c == b {
			if looks++; looks == 2 { // for the queue; the first look was for the current call
				mu.Lock() // nobody can begin to listen now
			}
		}
		return false
	}
	callEndedFn = func(*meowcaller.Call) bool { return false } // without mu
	w.onIncoming(a)
	if err := w.Answer(""); err != nil {
		t.Fatal(err)
	}
	rung := make(chan struct{})
	go func() { defer close(rung); w.onIncoming(b) }()
	voipTestWait(t, "B to wait", func() bool {
		w.Manager.mu.Lock()
		defer w.Manager.mu.Unlock()
		return len(w.waiting) == 1
	})
	if *missedTestField[func(string)](b, "onEnd") == nil {
		t.Error("B waits, and nobody would hear of its end")
	}
	mu.Unlock()
	<-rung
}

// The same with the end of the call before in any moment of it.
func TestCallBeforeEndsAsAnotherBeginsToWait(t *testing.T) {
	for range 200 {
		w := newWaitingTest(t)
		a, b := w.ring("A"), missedTestCall("B")
		var wg sync.WaitGroup
		wg.Go(func() { waitingTestEnd(a, "remote hangup") })
		w.onIncoming(b)
		wg.Wait()
		w.wantCalls("B", "")
		waitingTestEnd(b, "remote hangup")
		w.wantCalls("", "")
		w.wantOneEnd("A", "B")
	}
}

// Another call begins after the library ended this one and before it said why.
// The user still hears that they missed it.
func TestMissedAlthoughAnotherCallBegan(t *testing.T) {
	w := newCallEndTest(t)
	w.place = func() *meowcaller.Call { return missedTestCall("P") }
	a := w.ring("A")
	listener := *missedTestField[func(string)](a, "onEnd")
	waitingTestOver(a)
	if err := callEndWays["we call"](w); err != nil {
		t.Fatal(err)
	}
	listener("remote hangup")
	w.want("missed", w.missedIDs(), []string{"A"})
	w.wantCalls("P", "")
	w.wantHistory(2, "end A missed remote hangup")
	if m := w.states.missed(); len(m) != 0 {
		t.Errorf("told twice: %+v", m)
	}
	if h, d := w.Hangup(""), w.did(); h != nil || !slices.Equal(d, []string{"hangup P"}) {
		t.Errorf("%v, %q", h, d)
	}
}

// One that was talked in, or that the phone took, was not missed.
func TestNotMissedAlthoughAnotherCallBegan(t *testing.T) {
	for _, how := range []string{"answered", "taken on the phone"} {
		t.Run(how, func(t *testing.T) {
			w := newCallEndTest(t)
			w.place = func() *meowcaller.Call { return missedTestCall("P") }
			var a *meowcaller.Call
			if how == "answered" {
				a = w.talk("A")
			} else {
				a = w.ring("A")
				w.onCallEvent(&events.CallTerminate{BasicCallMeta: missedTestMeta("A", groupTestAna, missedTestAt), Reason: EndAcceptedElsewhere})
			}
			listener := *missedTestField[func(string)](a, "onEnd")
			waitingTestOver(a)
			if err := callEndWays["we call"](w); err != nil {
				t.Fatal(err)
			}
			listener("remote hangup")
			w.want("missed", w.missedIDs(), nil)
			want := "end A ended remote hangup"
			if how != "answered" {
				want = "end A ended accepted_elsewhere"
			}
			w.wantHistory(2, want)
			voipTestWait(t, "the devices of the first call to be closed", func() bool { return len(w.seams.open(true)) <= 1 && len(w.seams.open(false)) <= 1 })
		})
	}
}

// The wait to be let in is over as JoinLink returns: one end, with its reason.
func TestCallByLinkEndsOnce(t *testing.T) {
	s := linkTestInstall(t)
	m, h, infos := linkTestManager(t)
	s.phase = meowcaller.CallPhaseWaitingRoom
	once := sync.Once{}
	m.SetOnChange(func(i Info) {
		if i.ID == "LINK1" {
			once.Do(func() { linkTestOver(groupTestCurrent(m), "waiting_room_denied") })
		}
	})
	if err := m.JoinLink(t.Context(), linkTestToken, false); err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * time.Millisecond)
	if got := h.ends(); !slices.Equal(got, []string{"waiting_room_denied"}) {
		t.Errorf("ends %q", got)
	}
	if len(infos()) != 0 || m.Info().State != "idle" {
		t.Errorf("%+v", m.Info())
	}
}

// The microphone and the speaker take a moment to open. If the call is over by
// then, they are closed at once, told or not.
func TestCallEndsWhileTheDevicesOpen(t *testing.T) {
	w := newWaitingTest(t)
	a := w.ring("A")
	mic := openMicFn
	openMicFn = func(id string) (meowcaller.AudioSource, error) {
		d, err := mic(id)
		waitingTestOver(a)
		return d, err
	}
	if err := w.Answer(""); err != nil {
		t.Fatal(err)
	}
	voipTestWait(t, "the microphone to be tried and closed", func() bool {
		mics, _ := w.seams.opened()
		return len(mics) == 1 && len(w.seams.open(true)) == 0
	})
	voipTestWait(t, "the speaker to stay closed", func() bool { return len(w.seams.open(false)) == 0 })
	waitingTestTell(a, "remote hangup")
	w.wantOneEnd("A")
}

// Whatever the user did to a call decides what the history says of it, not the
// word of whoever ends it first.
func TestOutcomeIsWhatTheUserDid(t *testing.T) {
	for name, tc := range map[string]struct {
		do   func(w *waitingTest, a *meowcaller.Call)
		want string
	}{
		"hangs up while it is answered": {func(w *waitingTest, a *meowcaller.Call) {
			answerFn = func(*meowcaller.Call) error { _ = w.Hangup(""); return errors.New("gone") }
			_ = w.Answer("")
		}, "ended hangup"},
		"the caller gives up while it is answered": {func(w *waitingTest, a *meowcaller.Call) {
			answerFn = func(*meowcaller.Call) error { waitingTestEnd(a, "remote hangup"); return errors.New("gone") }
			_ = w.Answer("")
		}, "ended remote hangup"},
		"the caller gives up as it is declined": {func(w *waitingTest, a *meowcaller.Call) {
			rejectFn = func(*meowcaller.Call) error { waitingTestEnd(a, "remote hangup"); return errors.New("gone") }
			_ = w.Reject("")
		}, "ended rejected"},
		"hangs up instead of declining": {func(w *waitingTest, a *meowcaller.Call) { _ = w.Hangup("") }, "ended hangup"},
		"cannot answer, and the caller gives up": {func(w *waitingTest, a *meowcaller.Call) {
			w.answerErr = errors.New("offline")
			_ = w.Answer("")
			waitingTestEnd(a, "remote hangup")
		}, "missed remote hangup"},
		"cannot decline, and the caller gives up": {func(w *waitingTest, a *meowcaller.Call) {
			rejectFn = func(*meowcaller.Call) error { return errors.New("offline") }
			_ = w.Reject("")
			waitingTestEnd(a, "remote hangup")
		}, "missed remote hangup"},
		"answers twice, the first time goes through": {func(w *waitingTest, a *meowcaller.Call) {
			answers := 0
			answerFn = func(*meowcaller.Call) error {
				if answers++; answers == 2 {
					return errors.New("already answered")
				}
				if w.Answer("") == nil {
					t.Error("answered twice")
				}
				waitingTestEnd(a, "remote hangup")
				return nil
			}
			_ = w.Answer("")
		}, "ended remote hangup"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWaitingTest(t)
			a := w.ring("A")
			tc.do(w, a)
			w.wantHistory(1, "end A "+tc.want)
			told, missed := len(w.states.missed())+len(w.missedIDs()), tc.want == "missed remote hangup"
			if missed != (told == 1) || told > 1 {
				t.Errorf("told %d times that it was missed", told)
			}
		})
	}
}
