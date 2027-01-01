package fake

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

var _ model.CallGestureService = (*Backend)(nil)

// callActiveLocked checks for a connection and that the call id is active.
// Caller holds b.mu.
func (b *Backend) callActiveLocked(id string) error {
	if err := b.netLocked(); err != nil {
		return err
	}
	if !b.namedLocked(id) || b.call.State != model.CallStateActive {
		return fmt.Errorf("fake: no active call: %w", model.ErrNotAllowed)
	}
	return nil
}

// AddToCall rings people from within the active call. They pick up one after
// the other, a StatusStep apart, except those who decline. A call between two
// becomes a group call without a group. Unreachable people are left out
// (SimulateUnreachable).
func (b *Backend) AddToCall(ctx context.Context, callID string, jids []string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if n := len(jids); n < 1 || n > model.MaxGroupCall {
		return fmt.Errorf("fake: add %d people: %w", n, model.ErrInvalid)
	}
	for _, j := range jids {
		if !userJID(j) || j == selfJID {
			return fmt.Errorf("fake: add %q: %w", j, model.ErrInvalid)
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.callActiveLocked(callID); err != nil {
		return err
	}
	people := []model.CallPerson{{ID: b.call.PeerJID, JID: b.call.PeerJID, Name: b.callPersonNameLocked(b.call.PeerJID), State: model.CallPersonJoined, Video: b.call.VideoActive, VideoError: b.call.VideoError}}
	if b.call.Group != nil {
		people = slices.Clone(b.call.Group.People)
	}
	present, reachable := 0, false
	for _, p := range people {
		if p.State != model.CallPersonLeft {
			present++
		}
	}
	var ring []string
	for _, j := range jids {
		if b.group.unreachable[j] {
			continue
		}
		reachable = true
		i := slices.IndexFunc(people, func(p model.CallPerson) bool { return p.JID == j })
		switch {
		case i < 0:
			people = append(people, model.CallPerson{ID: j, JID: j, Name: b.callPersonNameLocked(j), State: model.CallPersonRinging})
		case people[i].State == model.CallPersonLeft:
			people[i].State = model.CallPersonRinging
		default:
			continue
		}
		ring = append(ring, j)
	}
	if !reachable {
		return fmt.Errorf("fake: %w", model.ErrTooFewReachable)
	}
	if present+len(ring) > model.MaxGroupCall {
		return fmt.Errorf("fake: more people than a call has room for: %w", model.ErrInvalid)
	}
	if len(ring) == 0 {
		return nil
	}
	b.peopleLocked(people)
	b.setCallLocked(b.call.State)
	b.pickUpLocked(ring, func(i int) string {
		if groupCallDeclines(i) {
			return model.CallPersonLeft
		}
		return model.CallPersonJoined
	})
	return nil
}

// peopleLocked puts people into the call, which is a group call from then on.
// Caller holds b.mu.
func (b *Backend) peopleLocked(people []model.CallPerson) {
	g := model.CallGroup{}
	if b.call.Group != nil {
		g = *b.call.Group
	} else {
		if b.call.Direction == model.CallIncoming {
			g.Caller = b.callPersonNameLocked(b.call.PeerJID)
		}
		b.group.seqs = map[string]int{}
		if people[0].Video {
			b.group.seqs[people[0].ID] = 1
		}
		// From here on everybody has their own; nobody holds a group call.
		people[0].Muted, people[0].Sharing = b.call.PeerMuted, b.call.PeerSharing
		b.call.VideoError, b.call.PeerMuted, b.call.PeerSharing, b.call.PeerOnHold = false, false, false, false
	}
	g.People = people
	b.call.Group = &g
}

// pickUpLocked lets those of people who still ring do what they do, one after
// the other. Caller holds b.mu.
func (b *Backend) pickUpLocked(people []string, does func(i int) string) {
	id := b.call.ID
	b.wg.Add(1)
	go func() {
		defer b.wg.Done()
		for _, j := range people {
			select {
			case <-b.done:
				return
			case <-time.After(b.opts.StatusStep):
			}
			b.mu.Lock()
			if b.closed || b.call.ID != id || b.call.State != model.CallStateActive {
				b.mu.Unlock()
				return
			}
			i := slices.IndexFunc(b.call.Group.People, func(p model.CallPerson) bool { return p.ID == j })
			if b.call.Group.People[i].State == model.CallPersonRinging {
				state, video := does(i), b.call.Video && !groupCallNoCamera(i)
				b.setPersonLocked(i, func(p *model.CallPerson) { p.State, p.Video = state, video })
				b.setCallLocked(b.call.State)
			}
			b.mu.Unlock()
		}
	}()
}

// RingAgain rings somebody who is not in the group call; this time they pick
// up, a StatusStep later, unless they are unreachable.
func (b *Backend) RingAgain(ctx context.Context, callID, personID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.callActiveLocked(callID); err != nil {
		return err
	}
	i := -1
	if g := b.call.Group; g != nil {
		i = slices.IndexFunc(g.People, func(p model.CallPerson) bool { return p.ID == personID })
	}
	if i < 0 {
		return fmt.Errorf("fake: %q is not in the call's list: %w", personID, model.ErrInvalid)
	}
	if b.call.Group.People[i].State != model.CallPersonLeft {
		return nil
	}
	state := model.CallPersonJoined
	if b.group.unreachable[personID] {
		state = model.CallPersonLeft
	}
	b.setPersonLocked(i, func(p *model.CallPerson) { p.State = model.CallPersonRinging })
	b.setCallLocked(b.call.State)
	b.pickUpLocked([]string{personID}, func(int) string { return state })
	return nil
}

// SendCallReaction sends an emoji to the others; see CallReactionsSent.
func (b *Backend) SendCallReaction(callID, emoji string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.callActiveLocked(callID); err != nil {
		return err
	}
	if emoji == "" {
		return fmt.Errorf("fake: no emoji: %w", model.ErrInvalid)
	}
	b.group.reactions = append(b.group.reactions, emoji)
	return nil
}

// CallReactionsSent lists what SendCallReaction sent.
func (b *Backend) CallReactionsSent() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.group.reactions)
}

// RaiseCallHand raises or lowers our hand (EventCall).
func (b *Backend) RaiseCallHand(callID string, raised bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.callActiveLocked(callID); err != nil {
		return err
	}
	if b.call.HandRaised != raised {
		b.call.HandRaised = raised
		b.setCallLocked(b.call.State)
	}
	return nil
}

// SimulateCallReaction has somebody in the active call send an emoji
// (EventCallReaction): a CallPerson.ID, or anything in a call between two.
func (b *Backend) SimulateCallReaction(id, emoji string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.call.State != model.CallStateActive {
		return
	}
	r := model.CallReaction{CallID: b.call.ID, Name: b.call.Name, Emoji: emoji}
	if g := b.call.Group; g != nil {
		i := slices.IndexFunc(g.People, func(p model.CallPerson) bool { return p.ID == id })
		if i < 0 {
			return
		}
		r.PersonID, r.Name = id, g.People[i].Name
	}
	b.emitLocked(model.Event{Type: model.EventCallReaction, CallReaction: &r})
}

// SimulateHand raises or lowers the hand of somebody in the active group call.
func (b *Backend) SimulateHand(id string, up bool) {
	b.changePerson(id, func(p *model.CallPerson) { p.HandRaised = up })
}
