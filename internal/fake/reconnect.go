package fake

import (
	"context"
	"errors"

	"github.com/lugvitc/whats4linux/internal/model"
)

var _ model.Reconnector = (*Backend)(nil)

// ErrNotLoggedIn is returned by Reconnect before a login completed (QR
// scenarios, after Logout).
var ErrNotLoggedIn = errors.New("fake: not logged in")

// Reconnect simulates re-initializing the connection (model.Reconnector):
// EventStatus LoginConnecting, then LoginConnected, or LoginDisconnected in
// the "offline" scenario (it never connects). Errors: ctx.Err(), ErrClosed,
// ErrNotLoggedIn; nothing is emitted on error.
func (b *Backend) Reconnect(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return ErrClosed
	}
	if b.needQR {
		return ErrNotLoggedIn
	}
	b.emitLocked(model.Event{Type: model.EventStatus, Status: model.LoginConnecting})
	end := model.LoginConnected
	if b.opts.Scenario == "offline" {
		end = model.LoginDisconnected
	}
	b.emitLocked(model.Event{Type: model.EventStatus, Status: end})
	return nil
}
