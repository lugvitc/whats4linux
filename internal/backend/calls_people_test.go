package backend

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/voip"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
)

// callPeopleTestSeams stands in for the engine.
type callPeopleTestSeams struct {
	added  [][]string
	rung   []string
	sent   []string
	raised []bool
	err    error
	info   voip.Info
}

func callPeopleTestInstall(t *testing.T) (*Backend, *callPeopleTestSeams) {
	t.Helper()
	pa, pr, ps, ph, pi := addToCall, ringAgain, sendReaction, raiseCallHand, callInfo
	t.Cleanup(func() { addToCall, ringAgain, sendReaction, raiseCallHand, callInfo = pa, pr, ps, ph, pi })
	s := &callPeopleTestSeams{}
	addToCall = func(_ *voip.Manager, _ context.Context, _ string, jids []string) error {
		s.added = append(s.added, jids)
		return s.err
	}
	ringAgain = func(_ *voip.Manager, _ context.Context, _, id string) error {
		s.rung = append(s.rung, id)
		return s.err
	}
	sendReaction = func(_ *voip.Manager, _, e string) error { s.sent = append(s.sent, e); return s.err }
	raiseCallHand = func(_ *voip.Manager, _ string, on bool) error { s.raised = append(s.raised, on); return s.err }
	callInfo = func(*voip.Manager) voip.Info { return s.info }
	b, _, _ := newGroupFake(t)
	b.cur().voip = &voip.Manager{}
	return b, s
}

// each runs what needs a call.
func callPeopleTestEach(b *Backend) map[string]func() error {
	return map[string]func() error{
		"AddToCall":        func() error { return b.AddToCall(context.Background(), "", []string{dm}) },
		"RingAgain":        func() error { return b.RingAgain(context.Background(), "", "901@lid") },
		"SendCallReaction": func() error { return b.SendCallReaction("", "👍") },
		"RaiseCallHand":    func() error { return b.RaiseCallHand("", true) },
	}
}

func TestCallPeople(t *testing.T) {
	b, s := callPeopleTestInstall(t)
	for name, do := range callPeopleTestEach(b) {
		if err := do(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(s.added) != 1 || !slices.Equal(s.added[0], []string{dm}) || !slices.Equal(s.rung, []string{"901@lid"}) ||
		!slices.Equal(s.sent, []string{"👍"}) || !slices.Equal(s.raised, []bool{true}) {
		t.Fatalf("%+v", s)
	}
	many := make([]string, model.MaxGroupCall+1)
	for i := range many {
		many[i] = dm
	}
	for name, jids := range map[string][]string{"nobody": nil, "too many": many, "a group": {group}, "rubbish": {dm, "x"}, "no user": {"@lid"}} {
		if err := b.AddToCall(t.Context(), "", jids); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(s.added) != 1 {
		t.Fatalf("added %v", s.added)
	}
}

func TestCallPeopleErrors(t *testing.T) {
	boom := errors.New("boom")
	b, s := callPeopleTestInstall(t)
	for _, c := range []struct{ in, want error }{
		{voip.ErrNoActiveCall, model.ErrNotAllowed},
		{voip.ErrNoPerson, model.ErrInvalid},
		{voip.ErrNoEmoji, model.ErrInvalid},
		{voip.ErrTooManyPeople, model.ErrInvalid},
		{voip.ErrTooFewPeople, model.ErrTooFewReachable},
		{whatsmeow.ErrNotConnected, model.ErrOffline},
		{context.DeadlineExceeded, model.ErrOffline},
		{boom, boom},
	} {
		s.err = c.in
		for name, do := range callPeopleTestEach(b) {
			if err := do(); !errors.Is(err, c.want) {
				t.Errorf("%s: %v becomes %v, want %v", name, c.in, err, c.want)
			}
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := b.AddToCall(ctx, "", []string{dm}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := b.RingAgain(ctx, "", "901@lid"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestCallPeopleOffline(t *testing.T) {
	b, _ := newFakeBackend(t, newFakeWA()) // unpaired
	for _, v := range []*voip.Manager{nil, {}} {
		b.cur().voip = v
		for name, do := range callPeopleTestEach(b) {
			m6fixOffline(t, name, do())
		}
	}
	_ = b.Close()
	for name, do := range callPeopleTestEach(b) {
		if err := do(); !errors.Is(err, ErrClosed) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestCallReactionEvent(t *testing.T) {
	_, s := callPeopleTestInstall(t)
	b := groupCallBackend(t)
	got := func(r voip.Reaction) []model.Event {
		drain(b)
		b.emitCallReaction(r)
		return ofType(drain(b), model.EventCallReaction)
	}
	s.info = voip.Info{ID: "c", Peer: dm, ChatJID: dm}
	if evs := got(voip.Reaction{CallID: "c", Emoji: "👍"}); len(evs) != 1 || *evs[0].CallReaction != (model.CallReaction{CallID: "c", Name: "Ana", Emoji: "👍"}) {
		t.Fatalf("%+v", evs)
	}
	if evs := got(voip.Reaction{CallID: "old", Emoji: "👍"}); len(evs) != 0 {
		t.Fatalf("of a call that is over: %+v", evs)
	}
	s.info.Group = &voip.Group{People: []voip.Person{{JID: "901@lid", Phone: dm}}}
	if evs := got(voip.Reaction{CallID: "c", Person: "901@lid", Emoji: "🙏"}); len(evs) != 1 || *evs[0].CallReaction != (model.CallReaction{CallID: "c", PersonID: "901@lid", Name: "Ana", Emoji: "🙏"}) {
		t.Fatalf("%+v", evs)
	}
	// Somebody the list does not have, and no list.
	for range 2 {
		if evs := got(voip.Reaction{CallID: "c", Person: "902@lid", Emoji: "🙏"}); len(evs) != 1 || evs[0].CallReaction.Name != "" || evs[0].CallReaction.PersonID != "902@lid" {
			t.Fatalf("%+v", evs)
		}
		s.info.Group = nil
	}
}

func TestCallHands(t *testing.T) {
	b := groupCallBackend(t)
	c := b.callFrom(voip.Info{ID: "g", Peer: dm, ChatJID: group, HandRaised: true, Group: &voip.Group{JID: group, People: []voip.Person{
		{JID: "901@lid", State: voip.PersonJoined, HandRaised: true}, {JID: "902@lid", State: voip.PersonJoined}}}})
	if !c.HandRaised || !c.Group.People[0].HandRaised || c.Group.People[1].HandRaised {
		t.Fatalf("%+v, %+v", c, c.Group)
	}
}

// A call between two that becomes a group call keeps its name and chat.
func TestCallBetweenTwoBecomesAGroupCall(t *testing.T) {
	b := groupCallBackend(t)
	for _, direction := range []string{model.CallIncoming, model.CallOutgoing} {
		c := b.callFrom(voip.Info{ID: "c", Peer: dm, ChatJID: dm, Direction: direction, State: model.CallStateActive, Group: &voip.Group{People: []voip.Person{
			{JID: "901@lid", Phone: dm, State: voip.PersonJoined},
			{JID: "902@lid", Phone: groupCallBen + "@s.whatsapp.net", State: voip.PersonRinging}}}})
		if c.Name != "Ana" || c.ChatJID != dm || c.Group == nil || c.Group.JID != "" || c.Group.People[0].Name != "Ana" ||
			c.Group.People[1].Name != formatPhone(types.NewJID(groupCallBen, types.DefaultUserServer)) {
			t.Fatalf("%s: %+v, %+v", direction, c, c.Group)
		}
	}
}
