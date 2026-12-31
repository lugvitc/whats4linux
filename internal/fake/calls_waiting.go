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

// secondLocked checks for a connection and that second caller. Caller holds b.mu.
func (b *Backend) secondLocked(id string) error {
	if err := b.netLocked(); err != nil {
		return err
	}
	if b.call.Second == nil || b.call.Second.ID != id {
		return fmt.Errorf("fake: nobody else calls: %w", model.ErrNotAllowed)
	}
	return nil
}

// movedUp reports whether the call that waited is the current one by now, and
// rings.
func (b *Backend) movedUp(id string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return id != "" && b.call.ID == id && b.call.State == model.CallStateRinging
}

// AnswerSecondCall ends the current call and answers the second one.
func (b *Backend) AnswerSecondCall(id string) error {
	if b.movedUp(id) {
		return b.AnswerCall()
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.secondLocked(id); err != nil {
		return err
	}
	b.leaveVoiceChatLocked()
	b.setCallLocked(model.CallStateEnded) // rings the second one
	if b.call.Video {
		b.wantCameraLocked()
	}
	b.setCallLocked(model.CallStateConnecting)
	b.walkCallLocked(b.call.ID, model.CallStateActive)
	return nil
}

// RejectSecondCall declines the second call.
func (b *Backend) RejectSecondCall(id string) error {
	if b.movedUp(id) {
		return b.RejectCall()
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.secondLocked(id); err != nil {
		return err
	}
	b.call.Second = nil
	b.setCallLocked(b.call.State)
	return nil
}

// ringSecondLocked lets the second caller ring now that the current call is
// over. Caller holds b.mu.
func (b *Backend) ringSecondLocked(s *model.SecondCall) {
	b.newCallLocked(s.PeerJID, model.CallIncoming, s.Video)
	b.call.ID = s.ID
	b.setCallLocked(model.CallStateRinging)
}
