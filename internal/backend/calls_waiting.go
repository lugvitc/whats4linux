package backend

import (
	"errors"
	"fmt"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/voip"
)

var _ model.CallWaitingService = (*Backend)(nil)

// Seams (the tests replace them).
var (
	answerSecond = (*voip.Manager).AnswerSecond
	rejectSecond = (*voip.Manager).RejectSecond
	secondOnline = (*Backend).callOnline
)

// secondCall is who calls beside the current call, for the UI.
func (b *Backend) secondCall(s voip.Second) *model.SecondCall {
	c := b.callFrom(voip.Info{ID: s.ID, Peer: s.Peer, ChatJID: s.Peer})
	return &model.SecondCall{ID: s.ID, PeerJID: s.Peer, ChatJID: c.ChatJID, Name: c.Name, Video: s.Video}
}

// emitMissedCall publishes that a call that waited beside the current one is
// over and nobody took it.
func (b *Backend) emitMissedCall(info voip.Info) {
	c := b.callFrom(info)
	if c.EndReason == model.CallEndMissed {
		b.publish(model.Event{Type: model.EventCallMissed, Call: &c})
	}
}

// AnswerSecondCall answers Call.Second. The current call ends, unless it is a
// call between two that only rings: that one is Call.Second then. Offline errors
// match model.ErrOffline; without such a call model.ErrNotAllowed.
// Performs network and audio I/O; never call it on the GTK main thread.
func (b *Backend) AnswerSecondCall(id string) error { return b.withSecond(id, answerSecond) }

// RejectSecondCall declines Call.Second. Errors match AnswerSecondCall.
func (b *Backend) RejectSecondCall(id string) error { return b.withSecond(id, rejectSecond) }

func (b *Backend) withSecond(id string, do func(*voip.Manager, string) error) error {
	done, opErr := b.op0()
	if opErr != nil {
		return opErr
	}
	defer done()
	v := b.vp()
	if v == nil {
		return ErrNotReady
	}
	if err := secondOnline(b); err != nil {
		return err
	}
	err := do(v, id)
	if errors.Is(err, voip.ErrNoActiveCall) {
		return fmt.Errorf("no second call: %w", model.ErrNotAllowed)
	}
	return markOffline(err)
}
