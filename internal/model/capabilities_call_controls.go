package model

import (
	"context"
	"errors"
)

// The optional halves of the call capability beyond placing and ending calls.
// Each is an interface of its own: the UI offers what the backend implements.
// Unless a method says otherwise it does network or device I/O, so never call
// it on the GTK main thread; its error matches ErrOffline offline, and
// ErrNotAllowed when the call callID is over (see CallService).

// Call.Quality values.
const (
	CallQualityGood         = ""
	CallQualityWeak         = "weak"         // much of the others' sound is lost
	CallQualityReconnecting = "reconnecting" // nothing at all arrives any more
	CallQualitySilent       = "silent"       // connected, but no sound of the others arrives
)

// SecondCall is somebody who rings us while we are in a call.
type SecondCall struct {
	ID, PeerJID, ChatJID string
	Name                 string // or number; "" when neither is known
	Video                bool
}

// CallWaitingService handles the caller in Call.Second, whose ID it takes: the
// next one may have moved up meanwhile. Errors match ErrNotAllowed when that
// call is over.
type CallWaitingService interface {
	// AnswerSecondCall answers the other call. The current one ends, unless it
	// is a call between two that only rings: that one rings on as Call.Second.
	AnswerSecondCall(id string) error
	RejectSecondCall(id string) error
}

// CallReaction is an emoji that somebody in the call sent (EventCallReaction).
type CallReaction struct {
	CallID   string
	PersonID string // CallPerson.ID; "" in a call between two
	Name     string
	Emoji    string
}

// CallPeopleService is about the people in the current call.
type CallPeopleService interface {
	// AddToCall rings jids and takes them into the call; a call between two
	// becomes a group call. ErrTooFewReachable when none of them can be rung.
	AddToCall(ctx context.Context, callID string, jids []string) error
	// RingAgain rings a person of the group call (CallPerson.ID) who is not in
	// it.
	RingAgain(ctx context.Context, callID, personID string) error
	// CallSpeaking lists who speaks right now: CallPerson.IDs, or in a call
	// between two Call.PeerJID. Only reads memory, so it may be called on the
	// GTK main thread, some times a second.
	CallSpeaking() []string
}

// CallGestureService sends what others see beside our picture.
type CallGestureService interface {
	SendCallReaction(callID, emoji string) error
	RaiseCallHand(callID string, raised bool) error
}

// CallScreenService shares our screen in the current call.
type CallScreenService interface {
	// SetCallScreen starts or stops sharing. The system asks the user what to
	// share; it returns once that is answered (ErrNotAllowed: they said no) and
	// the picture goes out, or cannot (ErrUnsupported: not on this system).
	SetCallScreen(callID string, on bool) error
}

// Camera is a camera of this computer.
type Camera struct {
	ID, Name string
}

// CameraService chooses the camera for calls.
type CameraService interface {
	ListCameras(ctx context.Context) ([]Camera, error)
	// CallCamera is the ID of the chosen camera, "" for the first one. Only
	// reads memory.
	CallCamera() string
	// SetCallCameraDevice chooses the camera, also for later calls. One that is
	// on is switched.
	SetCallCameraDevice(id string) error
}

// CallOwnVideoService shows the user what their own camera films in a call.
type CallOwnVideoService interface {
	// CallOwnVideo returns the newest picture of our camera, not mirrored, and
	// its number, 0 while there is none (the camera is off or opening, or the
	// screen is shared). Only reads memory, so it may be called on the GTK main
	// thread.
	CallOwnVideo() (VideoFrame, uint64)
}

// ErrCallLinkInvalid: that is no call link, or WhatsApp does not know it (any
// more).
var ErrCallLinkInvalid = errors.New("not a valid call link")

// CallLinkInfo is what WhatsApp says about a call link before one joins.
type CallLinkInfo struct {
	URL      string
	Video    bool
	Creator  string // name or number, "" when not known
	Approval bool   // somebody in the call has to let us in
}

// CallLinkService makes and follows links that anybody can join a call with. A
// call that was joined is an ordinary Call with Group set, at first perhaps in
// CallStateWaitingRoom.
type CallLinkService interface {
	CreateCallLink(ctx context.Context, video bool) (url string, err error)
	CallLinkInfo(ctx context.Context, url string) (CallLinkInfo, error)
	JoinCallLink(ctx context.Context, url string) error
	// AdmitToCall lets somebody in Call.Waiting (CallPerson.ID) in, or not.
	AdmitToCall(ctx context.Context, callID, personID string, admit bool) error
}
