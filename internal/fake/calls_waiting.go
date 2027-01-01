package fake

import (
	"fmt"
	"slices"

	"github.com/lugvitc/whats4linux/internal/model"
)

var _ model.CallWaitingService = (*Backend)(nil)

// caller is somebody who waits.
type caller struct {
	model.SecondCall
	muted bool // we muted ourselves while it rang as the current call
}

// SimulateSecondCall makes peerJID ring us while a call is in progress (else
// it is ignored). Whoever calls first is Call.Second, the others wait behind
// them.
func (b *Backend) SimulateSecondCall(peerJID string, video bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || !b.callBusyLocked() {
		return
	}
	b.nextCall++
	b.callers = append(b.callers, caller{SecondCall: model.SecondCall{ID: fmt.Sprintf("fake-call-%d", b.nextCall), PeerJID: peerJID, ChatJID: peerJID,
		Name: b.contactNameLocked(peerJID), Video: video}})
	b.setCallLocked(b.call.State)
}

// SimulateSecondCallGone makes Call.Second give up.
func (b *Backend) SimulateSecondCallGone() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || len(b.callers) == 0 {
		return
	}
	s := b.takeCallerLocked(0)
	b.setCallLocked(b.call.State)
	b.emitLocked(model.Event{Type: model.EventCallMissed, Call: &model.Call{ID: s.ID, PeerJID: s.PeerJID, ChatJID: s.ChatJID, Name: s.Name,
		Direction: model.CallIncoming, State: model.CallStateEnded, Video: s.Video, EndReason: model.CallEndMissed}})
}

// AnswerSecondCall answers the call that waits, as AnswerCall does.
func (b *Backend) AnswerSecondCall(id string) error { return b.withSecond(id, b.AnswerCall) }

// RejectSecondCall declines the call that waits.
func (b *Backend) RejectSecondCall(id string) error { return b.withSecond(id, b.RejectCall) }

func (b *Backend) withSecond(id string, do func(string) error) error {
	if id == "" { // the current call elsewhere, never the second one
		return fmt.Errorf("fake: no second call: %w", model.ErrNotAllowed)
	}
	return do(id)
}

// takeCallerLocked takes caller i out of the queue. Caller holds b.mu.
func (b *Backend) takeCallerLocked(i int) caller {
	c := b.callers[i]
	b.callers = slices.Delete(b.callers, i, i+1)
	return c
}

// takePlaceLocked makes caller i the current call, which rings. The one before
// is over, or waits. Caller holds b.mu.
func (b *Backend) takePlaceLocked(i int) {
	next, c := b.takeCallerLocked(i), b.call
	if c.State == model.CallStateRinging && c.Direction == model.CallIncoming && c.Group == nil {
		b.callers = slices.Insert(b.callers, 0, caller{
			SecondCall: model.SecondCall{ID: c.ID, PeerJID: c.PeerJID, ChatJID: c.ChatJID, Name: c.Name, Video: c.Video}, muted: c.Muted})
		b.ringLocked(next)
		return
	}
	b.callers = slices.Insert(b.callers, 0, next)
	b.leaveVoiceChatLocked()
	b.setCallLocked(model.CallStateEnded) // rings the first who waits
}

// ringNextLocked lets the first who waits ring now that the current call is
// over. Caller holds b.mu.
func (b *Backend) ringNextLocked() { b.ringLocked(b.takeCallerLocked(0)) }

// ringLocked makes c the current call, which rings. Caller holds b.mu.
func (b *Backend) ringLocked(c caller) {
	b.newCallLocked(c.PeerJID, model.CallIncoming, c.Video)
	b.call.ID, b.call.Muted = c.ID, c.muted
	b.setCallLocked(model.CallStateRinging)
}
