package fake

import (
	"context"

	"github.com/lugvitc/whats4linux/internal/model"
)

var _ model.Reconnector = (*Backend)(nil)

// offlineSentinel is a sentinel that also matches model.ErrOffline (used
// through a pointer, so == comparisons keep working).
type offlineSentinel struct{ msg string }

func (e *offlineSentinel) Error() string        { return e.msg }
func (e *offlineSentinel) Is(target error) bool { return target == model.ErrOffline }

// closedSentinel is ErrClosed: a pointer sentinel that also matches
// model.ErrClosed, while keeping `err == ErrClosed` working.
type closedSentinel struct{ msg string }

func (e *closedSentinel) Error() string        { return e.msg }
func (e *closedSentinel) Is(target error) bool { return target == model.ErrClosed }

// ErrNotLoggedIn is returned by Reconnect and the M6 network services
// before a login completed (QR scenarios, after Logout). It matches
// errors.Is(err, model.ErrOffline).
var ErrNotLoggedIn error = &offlineSentinel{msg: "fake: not logged in"}

// ErrNotConnected is returned by the M6 network services (poll create and
// vote, contact card, calls, privacy save) in the "offline" scenario,
// which never connects. It matches errors.Is(err, model.ErrOffline).
var ErrNotConnected error = &offlineSentinel{msg: "fake: not connected"}

// netLocked reports whether a network operation can run: ErrClosed,
// ErrNotLoggedIn before login, ErrNotConnected in the "offline" scenario,
// else nil. Caller holds b.mu.
func (b *Backend) netLocked() error {
	switch {
	case b.closed:
		return ErrClosed
	case b.needQR:
		return ErrNotLoggedIn
	case b.opts.Scenario == "offline":
		return ErrNotConnected
	}
	return nil
}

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
