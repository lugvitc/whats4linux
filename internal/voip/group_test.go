package voip

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"
	"unsafe"

	meowcaller "github.com/purpshell/meowcaller"
	"go.mau.fi/whatsmeow"
	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

const (
	groupTestJID = "120363000000000001@g.us"
	groupTestAna = "100000000000001@lid"
	groupTestBen = "100000000000002@lid"
	groupTestCem = "100000000000003@lid"
	groupTestMe  = "100000000000009@lid"
)

func groupTestParticipant(jid, state string) meowcaller.GroupCallParticipant {
	j, err := types.ParseJID(jid)
	if err != nil {
		panic(err)
	}
	return meowcaller.GroupCallParticipant{JID: j, State: state}
}

// groupTestState is what the server says about a call: jid, state, jid, ...
func groupTestState(tx uint32, who ...string) meowcaller.GroupCallState {
	st := meowcaller.GroupCallState{TransactionID: tx}
	for i := 0; i < len(who); i += 2 {
		st.Participants = append(st.Participants, groupTestParticipant(who[i], who[i+1]))
	}
	return st
}

// groupTestSeams stands in for the library's group calls.
type groupTestSeams struct {
	*voipTestSeams
	mu        sync.Mutex
	states    map[*meowcaller.Call]meowcaller.GroupCallState
	hungUp    []*meowcaller.Call
	rejected  int
	placed    [][]string
	placedFor []meowcaller.GroupCallOptions
	placeErr  error
	reach     func([]string) ([]string, error)
}

func groupTestInstall(t *testing.T) *groupTestSeams {
	t.Helper()
	s := &groupTestSeams{voipTestSeams: voipTestInstall(t), states: map[*meowcaller.Call]meowcaller.GroupCallState{}}
	pState, pReject, pPlace, pReach := callGroupStateFn, rejectFn, placeGroupFn, reachableFn
	pAlone, pNotice, pQuiet, pRing := groupAloneAfter, noticeDelay, personQuiet, groupRingMax
	t.Cleanup(func() {
		callGroupStateFn, rejectFn, placeGroupFn, reachableFn = pState, pReject, pPlace, pReach
		groupAloneAfter, noticeDelay, personQuiet, groupRingMax = pAlone, pNotice, pQuiet, pRing
	})
	groupAloneAfter = time.Hour
	callGroupStateFn = func(c *meowcaller.Call) (meowcaller.GroupCallState, bool) {
		s.mu.Lock()
		defer s.mu.Unlock()
		st, ok := s.states[c]
		return st, ok
	}
	rejectFn = func(*meowcaller.Call) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.rejected++
		return nil
	}
	hangupFn = func(c *meowcaller.Call) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.hungUp = append(s.hungUp, c)
		return nil
	}
	reachableFn = func(_ context.Context, _ *whatsmeow.Client, members []string) ([]string, error) {
		if s.reach != nil {
			return s.reach(members)
		}
		return members, nil
	}
	placeGroupFn = func(_ context.Context, _ *meowcaller.Client, targets []string, opts meowcaller.GroupCallOptions) (*meowcaller.Call, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.placed = append(s.placed, targets)
		s.placedFor = append(s.placedFor, opts)
		if s.placeErr != nil {
			return nil, s.placeErr
		}
		call := &meowcaller.Call{}
		var who []string
		for _, j := range targets {
			who = append(who, j, "outgoing")
		}
		s.states[call] = groupTestState(0, who...)
		return call, nil
	}
	return s
}

func (s *groupTestSeams) hangups() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.hungUp)
}

// ring makes a group call ring at m.
func (s *groupTestSeams) ring(t *testing.T, m *Manager, who ...string) *meowcaller.Call {
	t.Helper()
	call := &meowcaller.Call{}
	s.mu.Lock()
	s.states[call] = groupTestState(1, who...)
	s.mu.Unlock()
	m.onIncoming(call)
	voipTestEnd(t, m, call)
	return call
}

func groupTestManager() *Manager {
	me := types.NewJID("100000000000009", types.HiddenUserServer)
	return &Manager{client: &meowcaller.Client{}, self: func() []types.JID { return []types.JID{me} }}
}

func groupTestCurrent(m *Manager) *meowcaller.Call {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.call
}

func groupTestStates(g *Group) []string {
	if g == nil {
		return nil
	}
	var out []string
	for _, p := range g.People {
		out = append(out, p.JID+"="+p.State)
	}
	return out
}

// A group call rings like any other call and shows who is in it. Our own
// account is not one of the people.
func TestGroupCallRings(t *testing.T) {
	s := groupTestInstall(t)
	m := groupTestManager()
	h := &groupHistoryStub{}
	m.SetHistory(h)
	m.noteOffer(groupTestOffer("", groupTestAna, groupTestJID, false))
	s.ring(t, m, groupTestAna, "connected", groupTestBen, "connected", groupTestCem, "receipt", groupTestMe, "receipt")
	i := m.Info()
	if i.Group == nil || i.Group.JID != groupTestJID || i.ChatJID != groupTestJID || i.Direction != "incoming" {
		t.Fatalf("%+v, group %+v", i, i.Group)
	}
	want := []string{groupTestAna + "=joined", groupTestBen + "=joined", groupTestCem + "=ringing"}
	if got := groupTestStates(i.Group); !slices.Equal(got, want) {
		t.Fatalf("people %v, want %v", got, want)
	}
	if got := h.started(); len(got) != 1 || got[0].chat != groupTestJID || got[0].direction != "incoming" {
		t.Fatalf("history %+v", got)
	}
	if err := m.Answer(""); err != nil || s.answers != 1 {
		t.Fatalf("answer: %v, %d", err, s.answers)
	}
}

// A call among hand-picked people belongs to no group: it is filed under the
// person who called.
func TestGroupCallWithoutAGroup(t *testing.T) {
	s := groupTestInstall(t)
	m := groupTestManager()
	s.ring(t, m, groupTestAna, "connected", groupTestMe, "receipt")
	i := m.Info()
	if i.Group == nil || i.Group.JID != "" || i.ChatJID != i.Peer {
		t.Fatalf("%+v, group %+v", i, i.Group)
	}
}

func TestPersonStates(t *testing.T) {
	for raw, want := range map[string]string{
		"connected": PersonJoined, "outgoing": PersonRinging, "selected": PersonRinging, "invited": PersonRinging,
		"receipt": PersonRinging, "ringing": PersonRinging, "preaccept": PersonRinging, "": PersonRinging,
		"rejected": PersonLeft, "terminated": PersonLeft, "timedout": PersonLeft, "left": PersonLeft, "disconnected": PersonLeft,
		"something_new": PersonLeft,
	} {
		if got := personState(raw); got != want {
			t.Errorf("%q: %q, want %q", raw, got, want)
		}
	}
}

func TestPlaceGroup(t *testing.T) {
	s := groupTestInstall(t)
	m := groupTestManager()
	h := &groupHistoryStub{}
	m.SetHistory(h)
	if err := m.PlaceGroup(t.Context(), groupTestJID, []string{groupTestAna, groupTestBen}, false, true); err != nil {
		t.Fatal(err)
	}
	voipTestEnd(t, m, m.call)
	i := m.Info()
	if i.Group == nil || i.Group.JID != groupTestJID || i.ChatJID != groupTestJID || i.Peer != groupTestJID || i.Direction != "outgoing" || i.Video {
		t.Fatalf("%+v, group %+v", i, i.Group)
	}
	if got := groupTestStates(i.Group); !slices.Equal(got, []string{groupTestAna + "=ringing", groupTestBen + "=ringing"}) {
		t.Fatalf("people %v", got)
	}
	if len(s.placedFor) != 1 || s.placedFor[0].GroupJID != groupTestJID || s.placedFor[0].Video {
		t.Fatalf("placed %+v", s.placedFor)
	}
	if got := h.started(); len(got) != 1 || got[0].chat != groupTestJID || got[0].peer != groupTestJID || got[0].direction != "outgoing" {
		t.Fatalf("history %+v", got)
	}
	voipTestWait(t, "the microphone", func() bool { mics, _ := s.opened(); return len(mics) == 1 })
	// One call at a time.
	if err := m.PlaceGroup(t.Context(), groupTestJID, []string{groupTestAna, groupTestBen}, false, true); err == nil || len(s.placed) != 1 {
		t.Fatalf("second call: %v, placed %d", err, len(s.placed))
	}
}

// WhatsApp refuses a call that is tied to a large group. An untied one is the
// group's here all the same.
func TestPlaceGroupUntied(t *testing.T) {
	s := groupTestInstall(t)
	m := groupTestManager()
	h := &groupHistoryStub{}
	m.SetHistory(h)
	if err := m.PlaceGroup(t.Context(), groupTestJID, []string{groupTestAna, groupTestBen}, false, false); err != nil {
		t.Fatal(err)
	}
	voipTestEnd(t, m, m.call)
	if len(s.placedFor) != 1 || s.placedFor[0].GroupJID != "" || s.placedFor[0].VoiceChat {
		t.Fatalf("placed %+v", s.placedFor)
	}
	i := m.Info()
	if i.Group == nil || i.Group.JID != groupTestJID || i.ChatJID != groupTestJID || i.Peer != groupTestJID || i.Group.VoiceChat {
		t.Fatalf("%+v, group %+v", i, i.Group)
	}
	if got := h.started(); len(got) != 1 || got[0].chat != groupTestJID {
		t.Fatalf("history %+v", got)
	}
}

// WhatsApp answers our offer with everybody it names, without their states, and
// says whom it could not ask.
func TestPlaceGroupAnswer(t *testing.T) {
	groupTestInstall(t)
	m := groupTestManager()
	if err := m.PlaceGroup(t.Context(), groupTestJID, []string{groupTestAna, groupTestBen, groupTestCem}, false, true); err != nil {
		t.Fatal(err)
	}
	voipTestEnd(t, m, m.call)
	st := groupTestState(0, groupTestMe, "", groupTestAna, "", groupTestBen, "", groupTestCem, "connected")
	st.Participants[2].Error = 487
	st.Participants[3].Error = 487 // is in it all the same
	m.onGroupState(m.call, st)
	if got := groupTestStates(m.Info().Group); !slices.Equal(got, []string{groupTestAna + "=ringing", groupTestBen + "=left", groupTestCem + "=joined"}) {
		t.Fatalf("people %v", got)
	}
}

func TestPlaceGroupVideoOpensTheCamera(t *testing.T) {
	s := groupTestInstall(t)
	s.video = true
	m := groupTestManager()
	if err := m.PlaceGroup(t.Context(), groupTestJID, []string{groupTestAna, groupTestBen}, true, true); err != nil {
		t.Fatal(err)
	}
	call := m.call
	voipTestEnd(t, m, call)
	if !s.placedFor[0].Video || !m.Info().Video {
		t.Fatalf("%+v %+v", s.placedFor, m.Info())
	}
	if n, _ := s.opens(); n != 0 {
		t.Fatal("the camera opened before anybody joined")
	}
	m.mediaFlows(call)
	voipTestWait(t, "the camera", func() bool { n, _ := s.opens(); return n == 1 })
}

// People without a device that could ring would fail the whole call.
func TestPlaceGroupLeavesOutTheUnreachable(t *testing.T) {
	s := groupTestInstall(t)
	m := groupTestManager()
	s.reach = func(all []string) ([]string, error) { return all[:len(all)-1], nil }
	if err := m.PlaceGroup(t.Context(), groupTestJID, []string{groupTestAna, groupTestBen, groupTestCem}, false, true); err != nil {
		t.Fatal(err)
	}
	voipTestEnd(t, m, m.call)
	if !slices.Equal(s.placed[0], []string{groupTestAna, groupTestBen}) {
		t.Fatalf("called %v", s.placed[0])
	}
}

func TestPlaceGroupFailures(t *testing.T) {
	boom := errors.New("boom")
	many := make([]string, MaxGroupPeople+1)
	for i := range many {
		many[i] = fmt.Sprintf("2000000000000%02d@lid", i)
	}
	for name, c := range map[string]struct {
		members  []string
		reach    func([]string) ([]string, error)
		placeErr error
		want     error
	}{
		"nobody":          {nil, nil, nil, ErrTooFewPeople},
		"one":             {[]string{groupTestAna}, nil, nil, ErrTooFewPeople},
		"too many":        {many, nil, nil, ErrTooManyPeople},
		"one reachable":   {[]string{groupTestAna, groupTestBen}, func(a []string) ([]string, error) { return a[:1], nil }, nil, ErrTooFewPeople},
		"lookup fails":    {[]string{groupTestAna, groupTestBen}, func([]string) ([]string, error) { return nil, boom }, nil, boom},
		"library says no": {[]string{groupTestAna, groupTestBen}, nil, boom, boom},
	} {
		t.Run(name, func(t *testing.T) {
			s := groupTestInstall(t)
			s.reach, s.placeErr = c.reach, c.placeErr
			m := groupTestManager()
			if err := m.PlaceGroup(t.Context(), groupTestJID, c.members, false, true); !errors.Is(err, c.want) {
				t.Fatalf("%v, want %v", err, c.want)
			}
			if i := m.Info(); i.State != "idle" || i.Group != nil {
				t.Fatalf("%+v", i)
			}
		})
	}
	var none *Manager
	if none.PlaceGroup(t.Context(), groupTestJID, []string{groupTestAna, groupTestBen}, false, true) == nil {
		t.Fatal("no error without a manager")
	}
}

// A call that began ringing here while ours was being set up wins; the one we
// placed is taken back.
func TestPlaceGroupLosesToAnIncomingCall(t *testing.T) {
	s := groupTestInstall(t)
	m := groupTestManager()
	in := &meowcaller.Call{}
	s.reach = func(all []string) ([]string, error) {
		m.onIncoming(in)
		return all, nil
	}
	voipTestEnd(t, m, in)
	if err := m.PlaceGroup(t.Context(), groupTestJID, []string{groupTestAna, groupTestBen}, false, true); err == nil {
		t.Fatal("placed")
	}
	if s.hangups() != 1 || m.call != in {
		t.Fatalf("%d hung up", s.hangups())
	}
}

// Who is in the call follows the server's updates; the ones of an earlier call
// are ignored.
func TestGroupPeopleFollowTheServer(t *testing.T) {
	s := groupTestInstall(t)
	m := groupTestManager()
	call := s.ring(t, m, groupTestAna, "connected", groupTestBen, "receipt")
	var mu sync.Mutex
	var seen []Info
	m.SetOnChange(func(i Info) { mu.Lock(); seen = append(seen, i); mu.Unlock() })
	before := m.Info().Group
	m.onGroupState(call, groupTestState(2, groupTestAna, "connected", groupTestBen, "connected"))
	if got := groupTestStates(m.Info().Group); !slices.Equal(got, []string{groupTestAna + "=joined", groupTestBen + "=joined"}) {
		t.Fatalf("people %v", got)
	}
	if got := groupTestStates(before); got[1] != groupTestBen+"=ringing" {
		t.Fatal("a snapshot changed after it was handed out")
	}
	mu.Lock()
	n := len(seen)
	mu.Unlock()
	if n != 1 {
		t.Fatalf("%d notifications", n)
	}
	m.onGroupState(&meowcaller.Call{}, groupTestState(3, groupTestCem, "connected"))
	if got := groupTestStates(m.Info().Group); len(got) != 2 {
		t.Fatalf("another call's people: %v", got)
	}
	// The phone number comes along when the server sends it.
	st := groupTestState(4, groupTestAna, "connected")
	st.Participants[0].PN = types.NewJID("15550100", types.DefaultUserServer)
	m.onGroupState(call, st)
	if p := m.Info().Group.People; len(p) != 1 || p[0].Phone != "15550100@s.whatsapp.net" {
		t.Fatalf("%+v", p)
	}
}

// The other side can add people to a call between two: from then on it is a
// group call, still filed under the person it began with.
func TestCallBecomesAGroupCall(t *testing.T) {
	s := groupTestInstall(t)
	s.video = true
	m := groupTestManager()
	call := &meowcaller.Call{}
	if err := m.adopt(call, "incoming", groupTestAna); err != nil {
		t.Fatal(err)
	}
	voipTestEnd(t, m, call)
	if m.Info().Group != nil {
		t.Fatal("a group call too early")
	}
	dec := &fakeVideoDecoder{}
	sink := m.videoSink
	sink.newDec = func(f func(decodedPicture)) (videoDecoder, error) { dec.onPicture = f; return dec, nil }
	_ = sink.WriteVideo(keyUnit)
	m.onGroupState(call, groupTestState(1, groupTestAna, "connected", groupTestBen, "receipt", groupTestMe, "connected"))
	i := m.Info()
	if i.Group == nil || i.Group.JID != "" || i.ChatJID != groupTestAna || len(i.Group.People) != 2 || !i.Video {
		t.Fatalf("%+v, group %+v", i, i.Group)
	}
	dec.mu.Lock()
	closed := dec.closed
	dec.mu.Unlock()
	if !closed {
		t.Fatal("the decoder that would mix everybody's pictures still runs")
	}
}

// Nobody picks up, or everybody has left: we do not sit in the call alone with
// an open microphone.
func TestNotAloneInAGroupCall(t *testing.T) {
	s := groupTestInstall(t)
	groupAloneAfter = 30 * time.Millisecond
	m := groupTestManager()
	if err := m.PlaceGroup(t.Context(), groupTestJID, []string{groupTestAna, groupTestBen}, false, true); err != nil {
		t.Fatal(err)
	}
	first := m.call
	voipTestEnd(t, m, first)
	voipTestWait(t, "the unanswered call to end", func() bool { return s.hangups() == 1 })
	m.endCall(first)

	if err := m.PlaceGroup(t.Context(), groupTestJID, []string{groupTestAna, groupTestBen}, false, true); err != nil {
		t.Fatal(err)
	}
	call := m.call
	voipTestEnd(t, m, call)
	m.onGroupState(call, groupTestState(1, groupTestAna, "connected", groupTestBen, "receipt"))
	time.Sleep(4 * groupAloneAfter)
	if s.hangups() != 1 {
		t.Fatal("hung up on somebody")
	}
	m.onGroupState(call, groupTestState(2, groupTestAna, "terminated", groupTestBen, "timedout"))
	voipTestWait(t, "the empty call to end", func() bool { return s.hangups() == 2 })
}

// While it rings nobody is waited for: it is not our call yet.
func TestRingingGroupCallIsNotTimed(t *testing.T) {
	s := groupTestInstall(t)
	groupAloneAfter = 10 * time.Millisecond
	m := groupTestManager()
	call := s.ring(t, m, groupTestAna, "receipt")
	time.Sleep(5 * groupAloneAfter)
	if s.hangups() != 0 {
		t.Fatal("hung up a call that still rings")
	}
	if err := m.Answer(""); err != nil {
		t.Fatal(err)
	}
	voipTestWait(t, "the empty call to end", func() bool { return s.hangups() == 1 })
	m.endCall(call)
	time.Sleep(5 * groupAloneAfter)
	if s.hangups() != 1 {
		t.Fatal("hung up again after the end")
	}
}

// A group call that comes in during a call is left alone: rejecting it would
// end the ringing on the user's phone. A second call between two waits.
func TestGroupCallDuringACall(t *testing.T) {
	s := groupTestInstall(t)
	noticeDelay = time.Millisecond
	m := groupTestManager()
	var mu sync.Mutex
	var told []Notice
	m.SetOnNotice(func(n Notice) { mu.Lock(); told = append(told, n); mu.Unlock() })
	one := &meowcaller.Call{}
	m.onIncoming(one)
	voipTestEnd(t, m, one)
	m.noteOffer(groupTestOffer("G", groupTestAna, groupTestJID, true))
	if m.engage(meowcaller.IncomingOffer{CallID: "G", Group: true}) {
		t.Fatal("took up a group call during a call")
	}
	voipTestWait(t, "the user to hear of it", func() bool { mu.Lock(); defer mu.Unlock(); return len(told) == 1 })
	mu.Lock()
	n := told[0]
	mu.Unlock()
	if n.CallID != "G" || n.GroupJID != groupTestJID || n.Caller != groupTestAna || !n.Video || n.Over {
		t.Fatalf("%+v", n)
	}
	// It slipped through the gate: still no rejection.
	late := &meowcaller.Call{}
	s.mu.Lock()
	s.states[late] = groupTestState(1, groupTestAna, "connected")
	s.mu.Unlock()
	m.onIncoming(late)
	if s.rejected != 0 || m.call != one {
		t.Fatalf("rejected %d", s.rejected)
	}
	m.onIncoming(&meowcaller.Call{})
	if s.rejected != 0 || m.call != one || m.Info().Second == nil {
		t.Fatalf("second call: rejected %d, %+v", s.rejected, m.Info())
	}
}

func TestEngage(t *testing.T) {
	groupTestInstall(t)
	m := groupTestManager()
	m.noteOffer(groupTestOffer("live", groupTestAna, groupTestJID, false))
	over := groupTestOffer("over", groupTestAna, groupTestJID, false)
	over.Data.Attrs["is_call_ended"] = "1"
	m.noteOffer(over)
	elsewhere := groupTestOffer("elsewhere", groupTestAna, groupTestJID, false)
	elsewhere.Data.Attrs["terminate_reason"] = "accepted_elsewhere"
	m.noteOffer(elsewhere)
	for id, want := range map[string]bool{"live": true, "over": false, "elsewhere": false, "never heard of": true} {
		if got := m.engage(meowcaller.IncomingOffer{CallID: id, Group: true}); got != want {
			t.Errorf("%s: %v, want %v", id, got, want)
		}
	}
	if !m.engage(meowcaller.IncomingOffer{CallID: "1:1"}) {
		t.Error("refused a call between two")
	}
}

// The server may repeat the offer of a call that rings here or that we are in.
// It is no second call: the library would forget the first one, which then never
// ends, and refuse the second, which ends the ringing on the phone.
func TestOfferOfTheCurrentCallIsRepeated(t *testing.T) {
	s := groupTestInstall(t)
	noticeDelay = 0
	m := groupTestManager()
	told := &groupTestNotices{}
	m.SetOnNotice(told.add)
	m.noteOffer(groupTestOffer("", groupTestAna, groupTestJID, false)) // a bare call's ID is ""
	call := s.ring(t, m, groupTestAna, "connected")
	for _, answered := range []bool{false, true} {
		for _, group := range []bool{true, false} {
			if m.engage(meowcaller.IncomingOffer{Group: group}) {
				t.Fatalf("answered %v, group %v: taken for another call", answered, group)
			}
		}
		if !answered {
			if err := m.Answer(""); err != nil {
				t.Fatal(err)
			}
		}
	}
	time.Sleep(20 * time.Millisecond)
	if n := told.all(); len(n) != 0 {
		t.Fatalf("%+v", n)
	}
	m.endCall(call)
	if !m.engage(meowcaller.IncomingOffer{Group: true}) {
		t.Fatal("refused after the call")
	}
}

// Whether a call is a group call is also known from its offer. The library may
// have dropped the list of people.
func TestGroupCallOfUnknownPeopleIsNotRejected(t *testing.T) {
	s := groupTestInstall(t)
	m := groupTestManager()
	one := s.ring(t, m, groupTestAna, "connected")
	m.noteOffer(groupTestOffer("", groupTestBen, groupTestJID, false))
	m.onIncoming(&meowcaller.Call{})
	if s.rejected != 0 || m.call != one {
		t.Fatalf("rejected %d", s.rejected)
	}
}

// Somebody in a call can ring us again after it was over for us: the ID stays
// the same.
func TestGroupCallRingsAgain(t *testing.T) {
	groupTestInstall(t)
	noticeDelay = time.Millisecond
	m := groupTestManager()
	told := &groupTestNotices{}
	m.SetOnNotice(told.add)
	now := time.Now()
	at := func(sec int) types.BasicCallMeta {
		meta := groupTestNotice("G").BasicCallMeta
		meta.Timestamp = now.Add(time.Duration(sec) * time.Second)
		return meta
	}
	offer := func(sec int) bool {
		o := groupTestOffer("G", groupTestAna, groupTestJID, false)
		o.BasicCallMeta = at(sec)
		m.onCallEvent(o)
		return m.engage(meowcaller.IncomingOffer{CallID: "G", Group: true})
	}
	notice := func(sec int) {
		n := groupTestNotice("G")
		n.BasicCallMeta = at(sec)
		m.onCallEvent(n)
	}
	over := func(sec int) { m.onCallEvent(&events.CallTerminate{BasicCallMeta: at(sec)}) }

	if !offer(0) {
		t.Fatal("refused")
	}
	over(10)
	if offer(5) || offer(10) {
		t.Fatal("rings although it is over")
	}
	if !offer(20) {
		t.Fatal("does not ring again")
	}
	over(30)
	over(25) // late
	notice(28)
	time.Sleep(20 * time.Millisecond)
	if n := told.all(); len(n) != 0 {
		t.Fatalf("%+v", n)
	}
	notice(40)
	voipTestWait(t, "the notice", func() bool { return len(told.all()) == 1 })
	over(50)
	voipTestWait(t, "the end", func() bool { return len(told.all()) == 2 })
	notice(60)
	voipTestWait(t, "the second notice", func() bool { return len(told.all()) == 3 })
	if n := told.all()[2]; n.Over || !n.At.Equal(at(60).Timestamp) {
		t.Fatalf("%+v", n)
	}
}

// Quitting or logging out while somebody calls must not end the ringing on the
// user's phone. A call that we placed or answered is hung up.
func TestLeave(t *testing.T) {
	s := groupTestInstall(t)
	noticeDelay = 20 * time.Millisecond
	h := &groupHistoryStub{}
	manager := func() *Manager {
		m := groupTestManager()
		m.SetHistory(h)
		return m
	}
	m := manager()
	told := &groupTestNotices{}
	m.SetOnNotice(told.add)
	m.onCallEvent(groupTestNotice("N"))
	s.ring(t, m, groupTestAna, "connected")
	if err := m.Leave(); err != nil {
		t.Fatal(err)
	}
	if s.hangups() != 0 || s.rejected != 0 || groupTestCurrent(m) != nil || !slices.Equal(h.ended, []string{"missed"}) {
		t.Fatalf("hung up %d, rejected %d, %+v, history %v", s.hangups(), s.rejected, m.Info(), h.ended)
	}
	time.Sleep(3 * noticeDelay)
	if n := told.all(); len(n) != 0 {
		t.Fatalf("a notice after leaving: %+v", n)
	}

	m = manager()
	s.ring(t, m, groupTestAna, "connected")
	if err := m.Answer(""); err != nil {
		t.Fatal(err)
	}
	if err := m.Leave(); err != nil || s.hangups() != 1 {
		t.Fatalf("%v, hung up %d", err, s.hangups())
	}
	m.endCall(m.call)
	if err := m.Leave(); err != nil || s.hangups() != 1 {
		t.Fatalf("without a call: %v, hung up %d", err, s.hangups())
	}

	callGroupStateFn = func(*meowcaller.Call) (meowcaller.GroupCallState, bool) { return meowcaller.GroupCallState{}, false }
	m = manager()
	h.mu.Lock()
	h.ended = nil
	h.mu.Unlock()
	one := missedTestCall("one")
	m.onIncoming(one)
	voipTestEnd(t, m, one)
	if err := m.Leave(); err != nil || s.hangups() != 1 || s.rejected != 0 || groupTestCurrent(m) != nil {
		t.Fatalf("%v, hung up %d, rejected %d, %+v", err, s.hangups(), s.rejected, m.Info())
	}
	missedTestEnd(one, "remote hangup") // told all the same
	h.mu.Lock()
	if !slices.Equal(h.ended, []string{"missed"}) {
		t.Fatalf("history %v", h.ended)
	}
	h.mu.Unlock()
	m = manager()
	if err := m.adopt(missedTestCall("placed"), "outgoing", groupTestAna); err != nil {
		t.Fatal(err)
	}
	if err := m.Leave(); err != nil || s.hangups() != 2 {
		t.Fatalf("a call that we placed: %v, hung up %d", err, s.hangups())
	}
	var none *Manager
	if err := none.Leave(); err != nil {
		t.Fatal(err)
	}
}

// If nobody tells us that a call is over, it stops ringing by itself: meanwhile
// no other call could come in.
func TestGroupCallRingsOnlySoLong(t *testing.T) {
	s := groupTestInstall(t)
	groupRingMax = 10 * time.Millisecond
	m := groupTestManager()
	h := &groupHistoryStub{}
	m.SetHistory(h)
	s.ring(t, m, groupTestAna, "connected")
	voipTestWait(t, "the ringing to stop", func() bool { return groupTestCurrent(m) == nil })
	if s.hangups() != 0 || s.rejected != 0 {
		t.Fatalf("hung up %d, rejected %d", s.hangups(), s.rejected)
	}
	voipTestWait(t, "the history", func() bool { h.mu.Lock(); defer h.mu.Unlock(); return slices.Equal(h.ended, []string{"missed"}) })

	// Not while it is being answered, nor afterwards.
	groupRingMax = time.Hour
	call := s.ring(t, m, groupTestAna, "connected")
	answerFn = func(*meowcaller.Call) error {
		if m.stopRinging(call, "timeout") {
			t.Error("stopped while it is answered")
		}
		return nil
	}
	if err := m.Answer(""); err != nil {
		t.Fatal(err)
	}
	if m.stopRinging(call, "timeout") || m.call != call {
		t.Fatal("stopped a call we are in")
	}
	m.endCall(call)

	if err := m.answer(call); err == nil {
		t.Fatal("answered a call that is over")
	}

	// An answer that failed leaves it ringing.
	call = s.ring(t, m, groupTestAna, "connected")
	answerFn = func(*meowcaller.Call) error { return errors.New("offline") }
	if err := m.Answer(""); err == nil {
		t.Fatal("no error")
	}
	if !m.stopRinging(call, "timeout") {
		t.Fatal("rings on")
	}
}

// A call between two that becomes a group call while it rings stops by itself
// like any other.
func TestCallThatBecomesAGroupCallRingsOnlySoLong(t *testing.T) {
	groupTestInstall(t)
	groupRingMax = 50 * time.Millisecond
	m := groupTestManager()
	call := &meowcaller.Call{}
	m.onIncoming(call)
	voipTestEnd(t, m, call)
	m.onGroupState(call, groupTestState(1, groupTestAna, "connected", groupTestBen, "receipt"))
	if i := m.Info(); i.Group == nil {
		t.Fatalf("%+v", i)
	}
	voipTestWait(t, "the ringing to stop", func() bool { return groupTestCurrent(m) == nil })
}

// Called off while the offer was on its way: nobody's phone goes on ringing.
func TestPlaceGroupCalledOff(t *testing.T) {
	s := groupTestInstall(t)
	m := groupTestManager()
	ctx, cancel := context.WithCancel(t.Context())
	place := placeGroupFn
	placeGroupFn = func(c context.Context, cl *meowcaller.Client, who []string, o meowcaller.GroupCallOptions) (*meowcaller.Call, error) {
		cancel()
		return place(c, cl, who, o)
	}
	if err := m.PlaceGroup(ctx, groupTestJID, []string{groupTestAna, groupTestBen}, false, true); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if s.hangups() != 1 || m.call != nil {
		t.Fatalf("hung up %d, call %v", s.hangups(), m.call)
	}
}

// The end of a call is told after its beginning, however long that takes.
func TestNoticesKeepTheirOrder(t *testing.T) {
	groupTestInstall(t)
	noticeDelay = 0
	m := groupTestManager()
	told := &groupTestNotices{}
	began, goOn := make(chan struct{}), make(chan struct{})
	m.SetOnNotice(func(n Notice) {
		if !n.Over {
			close(began)
			<-goOn
		}
		told.add(n)
	})
	m.onCallEvent(groupTestNotice("N"))
	<-began
	m.onCallEvent(&events.CallTerminate{BasicCallMeta: types.BasicCallMeta{CallID: "N"}})
	time.Sleep(20 * time.Millisecond)
	close(goOn)
	voipTestWait(t, "both", func() bool { return len(told.all()) == 2 })
	if n := told.all(); n[0].Over || !n[1].Over {
		t.Fatalf("%+v", n)
	}
}

// WhatsApp has no way to turn a group voice call into a video call.
func TestCameraInAGroupVoiceCall(t *testing.T) {
	s := groupTestInstall(t)
	m := groupTestManager()
	call := s.ring(t, m, groupTestAna, "connected")
	if err := m.Answer(""); err != nil {
		t.Fatal(err)
	}
	m.mediaFlows(call)
	if err := m.SetCamera("", true); !errors.Is(err, ErrGroupVoice) {
		t.Fatal(err)
	}
	if n, _ := s.opens(); n != 0 || len(s.told()) != 0 || m.Info().CameraError {
		t.Fatalf("opened %d, told %v, %+v", n, s.told(), m.Info())
	}
}

// An offer without a creator or a group in its header: the sender called, and
// the group is in the offer.
func TestOfferWithLittleInItsHeader(t *testing.T) {
	groupTestInstall(t)
	m := groupTestManager()
	ev := groupTestOffer("G", groupTestAna, groupTestJID, true)
	ev.GroupJID, ev.CallCreator = types.EmptyJID, types.EmptyJID
	ev.Data.Content.([]waBinary.Node)[0].Attrs["group-jid"] = types.NewJID("120363000000000001", types.GroupServer)
	m.noteOffer(ev)
	m.mu.Lock()
	c := m.heardLocked("G")
	m.mu.Unlock()
	if c == nil || c.Caller != groupTestAna || c.group != groupTestJID || !c.Video {
		t.Fatalf("%+v", c)
	}
	// Not a group call, or not readable: nothing to remember.
	m.noteOffer(voipTestOffer("1:1"))
	broken := groupTestOffer("broken", groupTestAna, groupTestJID, false)
	broken.Data.Content.([]waBinary.Node)[0].Attrs["transaction-id"] = "x"
	m.noteOffer(broken)
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.heard) != 1 {
		t.Fatalf("%d calls remembered", len(m.heard))
	}
}

// Leaving can fail (no connection): it is not tried for ever, and the call is
// over here all the same.
func TestLeavingAnEmptyCallFails(t *testing.T) {
	groupTestInstall(t)
	groupAloneAfter = time.Millisecond
	tried := make(chan struct{}, 9)
	hangupFn = func(*meowcaller.Call) error { tried <- struct{}{}; return errors.New("offline") }
	m := groupTestManager()
	if err := m.PlaceGroup(t.Context(), groupTestJID, []string{groupTestAna, groupTestBen}, false, true); err != nil {
		t.Fatal(err)
	}
	voipTestEnd(t, m, m.call)
	<-tried
	m.onGroupState(m.call, groupTestState(1, groupTestAna, "receipt", groupTestBen, "receipt"))
	time.Sleep(20 * time.Millisecond)
	if len(tried) != 0 {
		t.Fatal("tried again")
	}
}

// groupTestOffer is a group call offer as whatsmeow reports it.
func groupTestOffer(id, caller, group string, video bool) *events.CallOffer {
	from, _ := types.ParseJID(caller)
	g, _ := types.ParseJID(group)
	info := waBinary.Node{Tag: "group_info", Attrs: waBinary.Attrs{"media": "audio", "transaction-id": "1", "connected-limit": "32"}}
	children := []waBinary.Node{info}
	if video {
		children = append(children, waBinary.Node{Tag: "video"})
	}
	return &events.CallOffer{
		BasicCallMeta: types.BasicCallMeta{CallID: id, From: from, CallCreator: from, GroupJID: g, Timestamp: time.Now()},
		Data: &waBinary.Node{Tag: "offer", Content: children,
			Attrs: waBinary.Attrs{"call-id": id, "call-creator": from}},
	}
}

func groupTestNotice(id string) *events.CallOfferNotice {
	from, _ := types.ParseJID(groupTestAna)
	g, _ := types.ParseJID(groupTestJID)
	return &events.CallOfferNotice{
		BasicCallMeta: types.BasicCallMeta{CallID: id, From: from, CallCreator: from, GroupJID: g, Timestamp: time.Now()},
		Type:          "group", Media: "video",
		Data: &waBinary.Node{Tag: "offer_notice", Attrs: waBinary.Attrs{}},
	}
}

type groupTestNotices struct {
	mu   sync.Mutex
	list []Notice
}

func (n *groupTestNotices) add(x Notice) { n.mu.Lock(); n.list = append(n.list, x); n.mu.Unlock() }
func (n *groupTestNotices) all() []Notice {
	n.mu.Lock()
	defer n.mu.Unlock()
	return slices.Clone(n.list)
}

// Some group calls are only announced to a linked device: nothing here can
// answer them. The user hears of the call, and when it is over.
func TestGroupCallNotice(t *testing.T) {
	groupTestInstall(t)
	noticeDelay = time.Millisecond
	m := groupTestManager()
	told := &groupTestNotices{}
	m.SetOnNotice(told.add)
	m.onCallEvent(groupTestNotice("N"))
	m.onCallEvent(groupTestNotice("N")) // sent twice
	voipTestWait(t, "the notice", func() bool { return len(told.all()) == 1 })
	if n := told.all()[0]; n.CallID != "N" || n.GroupJID != groupTestJID || n.Caller != groupTestAna || !n.Video || n.Over || n.At.IsZero() {
		t.Fatalf("%+v", n)
	}
	m.onCallEvent(&events.CallTerminate{BasicCallMeta: types.BasicCallMeta{CallID: "N"}})
	voipTestWait(t, "the end", func() bool { return len(told.all()) == 2 })
	if n := told.all()[1]; n.CallID != "N" || !n.Over {
		t.Fatalf("%+v", n)
	}
	m.onCallEvent(&events.CallTerminate{BasicCallMeta: types.BasicCallMeta{CallID: "N"}})
	m.onCallEvent(&events.CallTerminate{BasicCallMeta: types.BasicCallMeta{CallID: "unknown"}})
	m.onCallEvent("something else")
	time.Sleep(20 * time.Millisecond)
	if n := told.all(); len(n) != 2 {
		t.Fatalf("%+v", n)
	}
}

// No notice for a call that rings here after all, or that was over at once.
func TestNoNoticeForARingingOrEndedCall(t *testing.T) {
	groupTestInstall(t)
	noticeDelay = 50 * time.Millisecond
	m := groupTestManager()
	told := &groupTestNotices{}
	m.SetOnNotice(told.add)

	m.onCallEvent(groupTestNotice("rings"))
	m.onCallEvent(groupTestOffer("rings", groupTestAna, groupTestJID, false))
	if !m.engage(meowcaller.IncomingOffer{CallID: "rings", Group: true}) {
		t.Fatal("not taken up")
	}
	m.onCallEvent(groupTestNotice("short"))
	m.onCallEvent(&events.CallTerminate{BasicCallMeta: types.BasicCallMeta{CallID: "short"}})
	other := groupTestNotice("not a group")
	other.Type, other.GroupJID = "", types.EmptyJID
	m.onCallEvent(other)
	time.Sleep(3 * noticeDelay)
	if n := told.all(); len(n) != 0 {
		t.Fatalf("%+v", n)
	}
	// Nobody listens: nothing happens.
	m.SetOnNotice(nil)
	noticeDelay = 0
	m.onCallEvent(groupTestNotice("unheard"))
	time.Sleep(20 * time.Millisecond)
	var none *Manager
	none.SetOnNotice(told.add)
}

// What the peers send decides how many calls we hear of: only the newest are
// kept.
func TestHeardCallsAreLimited(t *testing.T) {
	groupTestInstall(t)
	m := groupTestManager()
	for i := range 5 * maxHeardCalls {
		m.noteOffer(groupTestOffer(fmt.Sprint(i), groupTestAna, groupTestJID, false))
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.heard) != maxHeardCalls || m.heard[len(m.heard)-1].id != fmt.Sprint(5*maxHeardCalls-1) {
		t.Fatalf("%d kept, newest %s", len(m.heard), m.heard[len(m.heard)-1].id)
	}
}

// groupTestDirectory answers the lookups before a group call.
type groupTestDirectory struct {
	lids     map[string]string // phone number -> LID the server knows
	devices  map[string]int    // user -> devices
	infoErr  error
	devErr   error
	infos    int
	infoJIDs int
}

func (d *groupTestDirectory) GetUserInfo(_ context.Context, jids []types.JID) (map[types.JID]types.UserInfo, error) {
	d.infos++
	d.infoJIDs += len(jids)
	out := map[types.JID]types.UserInfo{}
	for _, j := range jids {
		if lid := d.lids[j.User]; lid != "" {
			out[j] = types.UserInfo{LID: types.NewJID(lid, types.HiddenUserServer)}
		}
	}
	return out, d.infoErr
}

func (d *groupTestDirectory) GetUserDevices(_ context.Context, jids []types.JID) ([]types.JID, error) {
	var out []types.JID
	for _, j := range jids {
		for i := range d.devices[j.User] {
			dev := j
			dev.Device = uint16(i)
			out = append(out, dev)
		}
	}
	return out, d.devErr
}

func TestReachable(t *testing.T) {
	known := func(_ context.Context, pn types.JID) (types.JID, error) {
		if pn.User == "15550101" {
			return types.NewJID("101", types.HiddenUserServer), nil
		}
		return types.EmptyJID, nil
	}
	d := &groupTestDirectory{
		lids:    map[string]string{"15550102": "102", "15550104": "104"},
		devices: map[string]int{"100": 1, "101": 3, "102": 1, "104": 0},
	}
	got, err := reachable(t.Context(), d, known, []string{
		"100@lid", "15550101@s.whatsapp.net", "15550102@s.whatsapp.net", // ok: a LID, one we know, one the server knows
		"15550103@s.whatsapp.net", // not on WhatsApp
		"15550104@s.whatsapp.net", // no device
		"101:7@lid",               // the same person again
		"not a jid", "",
	})
	if err != nil || !slices.Equal(got, []string{"100@lid", "101@lid", "102@lid"}) {
		t.Fatalf("%v %v", got, err)
	}
	if d.infos != 1 || d.infoJIDs != 3 {
		t.Fatalf("%d lookups of %d people", d.infos, d.infoJIDs)
	}
	boom := errors.New("boom")
	if _, err := reachable(t.Context(), &groupTestDirectory{devErr: boom}, known, []string{"100@lid"}); !errors.Is(err, boom) {
		t.Fatal(err)
	}
	if _, err := reachable(t.Context(), &groupTestDirectory{infoErr: boom}, known, []string{"15550102@s.whatsapp.net"}); !errors.Is(err, boom) {
		t.Fatal(err)
	}
	if got, err := reachable(t.Context(), &groupTestDirectory{devErr: boom}, known, nil); err != nil || got != nil {
		t.Fatalf("%v %v", got, err)
	}
}

// With the real client: the offer's group is known before the call rings.
func TestAttachHearsOfTheGroupFirst(t *testing.T) {
	groupTestInstall(t)
	prev := engageFn
	t.Cleanup(func() { engageFn = prev })
	var group string
	engageFn = func(m *Manager, o meowcaller.IncomingOffer) bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		if c := m.heardLocked(o.CallID); c != nil {
			group = c.group
		}
		return false
	}
	wa := whatsmeow.NewClient(&store.Device{}, nil)
	m := Attach(wa)
	wa.DangerousInternals().DispatchEvent(groupTestOffer("G", groupTestAna, groupTestJID, false))
	if group != groupTestJID {
		t.Fatalf("group %q", group)
	}
	if m.wa != wa || m.self == nil || len(m.self()) != 2 {
		t.Fatal("not attached to the account")
	}
}

type groupHistoryCall struct{ id, peer, chat, direction string }

type groupHistoryStub struct {
	mu     sync.Mutex
	calls  []groupHistoryCall
	ended  []string
	videos []bool
}

func (h *groupHistoryStub) CallStarted(id, peer, chat, direction, _ string, _ int64, _ bool) {
	h.mu.Lock()
	h.calls = append(h.calls, groupHistoryCall{id, peer, chat, direction})
	h.mu.Unlock()
}
func (h *groupHistoryStub) CallEnded(_, state, _ string, _, _ int64) {
	h.mu.Lock()
	h.ended = append(h.ended, state)
	h.mu.Unlock()
}
func (h *groupHistoryStub) SetCallVideo(_ string, video bool) {
	h.mu.Lock()
	h.videos = append(h.videos, video)
	h.mu.Unlock()
}
func (h *groupHistoryStub) started() []groupHistoryCall {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.calls)
}

// A real group call knows its people from the start, and the library reports
// them while we register for changes. Every group call hung on that.
func TestGroupCallWithKnownPeopleIsAdopted(t *testing.T) {
	for _, direction := range []string{"outgoing", "incoming"} {
		s, m := groupTestInstall(t), groupTestManager()
		st := groupTestState(1, groupTestBen, "ringing", groupTestCem, "ringing")
		call := &meowcaller.Call{}
		s.states[call] = st
		f := reflect.ValueOf(call).Elem().FieldByName("groupState")
		reflect.NewAt(f.Type(), unsafe.Pointer(f.UnsafeAddr())).Elem().Set(reflect.ValueOf(&st))
		done := make(chan error, 1)
		go func() { done <- m.adopt(call, direction, groupTestJID) }()
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: adopt waits for itself", direction)
		}
		if g := m.Info().Group; g == nil || len(g.People) != 2 || g.JID != groupTestJID {
			t.Fatalf("%s: %+v", direction, g)
		}
	}
}
