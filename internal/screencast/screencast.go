// Package screencast films what the user chose to show others in a call: the
// screen or a window, as H.264 access units.
//
// Nothing is filmed before the user agreed to it in this very moment. Where the
// system has a dialog for that (the desktop portal), it asks and we get only
// what was picked; elsewhere the caller asks and says so (Choose).
package screencast

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// The picture. A call's video path is made for a camera, so these are the most
// that the usual profile and level of a call (constrained baseline, 3.1) take,
// at few pictures a second: a screen has to be sharp rather than smooth.
const (
	FPS      = 10
	longSide = 1280
	wideSide = 720
	// FrameDuration is how long each access unit is shown.
	FrameDuration = time.Second / FPS
)

var (
	// ErrUnsupported: this system cannot film the screen. The log says what is
	// missing.
	ErrUnsupported = errors.New("the screen cannot be shared on this system")
	// ErrNoPlugin is the ErrUnsupported that the user can do something about.
	ErrNoPlugin = fmt.Errorf("%w: GStreamer has no pipewiresrc", ErrUnsupported)
	// ErrAskUser: the system has no dialog of its own. Ask the user whether
	// the whole screen may be shown, then call Choose again.
	ErrAskUser = errors.New("the user has to agree to show the whole screen")
	// ErrDeclined: the user closed the system's dialog without choosing.
	ErrDeclined = errors.New("nothing was chosen to share")
	// ErrEnded: the user stopped it in the system's own controls, the window
	// was closed, or the system's part of it broke.
	ErrEnded = errors.New("the system ended the screen share")
)

// Source is what the user chose to show, until Close.
type Source struct {
	open  func(context.Context) (*Capture, error)
	ended <-chan struct{}
	close func()
	once  sync.Once
}

// Open starts filming, once. The Capture ends with ctx or its own Close.
func (s *Source) Open(ctx context.Context) (*Capture, error) { return s.open(ctx) }

// Ended is closed when the system takes the permission back.
func (s *Source) Ended() <-chan struct{} { return s.ended }

// Close gives the permission back. Close the Capture first.
func (s *Source) Close() {
	s.once.Do(func() {
		if s.close != nil {
			s.close()
		}
	})
}

// fit returns the size to film a screen of w×h in: never larger than it is,
// not turned, and with sides that need no padding in memory.
func fit(w, h int) (int, int) {
	if w <= 0 || h <= 0 {
		return longSide, wideSide
	}
	maxW, maxH := longSide, wideSide
	if h > w {
		maxW, maxH = maxH, maxW
	}
	fw, fh := w, h
	if fw > maxW {
		fw, fh = maxW, h*maxW/w
	}
	if fh > maxH {
		fw, fh = w*maxH/h, maxH
	}
	return max(fw&^7, 16), max(fh&^1, 16)
}
