package model

// How many people's pictures of a group call are made at once: on the call
// card, and at most.
const (
	CallPicturesCard = 4
	MaxCallPictures  = 9
)

// CallPicturesService is what a larger view of a group call needs. Optional,
// like the capabilities in capabilities_call_controls.go.
type CallPicturesService interface {
	// SetCallPictures has the pictures of up to max people made, 1 to
	// MaxCallPictures, in the call callID only: a call begins with
	// CallPicturesCard. Whoever has a picture keeps it as long as there is room;
	// CallPerson.VideoWaits says who has none. It does device I/O, so never call
	// it on the GTK main thread; without a call its error matches ErrNotAllowed.
	SetCallPictures(callID string, max int) error
}
