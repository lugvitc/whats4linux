package backend

import (
	"fmt"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/voip"
)

var _ model.CallWaitingService = (*Backend)(nil)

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
// call between two that only rings: that one is Call.Second then. Errors match
// AnswerCall.
// Performs network and audio I/O; never call it on the GTK main thread.
func (b *Backend) AnswerSecondCall(id string) error { return b.withSecond(id, b.AnswerCall) }

// RejectSecondCall declines Call.Second. Errors match AnswerCall.
// Performs network I/O; never call it on the GTK main thread.
func (b *Backend) RejectSecondCall(id string) error { return b.withSecond(id, b.RejectCall) }

func (b *Backend) withSecond(id string, do func(string) error) error {
	if id == "" { // the current call elsewhere, never the second one
		return fmt.Errorf("no second call: %w", model.ErrNotAllowed)
	}
	return do(id)
}
