package voip

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	meowcaller "github.com/purpshell/meowcaller"
	"go.mau.fi/whatsmeow/types"
)

func gestureTestJID(s string) types.JID {
	j, err := types.ParseJID(s)
	if err != nil {
		panic(err)
	}
	return j
}

// gestureTestLog collects what the listener hears.
type gestureTestLog struct {
	mu   sync.Mutex
	seen []Reaction
}

func (l *gestureTestLog) add(r Reaction) { l.mu.Lock(); l.seen = append(l.seen, r); l.mu.Unlock() }
func (l *gestureTestLog) all() []Reaction {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.seen)
}

// gestureTestSettle waits until every reaction was handed on.
func gestureTestSettle(t *testing.T, m *Manager) {
	t.Helper()
	voipTestWait(t, "the reactions", func() bool { m.mu.Lock(); defer m.mu.Unlock(); return !m.gestures.telling })
}

func TestReactionsAreHeard(t *testing.T) {
	s := peopleTestInstall(t)
	m, call := s.among(t, groupTestAna, "connected", groupTestBen, "connected")
	st := groupTestState(2, groupTestMe, "connected", groupTestAna, "connected")
	st.Participants[1].PN = gestureTestJID(peopleTestPN)
	m.onGroupState(call, st)
	var got gestureTestLog
	m.SetOnReaction(got.add)
	ana := gestureTestJID(groupTestAna)
	ana.Device = 3
	m.onReaction(call, meowcaller.CallReaction{Emoji: "👍", Sender: ana})
	gestureTestSettle(t, m)
	m.gestures.last = nil
	m.onReaction(call, meowcaller.CallReaction{Emoji: "❤️", Sender: gestureTestJID(peopleTestPN)})
	gestureTestSettle(t, m)
	want := []Reaction{{CallID: call.ID(), Person: groupTestAna, Emoji: "👍"}, {CallID: call.ID(), Person: groupTestAna, Emoji: "❤️"}}
	if !slices.Equal(got.all(), want) {
		t.Fatalf("%+v, want %+v", got.all(), want)
	}
	// Taken back, ours, of another call, and no emoji at all.
	m.gestures.last = nil
	m.onReaction(call, meowcaller.CallReaction{Sender: ana, Removed: true})
	m.onReaction(call, meowcaller.CallReaction{Emoji: "👍", Sender: ana, Removed: true})
	m.onReaction(call, meowcaller.CallReaction{Emoji: "👍", Sender: gestureTestJID(groupTestMe)})
	m.onReaction(&meowcaller.Call{}, meowcaller.CallReaction{Emoji: "👍", Sender: ana})
	for _, bad := range []string{"", "hi", "👍 call me", strings.Repeat("👍", 40), "\u202e👍", "\x00", "👍\n", "\xff"} {
		m.onReaction(call, meowcaller.CallReaction{Emoji: bad, Sender: ana})
	}
	gestureTestSettle(t, m)
	if len(got.all()) != 2 {
		t.Fatalf("%+v", got.all()[2:])
	}
	m.SetOnReaction(nil)
	m.onReaction(call, meowcaller.CallReaction{Emoji: "👍", Sender: ana})
	var none *Manager
	none.SetOnReaction(got.add)
}

// In a call between two there is only one who can have sent it.
func TestReactionBetweenTwo(t *testing.T) {
	s := peopleTestInstall(t)
	m, call := s.between(t)
	var got gestureTestLog
	m.SetOnReaction(got.add)
	m.onReaction(call, meowcaller.CallReaction{Emoji: "🙏", Sender: gestureTestJID(groupTestAna)})
	gestureTestSettle(t, m)
	if want := []Reaction{{CallID: call.ID(), Emoji: "🙏"}}; !slices.Equal(got.all(), want) {
		t.Fatalf("%+v", got.all())
	}
}

func TestIsEmoji(t *testing.T) {
	for _, s := range []string{"👍", "👍🏽", "❤️", "❤", "👨‍👩‍👧‍👦", "🇩🇪", "🏴󠁧󠁢󠁥󠁮󠁧󠁿", "1️⃣", "#️⃣", "ℹ️", "🫡", "™️"} {
		if !isEmoji(s) {
			t.Errorf("%q is no emoji", s)
		}
	}
	for _, s := range []string{"", "a", "1", "12", "#", "ä", "字", "👍a", " ", "👍 ", "\u200d", "\ufe0f", "\u202e", "\ufffd", "\xf0\x9f", strings.Repeat("🙏", 20)} {
		if isEmoji(s) {
			t.Errorf("%q is an emoji", s)
		}
	}
}

// Whoever floods the call with reactions is heard now and then, and does not
// keep the others from being heard.
func TestReactionFlood(t *testing.T) {
	s := peopleTestInstall(t)
	m, call := s.among(t, groupTestAna, "connected", groupTestBen, "connected")
	var got gestureTestLog
	m.SetOnReaction(got.add)
	for range 5000 {
		m.onReaction(call, meowcaller.CallReaction{Emoji: "👍", Sender: gestureTestJID(groupTestAna)})
	}
	m.onReaction(call, meowcaller.CallReaction{Emoji: "🙏", Sender: gestureTestJID(groupTestBen)})
	gestureTestSettle(t, m)
	all := got.all()
	if len(all) > 40 {
		t.Fatalf("%d reactions got through", len(all))
	}
	if !slices.ContainsFunc(all, func(r Reaction) bool { return r.Person == groupTestBen }) {
		t.Fatal("Ben was not heard")
	}
}

// A listener that takes its time never holds up the call's media, and what
// piles up meanwhile is bounded.
func TestSlowReactionListener(t *testing.T) {
	s := peopleTestInstall(t)
	m, call := s.among(t, groupTestAna, "connected")
	gate := make(chan struct{})
	var got gestureTestLog
	m.SetOnReaction(func(r Reaction) { <-gate; got.add(r) })
	for range 200 {
		m.gestures.last = nil
		m.onReaction(call, meowcaller.CallReaction{Emoji: "👍", Sender: gestureTestJID(groupTestAna)})
	}
	close(gate)
	gestureTestSettle(t, m)
	if n := len(got.all()); n == 0 || n > reactionBacklog+1 {
		t.Fatalf("%d reactions", n)
	}
}

func TestSendReaction(t *testing.T) {
	s := peopleTestInstall(t)
	m, call := s.among(t, groupTestAna, "connected")
	var sent []string
	var fail error
	prev := reactFn
	t.Cleanup(func() { reactFn = prev })
	reactFn = func(c *meowcaller.Call, emoji string) error {
		if c != call {
			t.Error("another call")
		}
		sent = append(sent, emoji)
		return fail
	}
	if err := m.SendReaction("", "👍"); err != nil || !slices.Equal(sent, []string{"👍"}) {
		t.Fatalf("%v, sent %v", err, sent)
	}
	for _, bad := range []string{"", "hello", strings.Repeat("🙏", 40)} {
		if err := m.SendReaction("", bad); !errors.Is(err, ErrNoEmoji) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	fail = errors.New("boom")
	if err := m.SendReaction("", "👍"); !errors.Is(err, fail) {
		t.Fatal(err)
	}
	m.endCall(call)
	if err := m.SendReaction("", "👍"); !errors.Is(err, ErrNoActiveCall) || len(sent) != 2 {
		t.Fatalf("after the end: %v", err)
	}
}

func TestRaiseHand(t *testing.T) {
	s := peopleTestInstall(t)
	m, call := s.among(t, groupTestAna, "connected")
	var sent []bool
	var fail error
	prev := raiseHandFn
	t.Cleanup(func() { raiseHandFn = prev })
	raiseHandFn = func(c *meowcaller.Call, raised bool) error {
		if fail != nil {
			return fail
		}
		sent = append(sent, raised)
		m.onHand(c, meowcaller.HandRaiseState{Participant: gestureTestJID(groupTestMe), Raised: raised}) // as the library does
		return nil
	}
	if m.Info().HandRaised {
		t.Fatal("raised from the start")
	}
	var mu sync.Mutex
	var seen []bool
	m.SetOnChange(func(i Info) { // the sound that starts meanwhile is reported too
		mu.Lock()
		defer mu.Unlock()
		if len(seen) == 0 && i.HandRaised || len(seen) > 0 && seen[len(seen)-1] != i.HandRaised {
			seen = append(seen, i.HandRaised)
		}
	})
	if err := m.RaiseHand("", true); err != nil || !m.Info().HandRaised {
		t.Fatalf("%v, %+v", err, m.Info())
	}
	fail = errors.New("boom")
	if err := m.RaiseHand("", false); !errors.Is(err, fail) || !m.Info().HandRaised {
		t.Fatalf("%v, %+v", err, m.Info())
	}
	fail = nil
	if err := m.RaiseHand("", false); err != nil || m.Info().HandRaised {
		t.Fatalf("%v, %+v", err, m.Info())
	}
	heard := func() bool { mu.Lock(); defer mu.Unlock(); return slices.Equal(seen, []bool{true, false}) }
	voipTestWait(t, "the listener", heard)
	if !slices.Equal(sent, []bool{true, false}) {
		t.Fatalf("sent %v", sent)
	}
	if err := m.RaiseHand("", true); err != nil {
		t.Fatal(err)
	}
	m.endCall(call)
	if err := m.RaiseHand("", false); !errors.Is(err, ErrNoActiveCall) {
		t.Fatal(err)
	}
	// It does not stay up in the next call.
	m, _ = s.among(t, groupTestAna, "connected")
	if m.Info().HandRaised {
		t.Fatal("raised in the next call")
	}
}

// The call ends while the server is told.
func TestRaiseHandAsTheCallEnds(t *testing.T) {
	s := peopleTestInstall(t)
	m, call := s.among(t, groupTestAna, "connected")
	prev := raiseHandFn
	t.Cleanup(func() { raiseHandFn = prev })
	raiseHandFn = func(*meowcaller.Call, bool) error { m.endCall(call); return nil }
	if err := m.RaiseHand("", true); !errors.Is(err, ErrNoActiveCall) || m.Info().HandRaised {
		t.Fatalf("%v, %+v", err, m.Info())
	}
}

func TestOthersHands(t *testing.T) {
	s := peopleTestInstall(t)
	m, call := s.among(t, groupTestAna, "connected", groupTestBen, "connected", groupTestCem, "timedout")
	hands := func() []string {
		var up []string
		for _, p := range m.Info().Group.People {
			if p.HandRaised {
				up = append(up, p.JID)
			}
		}
		return up
	}
	ben := gestureTestJID(groupTestBen)
	m.onHand(call, meowcaller.HandRaiseState{Participant: ben, Raised: true})
	if got := hands(); !slices.Equal(got, []string{groupTestBen}) {
		t.Fatalf("hands of %v", got)
	}
	// Who is not in the call has no hand up; strangers and other calls do not
	// count.
	m.onHand(call, meowcaller.HandRaiseState{Participant: gestureTestJID(groupTestCem), Raised: true})
	m.onHand(call, meowcaller.HandRaiseState{Participant: gestureTestJID(peopleTestDan), Raised: true})
	m.onHand(&meowcaller.Call{}, meowcaller.HandRaiseState{Participant: gestureTestJID(groupTestAna), Raised: true})
	if got := hands(); !slices.Equal(got, []string{groupTestBen}) {
		t.Fatalf("hands of %v", got)
	}
	// The library's next list has it.
	st := groupTestState(2, groupTestMe, "connected", groupTestAna, "connected", groupTestBen, "connected")
	st.Participants[1].HandRaised = true
	m.onGroupState(call, st)
	if got := hands(); !slices.Equal(got, []string{groupTestAna}) {
		t.Fatalf("hands of %v", got)
	}
	if !st.Participants[1].HandRaised || st.Participants[2].HandRaised {
		t.Fatal("the library's list was changed")
	}
	m.onHand(call, meowcaller.HandRaiseState{Participant: gestureTestJID(groupTestAna)})
	if got := hands(); got != nil {
		t.Fatalf("hands of %v", got)
	}
	if !st.Participants[1].HandRaised {
		t.Fatal("the library's list was changed")
	}
}

// Nobody has a hand to raise in a call between two.
func TestHandBetweenTwo(t *testing.T) {
	s := peopleTestInstall(t)
	m, call := s.between(t)
	m.onHand(call, meowcaller.HandRaiseState{Participant: gestureTestJID(groupTestAna), Raised: true})
	if i := m.Info(); i.Group != nil || i.HandRaised {
		t.Fatalf("%+v", i)
	}
}

func TestGesturesRace(t *testing.T) {
	s := peopleTestInstall(t)
	m, call := s.among(t, groupTestAna, "connected")
	pr, ph := reactFn, raiseHandFn
	t.Cleanup(func() { reactFn, raiseHandFn = pr, ph })
	reactFn = func(*meowcaller.Call, string) error { return nil }
	raiseHandFn = func(*meowcaller.Call, bool) error { return nil }
	var got gestureTestLog
	m.SetOnReaction(got.add)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for i := range 100 {
				m.onReaction(call, meowcaller.CallReaction{Emoji: "👍", Sender: gestureTestJID(groupTestAna)})
				m.onHand(call, meowcaller.HandRaiseState{Participant: gestureTestJID(groupTestAna), Raised: i%2 == 0})
				_ = m.SendReaction("", "🙏")
				_ = m.RaiseHand("", i%2 == 0)
				_ = m.Info()
			}
		})
	}
	time.Sleep(time.Millisecond)
	m.endCall(call)
	wg.Wait()
	gestureTestSettle(t, m)
	if m.Info().HandRaised {
		t.Fatal("a hand without a call")
	}
}
