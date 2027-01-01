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

// VideoFrame is one decoded, upright RGBA video frame of a call.
// Data is immutable: Width*Height*4 bytes in R8G8B8A8 order.
type VideoFrame struct {
	Data          []byte
	Width, Height int
}

// CallService places and controls voice calls; state changes arrive as
// EventCall. Never call it on the GTK main thread.
//
// Whatever is done to a call, here and in the other call capabilities, names it
// by its Call.ID: the one that the user saw may be over by then, and another one
// have taken its place. Then nothing happens to that one, and the error matches
// ErrNotAllowed. "" is whichever call is the current one, for callers that show
// none.
type CallService interface {
	PlaceCall(ctx context.Context, target string) error
	// AnswerCall and RejectCall also take a call that waits (Call.Second), as
	// CallWaitingService does.
	AnswerCall(id string) error
	RejectCall(id string) error
	// HangUp ends the current call. "" without one is no error.
	HangUp(id string) error
	CurrentCall() Call
	ListAudioDevices(ctx context.Context) (AudioDevices, error)
	SetAudioInput(id string) error
	SetAudioOutput(id string) error
}

// CallVideoService is the optional video and microphone-mute half of the
// call capability; *backend.Backend and fake.Backend implement it.
type CallVideoService interface {
	PlaceVideoCall(ctx context.Context, target string) error
	SetCallMuted(id string, muted bool) error
	// SetCallCamera starts or stops sending our camera in the call.
	// The camera is only ever on because the user asked for it: by placing
	// or answering a video call, or with this. Performs device I/O.
	SetCallCamera(id string, on bool) error
	// CallVideo returns the newest decoded inbound video frame and its
	// sequence number (0 when none). Only reads memory, so it may be
	// called on the GTK main thread.
	CallVideo() (VideoFrame, uint64)
}

// CallRecord is a locally logged call. EndedAt is zero while it is in progress.
type CallRecord struct {
	ID        string
	PeerJID   string
	ChatJID   string
	Direction string // e.g. "incoming", "outgoing"
	State     string
	Reason    string
	Video     bool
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
