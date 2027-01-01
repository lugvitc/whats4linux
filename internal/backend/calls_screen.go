package backend

import (
	"errors"
	"fmt"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/screencast"
	"github.com/lugvitc/whats4linux/internal/voip"
)

var (
	_ model.CallScreenService      = (*Backend)(nil)
	_ model.CallWholeScreenService = (*Backend)(nil)
)

// SetCallScreen implements model.CallScreenService.
func (b *Backend) SetCallScreen(callID string, on bool) error {
	return b.setCallScreen(callID, on, false)
}

// ShareWholeScreen implements model.CallWholeScreenService.
func (b *Backend) ShareWholeScreen(callID string) error { return b.setCallScreen(callID, true, true) }

// CanShareScreen implements model.CallWholeScreenService.
func (b *Backend) CanShareScreen() bool { return screencast.Possible }

func (b *Backend) setCallScreen(callID string, on, agreed bool) error {
	done, opErr := b.op0()
	if opErr != nil {
		return opErr
	}
	defer done()
	v := b.vp()
	if v == nil {
		return ErrNotReady
	}
	return screenError(setScreen(v, callID, on, agreed))
}

func screenError(err error) error {
	switch {
	case errors.Is(err, screencast.ErrDeclined), errors.Is(err, voip.ErrShareStopped):
		return fmt.Errorf("%w (%w)", model.ErrScreenCancelled, err)
	case errors.Is(err, screencast.ErrNoPlugin):
		return fmt.Errorf("%w (%w)", model.ErrScreenPlugin, err)
	case errors.Is(err, screencast.ErrUnsupported):
		return fmt.Errorf("%w (%w)", model.ErrUnsupported, err)
	case errors.Is(err, screencast.ErrAskUser):
		return model.ErrAskForScreen
	}
	return cameraError(err)
}
