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

// takeCallerLocked takes caller i out of the queue. Caller holds b.mu.
func (b *Backend) takeCallerLocked(i int) caller {
	c := b.callers[i]
	b.callers = slices.Delete(b.callers, i, i+1)
	return c
}

// callerLocked checks for a connection and that the call waits, and returns its
// index. Caller holds b.mu.
func (b *Backend) callerLocked(id string) (int, error) {
	if err := b.netLocked(); err != nil {
		return 0, err
	}
	i := slices.IndexFunc(b.callers, func(c caller) bool { return c.ID == id })
	if i < 0 {
		return 0, fmt.Errorf("fake: nobody else calls: %w", model.ErrNotAllowed)
	}
	return i, nil
}

// movedUp reports whether the call that waited is the current one by now, and
// rings.
func (b *Backend) movedUp(id string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return id != "" && b.call.ID == id && b.call.State == model.CallStateRinging
}

// AnswerSecondCall answers the call that waits. The current one ends, unless it
// is a call between two that only rings: then it waits in turn.
func (b *Backend) AnswerSecondCall(id string) error {
	if b.movedUp(id) {
		return b.AnswerCall()
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	i, err := b.callerLocked(id)
	if err != nil {
		return err
	}
	next := b.takeCallerLocked(i)
	if c := b.call; c.State == model.CallStateRinging && c.Direction == model.CallIncoming && c.Group == nil {
		b.callers = slices.Insert(b.callers, 0, caller{
			SecondCall: model.SecondCall{ID: c.ID, PeerJID: c.PeerJID, ChatJID: c.ChatJID, Name: c.Name, Video: c.Video}, muted: c.Muted})
		b.ringLocked(next)
	} else {
		b.callers = slices.Insert(b.callers, 0, next)
		b.setCallLocked(model.CallStateEnded) // rings the first who waits
	}
	if b.call.Video {
		b.wantCameraLocked()
	}
	b.setCallLocked(model.CallStateConnecting)
	b.walkCallLocked(b.call.ID, model.CallStateActive)
	return nil
}

// RejectSecondCall declines the call that waits.
func (b *Backend) RejectSecondCall(id string) error {
	if b.movedUp(id) {
		return b.RejectCall()
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	i, err := b.callerLocked(id)
	if err != nil {
		return err
	}
	b.takeCallerLocked(i)
	b.setCallLocked(b.call.State)
	return nil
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
