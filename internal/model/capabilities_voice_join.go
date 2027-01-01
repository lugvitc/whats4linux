package model

import (
	"context"
	"errors"
)

// CallEndJoinRefused is the Call.EndReason of a voice chat that WhatsApp first
// let us join and then did not: somebody in it has to ring us.
const CallEndJoinRefused = "join_refused"

var (
	// ErrVoiceChatOver: nobody can join that voice chat (any more).
	ErrVoiceChatOver = errors.New("the voice chat is over")
	// ErrVoiceChatRefused: WhatsApp lets us in only when somebody in the voice
	// chat rings us.
	ErrVoiceChatRefused = errors.New("not let into the voice chat")
)

// VoiceChatJoinService is the optional half of CallGroupService that joins the
// voice chats that others started.
type VoiceChatJoinService interface {
	// JoinVoiceChat joins the voice chat callID of a group, as announced by a
	// CallNotice with VoiceChat set. It answers the call if that rings here.
	// The voice chat is then an ordinary Call with that ID. Errors match
	// ErrVoiceChatOver, ErrVoiceChatRefused, or those of PlaceCall; with an
	// error there is no call. Never call it on the GTK main thread.
	JoinVoiceChat(ctx context.Context, group, callID string) error
}
