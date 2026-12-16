package model

import (
	"context"
	"time"
)

const ( // Call.State values (voip phase names)
	CallStateIdle        = "idle"
	CallStateCalling     = "calling"
	CallStateRinging     = "ringing"
	CallStateConnecting  = "connecting"
	CallStateActive      = "active"
	CallStateEnded       = "ended"
	CallStateWaitingRoom = "waiting_room"
)

const (
	CallIncoming = "incoming" // Call.Direction
	CallOutgoing = "outgoing"
)

// AudioDevice is a sound input or output.
type AudioDevice struct {
	ID, Name string
	Default  bool
}

// AudioDevices lists the sound devices and the selection.
type AudioDevices struct {
	Inputs, Outputs   []AudioDevice
	InputID, OutputID string // selected; "" = system default
}

// CallService places and controls voice calls; state changes arrive as
// EventCall. Never call on the GTK main thread.
// *backend.Backend already has every method except ListAudioDevices.
type CallService interface {
	PlaceCall(ctx context.Context, target string) error
	AnswerCall() error
	RejectCall() error
	HangUp() error
	CurrentCall() Call
	ListAudioDevices(ctx context.Context) (AudioDevices, error)
	SetAudioInput(id string) error
	SetAudioOutput(id string) error
}

// CallRecord is a locally logged call. EndedAt is zero while it is in progress.
type CallRecord struct {
	ID        string
	PeerJID   string
	ChatJID   string
	Direction string // e.g. "incoming", "outgoing"
	State     string
	Reason    string
	StartedAt time.Time
	EndedAt   time.Time
}

// CallLog is the desktop call history and local shortcuts. Methods do disk I/O.
type CallLog interface {
	CallHistory(chatID string, limit int) ([]CallRecord, error)
	DeleteCalls(ids []string, all bool) error
	CallFavorites() ([]string, error)
	SetCallFavorite(jid string, favorite bool) error
}
