package model

import (
	"errors"
	"fmt"
)

// What SetCallScreen says beyond ErrNotAllowed and ErrUnsupported.
var (
	// ErrScreenCancelled is the ErrNotAllowed that is no news to the user:
	// they picked nothing to share, or stopped sharing before it began.
	ErrScreenCancelled = fmt.Errorf("%w: the user did not want to share anything", ErrNotAllowed)
	// ErrScreenPlugin is the ErrUnsupported that the user can change.
	ErrScreenPlugin = fmt.Errorf("%w: the PipeWire plugin for GStreamer is not installed", ErrUnsupported)
	// ErrAskForScreen: the system asks nobody. The UI has to, and then calls
	// ShareWholeScreen.
	ErrAskForScreen = errors.New("the user has to agree to share the whole screen")
)

// CallWholeScreenService is what a CallScreenService may offer besides, for the
// systems without a dialog of their own.
type CallWholeScreenService interface {
	// CanShareScreen: SetCallScreen may work on this system. Only reads
	// memory.
	CanShareScreen() bool
	// ShareWholeScreen is SetCallScreen(callID, true) after the user agreed, in
	// our own dialog, that the others see the whole screen.
	ShareWholeScreen(callID string) error
}
