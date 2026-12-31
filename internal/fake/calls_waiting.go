package fake

import (
	"fmt"

	"github.com/lugvitc/whats4linux/internal/model"
)

var _ model.CallWaitingService = (*Backend)(nil)

// SimulateSecondCall makes peerJID ring us while a call is in progress (else
// it is ignored). The latest such caller replaces an earlier one.
func (b *Backend) SimulateSecondCall(peerJID string, video bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || !b.callBusyLocked() {
		return
	}
	b.nextCall++
	b.call.Second = &model.SecondCall{ID: fmt.Sprintf("fake-call-%d", b.nextCall), PeerJID: peerJID, ChatJID: peerJID,
		Name: b.contactNameLocked(peerJID), Video: video}
	b.setCallLocked(b.call.State)
}

// SimulateSecondCallGone makes the second caller give up.
func (b *Backend) SimulateSecondCallGone() {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.call.Second
	if b.closed || s == nil {
		return
	}
	b.call.Second = nil
	b.setCallLocked(b.call.State)
	b.emitLocked(model.Event{Type: model.EventCallMissed, Call: &model.Call{ID: s.ID, PeerJID: s.PeerJID, ChatJID: s.ChatJID, Name: s.Name,
		Direction: model.CallIncoming, State: model.CallStateEnded, Video: s.Video, EndReason: model.CallEndMissed}})
}

// AnswerSecondCall ends the current call and answers the second one.
func (b *Backend) AnswerSecondCall(id string) error { return b.withSecond(id, b.AnswerCall) }

// RejectSecondCall declines the second call.
func (b *Backend) RejectSecondCall(id string) error { return b.withSecond(id, b.RejectCall) }

func (b *Backend) withSecond(id string, do func(string) error) error {
	if id == "" { // the current call elsewhere, never the second one
		return fmt.Errorf("fake: no second call: %w", model.ErrNotAllowed)
	}
	return do(id)
}

// ringSecondLocked lets the second caller ring now that the current call is
// over. Caller holds b.mu.
func (b *Backend) ringSecondLocked(s *model.SecondCall) {
	b.newCallLocked(s.PeerJID, model.CallIncoming, s.Video)
	b.call.ID = s.ID
	b.setCallLocked(model.CallStateRinging)
}
