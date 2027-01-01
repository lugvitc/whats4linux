package voip

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"time"

	meowcaller "github.com/purpshell/meowcaller"
	"go.mau.fi/whatsmeow/types"
)

// Bringing people into the running call: adding somebody, which makes a call
// between two a group call, and ringing those again who are not in it.

// ErrNoPerson: the call has nobody with that ID.
var ErrNoPerson = errors.New("voip: no such person in the call")

// Variables for the tests.
var (
	// askedMax is how long somebody we rang from within the call counts as
	// ringing if nobody says how it went: no phone rings longer.
	askedMax = 60 * time.Second

	callActiveFn = func(c *meowcaller.Call) bool { return c.State() == meowcaller.CallPhaseActive }
	addPersonFn  = func(ctx context.Context, c *meowcaller.Call, jid string) error { return c.AddParticipant(ctx, jid) }
	ringPersonFn = func(ctx context.Context, c *meowcaller.Call, jid string) error { return c.RingParticipant(ctx, jid) }
)

// personWord is what the server says of a person.
type personWord struct {
	state string
	err   uint32 // why they could not be rung
}

// askedPerson is somebody we rang from within the running call.
type askedPerson struct {
	jid  string
	was  personWord // the server's word when we asked, or when we gave up
	rang bool       // the server has said since that they ring
	over bool       // nobody said how it went
	stop *time.Timer
}

// running returns the call id if we take part in it.
func (m *Manager) running(id string) (*meowcaller.Call, error) {
	if m == nil {
		return nil, ErrNoActiveCall
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	call := m.namedLocked(id)
	if call == nil || m.media != call || !callActiveFn(call) {
		return nil, ErrNoActiveCall
	}
	return call, nil
}

// AddPeople rings members and takes them into the running call id. Who is in it
// or rings already is skipped, who cannot be reached left out. It fails with
// ErrTooFewPeople if nobody can be reached.
func (m *Manager) AddPeople(ctx context.Context, id string, members []string) error {
	call, err := m.running(id)
	if err != nil {
		return err
	}
	targets, err := reachableFn(ctx, m.wa, members)
	if err != nil {
		return fmt.Errorf("look up the people to add: %w", err)
	}
	if len(targets) == 0 {
		return ErrTooFewPeople
	}
	return m.bring(ctx, call, targets)
}

// RingAgain rings a person of the group call id (Person.JID) who is not in it.
func (m *Manager) RingAgain(ctx context.Context, id, person string) error {
	call, err := m.running(id)
	if err != nil {
		return err
	}
	m.mu.Lock()
	known := m.group != nil && slices.ContainsFunc(m.group.people, func(p Person) bool { return p.JID == person })
	m.mu.Unlock()
	if !known {
		return ErrNoPerson
	}
	return m.bring(ctx, call, []string{person})
}

// bring rings jids one after the other. It fails only if that works for none.
func (m *Manager) bring(ctx context.Context, call *meowcaller.Call, jids []string) error {
	asked, err := m.expect(call, jids)
	if err != nil {
		return err
	}
	m.notify()
	failed := 0
	for _, a := range asked {
		if e := m.ringOne(ctx, call, a); e != nil {
			err = e
			failed++
		}
	}
	if failed == 0 {
		return nil
	}
	log.Printf("voip: %d of %d people could not be rung in call %s", failed, len(asked), call.ID())
	m.notify()
	if failed < len(asked) {
		return nil
	}
	return err
}

// expect notes those of jids whom we are about to ring, so that they show as
// ringing at once and nobody is rung twice.
func (m *Manager) expect(call *meowcaller.Call, jids []string) ([]*askedPerson, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.call != call {
		return nil, ErrNoActiveCall
	}
	people := m.inCallLocked(call)
	present := len(people) // in the call or about to be
	if m.group != nil {
		present -= countLeft(people)
	}
	for _, a := range m.asked {
		if m.group == nil && !a.over {
			people = append(people, Person{JID: a.jid, State: PersonRinging})
			present++
		}
	}
	var fresh []*askedPerson
	for _, jid := range jids {
		j, err := types.ParseJID(jid)
		if err != nil || m.isSelf(j) || slices.ContainsFunc(fresh, func(a *askedPerson) bool { return a.jid == jid }) {
			continue
		}
		if i := findPerson(people, Person{JID: jid}); i >= 0 && people[i].State != PersonLeft {
			continue
		}
		fresh = append(fresh, &askedPerson{jid: jid, was: m.wordLocked(jid)})
	}
	if present+len(fresh) > MaxGroupPeople {
		return nil, ErrTooManyPeople
	}
	for _, a := range fresh {
		m.forgetLocked(a.jid) // we gave up on them before
		m.asked = append(m.asked, a)
	}
	if len(fresh) > 0 && m.group != nil {
		m.settleLocked(m.group.people)
		m.group.stopAloneLocked() // give them the time to pick up
		m.watchAloneLocked(call)
	}
	return fresh, nil
}

// ringOne rings one person.
func (m *Manager) ringOne(ctx context.Context, call *meowcaller.Call, a *askedPerson) error {
	m.mu.Lock()
	if m.call != call {
		m.mu.Unlock()
		return ErrNoActiveCall
	}
	_, listed := m.serverHasLocked(a.jid)
	m.mu.Unlock()
	do := addPersonFn
	if listed { // the library adds nobody who is on the list
		do = ringPersonFn
	}
	err := do(ctx, call, a.jid)
	m.mu.Lock()
	defer m.mu.Unlock()
	switch {
	case m.call != call && err != nil:
		return ErrNoActiveCall
	case !slices.Contains(m.asked, a): // how it went is known already
		return nil
	case err != nil:
		m.forgetLocked(a.jid)
		if m.group != nil {
			m.settleLocked(m.group.people)
		}
		return err
	}
	a.stop = time.AfterFunc(askedMax, func() { m.giveUp(call, a) })
	return nil
}

// giveUp: nobody has said how our ringing went.
func (m *Manager) giveUp(call *meowcaller.Call, a *askedPerson) {
	m.mu.Lock()
	if m.call != call || !slices.Contains(m.asked, a) {
		m.mu.Unlock()
		return
	}
	a.over, a.was = true, m.wordLocked(a.jid)
	if m.group != nil {
		m.settleLocked(m.group.people)
	}
	m.mu.Unlock()
	log.Printf("voip: no word on somebody who was rung in call %s", call.ID())
	m.notify()
}

// forgetLocked: how our ringing of jid went is known, or does not matter.
func (m *Manager) forgetLocked(jid string) {
	m.asked = slices.DeleteFunc(m.asked, func(a *askedPerson) bool {
		if a.jid != jid {
			return false
		}
		if a.stop != nil {
			a.stop.Stop()
		}
		return true
	})
}

// clearPeopleLocked forgets the people of an ended call.
func (m *Manager) clearPeopleLocked() {
	for _, a := range m.asked {
		if a.stop != nil {
			a.stop.Stop()
		}
	}
	m.asked = nil
}

// inCallLocked lists the people of the call as far as we know them: in a call
// between two the one we talk to.
func (m *Manager) inCallLocked(call *meowcaller.Call) []Person {
	switch {
	case m.media != call:
		return nil
	case m.group != nil:
		return m.group.people
	case !callActiveFn(call):
		return nil
	}
	talker := Person{State: PersonJoined}
	for _, s := range []string{call.Peer().String(), m.peer, m.chatJID} {
		switch j, err := types.ParseJID(s); {
		case err != nil || j.User == "":
		case j.Server == types.HiddenUserServer:
			talker.JID = j.ToNonAD().String()
		default:
			talker.Phone = j.ToNonAD().String()
		}
	}
	if talker.JID == "" {
		talker.JID = talker.Phone
	}
	return []Person{talker}
}

// peopleSaidLocked takes over what the server says of who is in the call.
// before are those we know to be in it.
func (m *Manager) peopleSaidLocked(call *meowcaller.Call, st meowcaller.GroupCallState, before []Person) {
	for _, p := range st.Participants {
		if p.Error != 0 && m.wordLocked(p.JID.ToNonAD().String()).err != p.Error {
			log.Printf("voip: WhatsApp could not ring somebody in call %s (%d)", call.ID(), p.Error)
		}
	}
	m.group.server = slices.Clone(st.Participants)
	m.settleLocked(before)
}

// settleLocked makes the list of people from the server's latest word and what
// we know ourselves.
func (m *Manager) settleLocked(before []Person) {
	g := m.group
	g.people = m.peopleFrom(meowcaller.GroupCallState{Participants: g.server}, g.voiceChat)
	if !slices.ContainsFunc(g.server, func(p meowcaller.GroupCallParticipant) bool { return personState(p.State) == PersonJoined }) {
		m.keepLocked(before)
	}
	for _, a := range slices.Clone(m.asked) {
		m.settleAskedLocked(a)
	}
	for _, p := range g.server {
		if i := findPerson(g.people, Person{JID: p.JID.ToNonAD().String()}); i >= 0 {
			g.people[i].HandRaised = p.HandRaised && g.people[i].State == PersonJoined
		}
	}
}

// keepLocked keeps those in the call who were in it. The server can answer an
// invitation with a list that names nobody as connected, not even us: it says
// who was asked, not who is there. Without this we would hang up on people we
// talk to, because the call looks empty.
func (m *Manager) keepLocked(before []Person) {
	g := m.group
	for _, b := range before {
		if b.State != PersonJoined {
			continue
		}
		if i := findPerson(g.people, b); i < 0 {
			g.people = append(g.people, b)
		} else if personState(m.wordLocked(g.people[i].JID).state) == PersonRinging {
			g.people[i].State = PersonJoined
		}
	}
}

// settleAskedLocked puts somebody we rang into the list.
func (m *Manager) settleAskedLocked(a *askedPerson) {
	g := m.group
	i := findPerson(g.people, Person{JID: a.jid})
	if i < 0 { // the server has not named them yet, or no longer does
		if a.rang || a.over {
			m.forgetLocked(a.jid)
		} else {
			g.people = append(g.people, Person{JID: a.jid, State: PersonRinging})
		}
		return
	}
	p, word := &g.people[i], m.wordLocked(a.jid)
	switch {
	case p.State == PersonJoined:
		m.forgetLocked(a.jid)
	case a.over && word == a.was:
		p.State = PersonLeft
	case a.over:
		m.forgetLocked(a.jid)
	case word.err == 0 && personState(word.state) == PersonRinging:
		a.rang = true
		p.State = PersonRinging // in a voice chat too
	case !a.rang && word == a.was: // from before we asked
		p.State = PersonRinging
	default:
		m.forgetLocked(a.jid)
	}
}

func (m *Manager) serverHasLocked(jid string) (personWord, bool) {
	if m.group == nil {
		return personWord{}, false
	}
	for _, p := range m.group.server {
		if p.JID.ToNonAD().String() == jid || !p.PN.IsEmpty() && p.PN.ToNonAD().String() == jid {
			return personWord{p.State, p.Error}, true
		}
	}
	return personWord{}, false
}

func (m *Manager) wordLocked(jid string) personWord {
	w, _ := m.serverHasLocked(jid)
	return w
}

// findPerson returns the index of who in people, by LID or number, or -1.
func findPerson(people []Person, who Person) int {
	return slices.IndexFunc(people, func(p Person) bool {
		return p.JID == who.JID || who.Phone != "" && (p.Phone == who.Phone || p.JID == who.Phone) || p.Phone != "" && p.Phone == who.JID
	})
}

func countLeft(people []Person) int {
	n := 0
	for _, p := range people {
		if p.State == PersonLeft {
			n++
		}
	}
	return n
}
