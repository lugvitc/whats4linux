package voip

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	meowcaller "github.com/purpshell/meowcaller"
	"go.mau.fi/whatsmeow/types"
)

const (
	peopleTestDan = "100000000000004@lid"
	peopleTestPN  = "15550100@s.whatsapp.net"
)

// peopleTestSeams stands in for the library's half of running calls.
type peopleTestSeams struct {
	*groupTestSeams
	pmu    sync.Mutex
	quiet  bool // the call does not run yet
	added  []string
	rung   []string
	askErr func(jid string) error
	onAsk  func(jid string)
}

func peopleTestInstall(t *testing.T) *peopleTestSeams {
	t.Helper()
	s := &peopleTestSeams{groupTestSeams: groupTestInstall(t)}
	pActive, pAdd, pRing, pMax := callActiveFn, addPersonFn, ringPersonFn, askedMax
	t.Cleanup(func() { callActiveFn, addPersonFn, ringPersonFn, askedMax = pActive, pAdd, pRing, pMax })
	askedMax = time.Hour
	callActiveFn = func(*meowcaller.Call) bool {
		s.pmu.Lock()
		defer s.pmu.Unlock()
		return !s.quiet
	}
	ask := func(list *[]string) func(context.Context, *meowcaller.Call, string) error {
		return func(ctx context.Context, _ *meowcaller.Call, jid string) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if s.onAsk != nil {
				s.onAsk(jid)
			}
			if s.askErr != nil {
				if err := s.askErr(jid); err != nil {
					return err
				}
			}
			s.pmu.Lock()
			defer s.pmu.Unlock()
			*list = append(*list, jid)
			return nil
		}
	}
	addPersonFn, ringPersonFn = ask(&s.added), ask(&s.rung)
	return s
}

func (s *peopleTestSeams) asked() (added, rung []string) {
	s.pmu.Lock()
	defer s.pmu.Unlock()
	return slices.Clone(s.added), slices.Clone(s.rung)
}

// between is a running call between us and Ana.
func (s *peopleTestSeams) between(t *testing.T) (*Manager, *meowcaller.Call) {
	t.Helper()
	m, call := groupTestManager(), &meowcaller.Call{}
	if err := m.adopt(call, "incoming", groupTestAna); err != nil {
		t.Fatal(err)
	}
	voipTestEnd(t, m, call)
	if err := m.Answer(""); err != nil {
		t.Fatal(err)
	}
	return m, call
}

// among is a running group call.
func (s *peopleTestSeams) among(t *testing.T, who ...string) (*Manager, *meowcaller.Call) {
	t.Helper()
	m := groupTestManager()
	call := s.ring(t, m, who...)
	if err := m.Answer(""); err != nil {
		t.Fatal(err)
	}
	m.onGroupState(call, groupTestState(1, append([]string{groupTestMe, "connected"}, who...)...))
	return m, call
}

// peopleTestLog collects the log until the function it returns is called.
func peopleTestLog(t *testing.T) func() string {
	t.Helper()
	var out bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&out)
	t.Cleanup(func() { log.SetOutput(prev) })
	return func() string { log.SetOutput(prev); return out.String() }
}

func peopleTestWant(t *testing.T, m *Manager, want ...string) {
	t.Helper()
	if got := groupTestStates(m.Info().Group); !slices.Equal(got, want) {
		t.Fatalf("people %v, want %v", got, want)
	}
}

// Somebody added to a call between two rings, joins, and the call is one call
// all along: the sound, the camera and its row in the history stay.
func TestAddToACallBetweenTwo(t *testing.T) {
	s := peopleTestInstall(t)
	s.video, s.sending = true, true
	m := groupTestManager()
	h := &groupHistoryStub{}
	m.SetHistory(h)
	call := &meowcaller.Call{}
	if err := m.adopt(call, "incoming", groupTestAna); err != nil {
		t.Fatal(err)
	}
	voipTestEnd(t, m, call)
	if err := m.Answer(""); err != nil {
		t.Fatal(err)
	}
	voipTestWait(t, "the sound", func() bool { m.mu.Lock(); defer m.mu.Unlock(); return m.mic != nil && m.speaker != nil })
	m.mediaFlows(call)
	voipTestWait(t, "the camera", func() bool { n, _ := s.opens(); return n == 1 })
	s.camera(t, 0).push("first")
	voipTestWait(t, "its picture", func() bool { return m.Info().CameraOn })
	before := m.Info()

	if err := m.AddPeople(t.Context(), "", []string{groupTestBen, groupTestAna, groupTestMe}); err != nil {
		t.Fatal(err)
	}
	if added, rung := s.asked(); !slices.Equal(added, []string{groupTestBen}) || rung != nil {
		t.Fatalf("added %v, rung %v", added, rung)
	}
	if m.Info().Group != nil {
		t.Fatal("a group call before the server made it one")
	}
	m.onGroupState(call, groupTestState(1, groupTestMe, "connected", groupTestAna, "connected", groupTestBen, "invited"))
	peopleTestWant(t, m, groupTestAna+"=joined", groupTestBen+"=ringing")
	m.onGroupState(call, groupTestState(2, groupTestMe, "connected", groupTestAna, "connected", groupTestBen, "connected"))
	peopleTestWant(t, m, groupTestAna+"=joined", groupTestBen+"=joined")

	i := m.Info()
	if i.ID != before.ID || i.Peer != before.Peer || i.ChatJID != groupTestAna || !i.Video || !i.CameraOn || i.CameraError {
		t.Fatalf("%+v", i)
	}
	if mics, speakers := s.open(true), s.open(false); len(mics) != 1 || len(speakers) != 1 {
		t.Fatalf("%d microphones and %d speakers open", len(mics), len(speakers))
	}
	if n, _ := s.opens(); n != 1 {
		t.Fatalf("the camera opened %d times", n)
	}
	if got := h.started(); len(got) != 1 || got[0].chat != groupTestAna {
		t.Fatalf("history %+v", got)
	}
}

// WhatsApp can answer an invitation with a list of those it names, without a
// word on who is connected. The person we talk to stays in the call, and we do
// not leave it because it looks empty.
func TestPartialAnswerKeepsWhoWeTalkTo(t *testing.T) {
	for name, st := range map[string]meowcaller.GroupCallState{
		"everybody":        groupTestState(0, groupTestMe, "", groupTestAna, "", groupTestBen, ""),
		"only the new one": groupTestState(0, groupTestBen, ""),
		"an error":         {Participants: []meowcaller.GroupCallParticipant{{JID: groupTestParticipant(groupTestAna, "").JID, Error: 404}, groupTestParticipant(groupTestBen, "")}},
	} {
		t.Run(name, func(t *testing.T) {
			s := peopleTestInstall(t)
			groupAloneAfter = 20 * time.Millisecond
			m, call := s.between(t)
			if err := m.AddPeople(t.Context(), "", []string{groupTestBen}); err != nil {
				t.Fatal(err)
			}
			m.onGroupState(call, st)
			got := groupTestStates(m.Info().Group)
			slices.Sort(got)
			if !slices.Equal(got, []string{groupTestAna + "=joined", groupTestBen + "=ringing"}) {
				t.Fatalf("people %v", got)
			}
			time.Sleep(4 * groupAloneAfter)
			if s.hangups() != 0 {
				t.Fatal("hung up on Ana")
			}
			// From the first list that says who is connected on, that counts.
			m.onGroupState(call, groupTestState(1, groupTestMe, "connected", groupTestAna, "terminated", groupTestBen, "ringing"))
			peopleTestWant(t, m, groupTestAna+"=left", groupTestBen+"=ringing")
			voipTestWait(t, "the empty call to end", func() bool { return s.hangups() == 1 })
		})
	}
}

// The same in a call among several: nobody drops out of it because of an answer
// without states.
func TestPartialAnswerInAGroupCall(t *testing.T) {
	s := peopleTestInstall(t)
	m, call := s.among(t, groupTestAna, "connected", groupTestBen, "terminated")
	if err := m.AddPeople(t.Context(), "", []string{groupTestCem}); err != nil {
		t.Fatal(err)
	}
	peopleTestWant(t, m, groupTestAna+"=joined", groupTestBen+"=left", groupTestCem+"=ringing")
	m.onGroupState(call, groupTestState(0, groupTestMe, "", groupTestAna, "", groupTestBen, "terminated", groupTestCem, ""))
	peopleTestWant(t, m, groupTestAna+"=joined", groupTestBen+"=left", groupTestCem+"=ringing")
}

// Who we talk to is known by number, the list has them by LID with the number.
func TestPartialAnswerKnowsThePeerByNumber(t *testing.T) {
	s := peopleTestInstall(t)
	m, call := groupTestManager(), &meowcaller.Call{}
	if err := m.adopt(call, "outgoing", peopleTestPN); err != nil {
		t.Fatal(err)
	}
	voipTestEnd(t, m, call)
	m.startAudio(call, false)
	st := groupTestState(0, groupTestAna, "", groupTestBen, "")
	st.Participants[0].PN = types.NewJID("15550100", types.DefaultUserServer)
	m.onGroupState(call, st)
	peopleTestWant(t, m, groupTestAna+"=joined", groupTestBen+"=ringing")
	// Not named at all: they are in it all the same.
	if err := m.AddPeople(t.Context(), "", []string{groupTestCem}); err != nil {
		t.Fatal(err)
	}
	_ = s
	m.onGroupState(call, groupTestState(0, groupTestCem, ""))
	if got := groupTestStates(m.Info().Group); !slices.Contains(got, groupTestAna+"=joined") {
		t.Fatalf("people %v", got)
	}
}

// Before the peer picks up nobody is in the call, whatever the list leaves out.
func TestPartialAnswerWhileItRings(t *testing.T) {
	s := peopleTestInstall(t)
	s.quiet = true
	m, call := s.between(t)
	m.onGroupState(call, groupTestState(0, groupTestAna, "", groupTestBen, ""))
	peopleTestWant(t, m, groupTestAna+"=ringing", groupTestBen+"=ringing")
}

func TestAddPeopleInAGroupCall(t *testing.T) {
	s := peopleTestInstall(t)
	m, call := s.among(t, groupTestAna, "connected", groupTestBen, "terminated", groupTestCem, "ringing")
	var mu sync.Mutex
	var seen [][]string
	m.SetOnChange(func(i Info) { mu.Lock(); seen = append(seen, groupTestStates(i.Group)); mu.Unlock() })
	// Ana is in it and Cem rings already; Ben is on the list, Dan is not.
	if err := m.AddPeople(t.Context(), "", []string{groupTestAna, groupTestBen, groupTestCem, peopleTestDan, peopleTestDan}); err != nil {
		t.Fatal(err)
	}
	if added, rung := s.asked(); !slices.Equal(added, []string{peopleTestDan}) || !slices.Equal(rung, []string{groupTestBen}) {
		t.Fatalf("added %v, rung %v", added, rung)
	}
	want := []string{groupTestAna + "=joined", groupTestBen + "=ringing", groupTestCem + "=ringing", peopleTestDan + "=ringing"}
	peopleTestWant(t, m, want...)
	voipTestWait(t, "the listener", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return slices.ContainsFunc(seen, func(got []string) bool { return slices.Equal(got, want) })
	})
	// Dan is refused by his error alone; the call and the others go on.
	st := groupTestState(2, groupTestMe, "connected", groupTestAna, "connected", groupTestBen, "ringing", groupTestCem, "ringing", peopleTestDan, "")
	st.Participants[4].Error = 427
	m.onGroupState(call, st)
	peopleTestWant(t, m, groupTestAna+"=joined", groupTestBen+"=ringing", groupTestCem+"=ringing", peopleTestDan+"=left")
	if s.hangups() != 0 {
		t.Fatal("the call ended")
	}
	// Everybody who can be asked is in it or rings: nothing to do, no error.
	if err := m.AddPeople(t.Context(), "", []string{groupTestAna, groupTestBen}); err != nil {
		t.Fatal(err)
	}
	if added, rung := s.asked(); len(added) != 1 || len(rung) != 1 {
		t.Fatalf("added %v, rung %v", added, rung)
	}
}

func TestAddPeopleFailures(t *testing.T) {
	boom := errors.New("boom")
	s := peopleTestInstall(t)
	var none *Manager
	if err := none.AddPeople(t.Context(), "", []string{groupTestAna}); !errors.Is(err, ErrNoActiveCall) {
		t.Fatalf("no manager: %v", err)
	}
	if err := groupTestManager().AddPeople(t.Context(), "", []string{groupTestAna}); !errors.Is(err, ErrNoActiveCall) {
		t.Fatalf("no call: %v", err)
	}
	m, call := s.between(t)
	s.pmu.Lock()
	s.quiet = true
	s.pmu.Unlock()
	if err := m.AddPeople(t.Context(), "", []string{groupTestBen}); !errors.Is(err, ErrNoActiveCall) {
		t.Fatalf("not connected: %v", err)
	}
	s.pmu.Lock()
	s.quiet = false
	s.pmu.Unlock()

	if err := m.AddPeople(t.Context(), "", nil); !errors.Is(err, ErrTooFewPeople) {
		t.Fatalf("nobody: %v", err)
	}
	s.reach = func([]string) ([]string, error) { return nil, nil }
	if err := m.AddPeople(t.Context(), "", []string{groupTestBen}); !errors.Is(err, ErrTooFewPeople) {
		t.Fatalf("nobody reachable: %v", err)
	}
	s.reach = func([]string) ([]string, error) { return nil, boom }
	if err := m.AddPeople(t.Context(), "", []string{groupTestBen}); !errors.Is(err, boom) {
		t.Fatalf("lookup: %v", err)
	}
	s.reach = nil
	many := make([]string, MaxGroupPeople)
	for i := range many {
		many[i] = fmt.Sprintf("2000000000000%02d@lid", i)
	}
	if err := m.AddPeople(t.Context(), "", many); !errors.Is(err, ErrTooManyPeople) {
		t.Fatalf("one too many: %v", err)
	}
	if added, _ := s.asked(); added != nil {
		t.Fatalf("rang %v", added)
	}
	// One person fails: left out. All fail: an error, and nobody rings.
	s.askErr = func(jid string) error {
		if jid == groupTestBen {
			return boom
		}
		return nil
	}
	if err := m.AddPeople(t.Context(), "", []string{groupTestBen}); !errors.Is(err, boom) {
		t.Fatalf("refused: %v", err)
	}
	if err := m.AddPeople(t.Context(), "", []string{groupTestBen, groupTestCem}); err != nil {
		t.Fatalf("partly refused: %v", err)
	}
	m.onGroupState(call, groupTestState(1, groupTestMe, "connected", groupTestAna, "connected"))
	peopleTestWant(t, m, groupTestAna+"=joined", groupTestCem+"=ringing")
	s.askErr = nil
	// Room for the last one.
	if err := m.AddPeople(t.Context(), "", many[:MaxGroupPeople-2]); err != nil {
		t.Fatalf("a full call: %v", err)
	}
	if err := m.AddPeople(t.Context(), "", many[MaxGroupPeople-2:]); !errors.Is(err, ErrTooManyPeople) {
		t.Fatalf("an overfull call: %v", err)
	}
}

// The call can be over, or another one, by the time the people are looked up,
// or while they are asked one by one.
func TestAddPeopleWhenTheCallEnds(t *testing.T) {
	s := peopleTestInstall(t)
	m, call := s.between(t)
	s.reach = func(all []string) ([]string, error) { m.endCall(call); return all, nil }
	if err := m.AddPeople(t.Context(), "", []string{groupTestBen}); !errors.Is(err, ErrNoActiveCall) {
		t.Fatalf("after the lookup: %v", err)
	}
	s.reach = nil
	m, call = s.between(t)
	s.onAsk = func(string) { m.endCall(call) }
	if err := m.AddPeople(t.Context(), "", []string{groupTestBen, groupTestCem}); err != nil {
		t.Fatalf("after the first: %v", err)
	}
	if added, _ := s.asked(); !slices.Equal(added, []string{groupTestBen}) {
		t.Fatalf("added %v", added)
	}
	if len(m.asked) != 0 {
		t.Fatal("somebody rings without a call")
	}
	s.onAsk = nil
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	m, _ = s.between(t)
	if err := m.AddPeople(ctx, "", []string{groupTestBen}); !errors.Is(err, context.Canceled) {
		t.Fatalf("called off: %v", err)
	}
}

// Asked twice at the same time, somebody rings once.
func TestAddPeopleTwice(t *testing.T) {
	s := peopleTestInstall(t)
	m, _ := s.among(t, groupTestAna, "connected")
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if err := m.AddPeople(context.Background(), "", []string{groupTestBen, groupTestCem}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if added, _ := s.asked(); len(added) != 2 {
		t.Fatalf("added %v", added)
	}
}

func TestRingAgain(t *testing.T) {
	s := peopleTestInstall(t)
	m, call := s.among(t, groupTestAna, "connected", groupTestBen, "timedout", groupTestCem, "ringing")
	if err := m.RingAgain(t.Context(), "", groupTestBen); err != nil {
		t.Fatal(err)
	}
	if _, rung := s.asked(); !slices.Equal(rung, []string{groupTestBen}) {
		t.Fatalf("rung %v", rung)
	}
	peopleTestWant(t, m, groupTestAna+"=joined", groupTestBen+"=ringing", groupTestCem+"=ringing")
	// An update about somebody else still has the old word on Ben.
	m.onGroupState(call, groupTestState(2, groupTestMe, "connected", groupTestAna, "connected", groupTestBen, "timedout", groupTestCem, "connected"))
	peopleTestWant(t, m, groupTestAna+"=joined", groupTestBen+"=ringing", groupTestCem+"=joined")
	m.onGroupState(call, groupTestState(3, groupTestMe, "connected", groupTestAna, "connected", groupTestBen, "ringing", groupTestCem, "connected"))
	peopleTestWant(t, m, groupTestAna+"=joined", groupTestBen+"=ringing", groupTestCem+"=joined")
	// The same word as before, but now it is about our ringing.
	m.onGroupState(call, groupTestState(4, groupTestMe, "connected", groupTestAna, "connected", groupTestBen, "timedout", groupTestCem, "connected"))
	peopleTestWant(t, m, groupTestAna+"=joined", groupTestBen+"=left", groupTestCem+"=joined")
	// Once more, and they pick up.
	if err := m.RingAgain(t.Context(), "", groupTestBen); err != nil {
		t.Fatal(err)
	}
	m.onGroupState(call, groupTestState(5, groupTestMe, "connected", groupTestAna, "connected", groupTestBen, "connected", groupTestCem, "connected"))
	peopleTestWant(t, m, groupTestAna+"=joined", groupTestBen+"=joined", groupTestCem+"=joined")
	// Who is in it does not ring.
	if err := m.RingAgain(t.Context(), "", groupTestBen); err != nil {
		t.Fatal(err)
	}
	if _, rung := s.asked(); len(rung) != 2 || len(m.asked) != 0 {
		t.Fatalf("rung %v, %d asked", rung, len(m.asked))
	}
	// They decline: another word than before.
	m.onGroupState(call, groupTestState(6, groupTestMe, "connected", groupTestAna, "connected", groupTestBen, "timedout"))
	if err := m.RingAgain(t.Context(), "", groupTestBen); err != nil {
		t.Fatal(err)
	}
	m.onGroupState(call, groupTestState(7, groupTestMe, "connected", groupTestAna, "connected", groupTestBen, "rejected"))
	peopleTestWant(t, m, groupTestAna+"=joined", groupTestBen+"=left")
}

func TestRingAgainFailures(t *testing.T) {
	s := peopleTestInstall(t)
	if err := groupTestManager().RingAgain(t.Context(), "", groupTestBen); !errors.Is(err, ErrNoActiveCall) {
		t.Fatalf("no call: %v", err)
	}
	m, _ := s.between(t)
	if err := m.RingAgain(t.Context(), "", groupTestAna); !errors.Is(err, ErrNoPerson) {
		t.Fatalf("a call between two: %v", err)
	}
	m.endCall(m.call)
	m, _ = s.among(t, groupTestAna, "connected", groupTestBen, "timedout")
	for _, id := range []string{groupTestCem, "", "rubbish"} {
		if err := m.RingAgain(t.Context(), "", id); !errors.Is(err, ErrNoPerson) {
			t.Fatalf("%q: %v", id, err)
		}
	}
	boom := errors.New("boom")
	s.askErr = func(string) error { return boom }
	if err := m.RingAgain(t.Context(), "", groupTestBen); !errors.Is(err, boom) {
		t.Fatalf("refused: %v", err)
	}
	peopleTestWant(t, m, groupTestAna+"=joined", groupTestBen+"=left")
}

// Nobody says how it went: after a while they count as absent again, and stay
// so until the server has news.
func TestRingAgainGivesUp(t *testing.T) {
	s := peopleTestInstall(t)
	askedMax = 30 * time.Millisecond
	m, call := s.among(t, groupTestAna, "connected", groupTestBen, "timedout")
	if err := m.AddPeople(t.Context(), "", []string{groupTestBen, groupTestCem, peopleTestDan}); err != nil {
		t.Fatal(err)
	}
	// Cem rings as far as the server says, and it never says more. Dan it does
	// not name at all.
	same := groupTestState(2, groupTestMe, "connected", groupTestAna, "connected", groupTestBen, "timedout", groupTestCem, "ringing")
	m.onGroupState(call, same)
	peopleTestWant(t, m, groupTestAna+"=joined", groupTestBen+"=ringing", groupTestCem+"=ringing", peopleTestDan+"=ringing")
	voipTestWait(t, "the ringing to be given up", func() bool {
		return slices.Equal(groupTestStates(m.Info().Group), []string{groupTestAna + "=joined", groupTestBen + "=left", groupTestCem + "=left"})
	})
	m.onGroupState(call, same)
	peopleTestWant(t, m, groupTestAna+"=joined", groupTestBen+"=left", groupTestCem+"=left")
	m.onGroupState(call, groupTestState(3, groupTestMe, "connected", groupTestAna, "connected", groupTestBen, "ringing", groupTestCem, "connected"))
	peopleTestWant(t, m, groupTestAna+"=joined", groupTestBen+"=ringing", groupTestCem+"=joined")
}

// The timers of an ended call do nothing to the next one.
func TestAskedPeopleEndWithTheCall(t *testing.T) {
	s := peopleTestInstall(t)
	askedMax = 20 * time.Millisecond
	m, call := s.among(t, groupTestAna, "connected", groupTestBen, "timedout")
	if err := m.RingAgain(t.Context(), "", groupTestBen); err != nil {
		t.Fatal(err)
	}
	a := m.asked[0]
	m.endCall(call)
	m, _ = s.among(t, groupTestAna, "connected", groupTestBen, "ringing")
	m.giveUp(call, a) // too late to be stopped
	time.Sleep(3 * askedMax)
	peopleTestWant(t, m, groupTestAna+"=joined", groupTestBen+"=ringing")
}

// Nobody rings in a voice chat, except those we ring from within it.
func TestAddToAVoiceChat(t *testing.T) {
	s := peopleTestInstall(t)
	m := groupTestManager()
	if err := m.PlaceVoiceChat(t.Context(), groupTestJID, []string{groupTestAna, groupTestBen, groupTestCem}); err != nil {
		t.Fatal(err)
	}
	call := m.call
	voipTestEnd(t, m, call)
	all := groupTestState(1, groupTestMe, "connected", groupTestAna, "connected", groupTestBen, "invited", groupTestCem, "invited")
	m.onGroupState(call, all)
	peopleTestWant(t, m, groupTestAna+"=joined", groupTestBen+"=left", groupTestCem+"=left")
	if err := m.AddPeople(t.Context(), "", []string{groupTestBen, peopleTestDan}); err != nil {
		t.Fatal(err)
	}
	if added, rung := s.asked(); !slices.Equal(added, []string{peopleTestDan}) || !slices.Equal(rung, []string{groupTestBen}) {
		t.Fatalf("added %v, rung %v", added, rung)
	}
	m.onGroupState(call, all)
	peopleTestWant(t, m, groupTestAna+"=joined", groupTestBen+"=ringing", groupTestCem+"=left", peopleTestDan+"=ringing")
	if g := m.Info().Group; !g.VoiceChat || !g.Open {
		t.Fatalf("%+v", g)
	}
}

// Ringing somebody from an empty call gives them the time to pick up.
func TestRingAgainKeepsAnEmptyCall(t *testing.T) {
	s := peopleTestInstall(t)
	m, call := s.among(t, groupTestAna, "connected", groupTestBen, "timedout")
	m.onGroupState(call, groupTestState(2, groupTestMe, "connected", groupTestAna, "terminated", groupTestBen, "timedout"))
	m.mu.Lock()
	old := m.group.alone
	m.mu.Unlock()
	if old == nil {
		t.Fatal("an empty call is not timed")
	}
	if err := m.RingAgain(t.Context(), "", groupTestBen); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.group.alone == nil || m.group.alone == old {
		t.Fatal("the time was not started anew")
	}
}

// What the server says of single people is logged by its code only.
func TestPersonErrorsAreLogged(t *testing.T) {
	s := peopleTestInstall(t)
	m, call := s.among(t, groupTestAna, "connected")
	logs := peopleTestLog(t)
	st := groupTestState(2, groupTestMe, "connected", groupTestAna, "connected", groupTestBen, "")
	st.Participants[2].Error = 427
	m.onGroupState(call, st)
	m.onGroupState(call, st)
	out := logs()
	if strings.Count(out, "(427)") != 1 {
		t.Fatalf("log: %q", out)
	}
	if strings.Contains(out, "10000000") {
		t.Fatalf("a JID in the log: %q", out)
	}
}

func TestPeopleRace(t *testing.T) {
	s := peopleTestInstall(t)
	askedMax = time.Microsecond
	m, call := s.among(t, groupTestAna, "connected", groupTestBen, "timedout")
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Go(func() {
			for j := range 50 {
				_ = m.RingAgain(context.Background(), "", groupTestBen)
				_ = m.AddPeople(context.Background(), "", []string{groupTestCem, peopleTestDan})
				m.onGroupState(call, groupTestState(uint32(i*j), groupTestMe, "connected", groupTestAna, "connected", groupTestBen, "ringing"))
				_ = m.Info()
			}
		})
	}
	wg.Go(func() { time.Sleep(time.Millisecond); m.endCall(call) })
	wg.Wait()
	if len(m.asked) != 0 || m.Info().Group != nil {
		t.Fatal("people without a call")
	}
}
