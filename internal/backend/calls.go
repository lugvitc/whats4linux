package backend

import (
	"context"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"github.com/lugvitc/whats4linux/internal/voip"
	"go.mau.fi/whatsmeow/types"
	waLog "go.mau.fi/whatsmeow/util/log"
)

// callHistory adapts the store to voip.History (which has no error
// returns and uses unix seconds): failures are logged.
type callHistory struct {
	s   *store.Store
	log waLog.Logger
}

func (h callHistory) CallStarted(id, peer, chatJID, direction, state string, startedAt int64) {
	if err := h.s.CallStarted(id, peer, chatJID, direction, state, time.Unix(startedAt, 0)); err != nil {
		h.log.Warnf("call history start %s: %v", id, err)
	}
}

func (h callHistory) CallEnded(id, state, reason string, endedAt int64) {
	if err := h.s.CallEnded(id, state, reason, time.Unix(endedAt, 0)); err != nil {
		h.log.Warnf("call history end %s: %v", id, err)
	}
}

// callFrom resolves a voip state into the UI's model.Call: the chat is the
// peer's canonical JID and the name comes from the contact store.
func (b *Backend) callFrom(info voip.Info) model.Call {
	c := model.Call{ID: info.ID, PeerJID: info.Peer, ChatJID: info.ChatJID, Direction: info.Direction,
		State: info.State, InputID: info.InputID, OutputID: info.OutputID}
	raw := info.ChatJID
	if raw == "" {
		raw = info.Peer
	}
	if j, err := types.ParseJID(raw); err == nil && !j.IsEmpty() {
		canonical := b.canon(j)
		c.ChatJID = canonical.String()
		if cs := b.contactStore(); cs != nil {
			if ci, err := cs.GetContact(b.ctx, canonical); err == nil {
				c.Name = contactName(ci)
			}
			if c.Name == "" && canonical != j.ToNonAD() {
				if ci, err := cs.GetContact(b.ctx, j.ToNonAD()); err == nil {
					c.Name = contactName(ci)
				}
			}
		}
	}
	return c
}

// emitCall publishes a voip state change.
func (b *Backend) emitCall(info voip.Info) {
	c := b.callFrom(info)
	b.publish(model.Event{Type: model.EventCall, Call: &c})
}

// PlaceCall starts a voice call to target (a user JID).
// Performs network and audio I/O; never call it on the GTK main thread.
func (b *Backend) PlaceCall(ctx context.Context, target string) error {
	if b.voip == nil {
		return ErrNotReady
	}
	return b.voip.Place(ctx, target)
}

// AnswerCall accepts the ringing incoming call.
// Performs network and audio I/O; never call it on the GTK main thread.
func (b *Backend) AnswerCall() error {
	if b.voip == nil {
		return ErrNotReady
	}
	return b.voip.Answer()
}

// RejectCall declines the ringing incoming call.
// Performs network I/O; never call it on the GTK main thread.
func (b *Backend) RejectCall() error {
	if b.voip == nil {
		return ErrNotReady
	}
	return b.voip.Reject()
}

// HangUp ends the current call (no-op without one).
// Performs network and audio I/O; never call it on the GTK main thread.
func (b *Backend) HangUp() error {
	if b.voip == nil {
		return nil
	}
	return b.voip.Hangup()
}

// CurrentCall returns the current call state (State "idle" without one).
func (b *Backend) CurrentCall() model.Call {
	if b.voip == nil {
		return model.Call{State: "idle"}
	}
	return b.callFrom(b.voip.Info())
}

// AudioDevices lists the capture and playback devices.
func (b *Backend) AudioDevices() (voip.AudioDevices, error) {
	if b.voip == nil {
		return voip.ListAudioDevices()
	}
	return b.voip.Devices()
}

// SetAudioInput selects the microphone for calls.
func (b *Backend) SetAudioInput(id string) error {
	if b.voip == nil {
		return ErrNotReady
	}
	return b.voip.SetInput(id)
}

// SetAudioOutput selects the speaker for calls.
func (b *Backend) SetAudioOutput(id string) error {
	if b.voip == nil {
		return ErrNotReady
	}
	return b.voip.SetOutput(id)
}

// CallHistory returns recorded calls, newest first ("" = all chats).
// Performs disk I/O; never call it on the GTK main thread.
func (b *Backend) CallHistory(chatID string, limit int) ([]store.Call, error) {
	return b.store.Calls(chatID, limit)
}
