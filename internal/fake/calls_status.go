package fake

import (
	"slices"

	"github.com/lugvitc/whats4linux/internal/model"
)

// SimulateMissedCall has the caller of the ringing call give up: it is over
// without anybody having taken it. Ignored while none rings.
func (b *Backend) SimulateMissedCall() { b.stopRinging(model.CallEndMissed) }

// SimulateCallTakenElsewhere has the user take the ringing call on their phone.
func (b *Backend) SimulateCallTakenElsewhere() { b.stopRinging("") }

func (b *Backend) stopRinging(reason string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.call.Direction != model.CallIncoming || b.call.State != model.CallStateRinging {
		return
	}
	b.call.EndReason = reason
	b.setCallLocked(model.CallStateEnded)
	b.walkCallLocked(b.call.ID, model.CallStateIdle)
}

// SimulateCallQuality has the active call receive the others so well
// (model.CallQuality...).
func (b *Backend) SimulateCallQuality(quality string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.call.State != model.CallStateActive {
		return
	}
	b.call.Quality = quality
	b.setCallLocked(b.call.State)
}

// SimulatePersonMuted has somebody in the active call mute or unmute
// themselves: a CallPerson.ID, or in a call between two the other side.
func (b *Backend) SimulatePersonMuted(id string, muted bool) {
	b.changePerson(id, func(p *model.CallPerson) { p.Muted = muted })
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.call.State != model.CallStateActive || b.call.Group != nil || id != b.call.PeerJID {
		return
	}
	b.call.PeerMuted = muted
	b.setCallLocked(b.call.State)
}

// SimulateOnHold has the other side of the active call between two put it on
// hold, or take it up again.
func (b *Backend) SimulateOnHold(held bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.call.State != model.CallStateActive || b.call.Group != nil {
		return
	}
	b.call.PeerOnHold = held
	b.setCallLocked(b.call.State)
}

// SimulateSpeaking has ids speak from now on, whenever they are in the call and
// not muted; without any it is quiet.
func (b *Backend) SimulateSpeaking(ids ...string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.group.speaking = slices.Clone(ids)
}

// CallSpeaking lists who speaks (SimulateSpeaking).
func (b *Backend) CallSpeaking() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.call.State != model.CallStateActive {
		return nil
	}
	var out []string
	if b.call.Group == nil {
		if !b.call.PeerMuted && slices.Contains(b.group.speaking, b.call.PeerJID) {
			out = append(out, b.call.PeerJID)
		}
		return out
	}
	for _, p := range b.call.Group.People {
		if p.State == model.CallPersonJoined && !p.Muted && slices.Contains(b.group.speaking, p.ID) {
			out = append(out, p.ID)
		}
	}
	return out
}
