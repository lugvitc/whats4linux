package backend

import (
	"context"
	"fmt"

	"github.com/lugvitc/whats4linux/internal/model"
)

var _ model.Reconnector = (*Backend)(nil)

// Reconnect re-initializes the WhatsApp connection (model.Reconnector,
// React's Advanced "Re-initialize connection"): the connection supervisor
// is stopped (a dial in progress is cancelled), the socket dropped, and a
// fresh supervisor dials at once with the backoff reset. EventStatus
// follows: connecting, then connected (events.Connected) or disconnected
// with the usual retries. Being offline is not an error. ErrNotReady when
// not logged in (no paired device, or a QR flow running), ErrClosed after
// Close, ctx.Err() when ctx ends first. Network I/O; never call it on the
// GTK main thread.
func (b *Backend) Reconnect(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if b.isClosing() {
		return ErrClosed
	}
	// loginMu before op: a Logout holds loginMu while it drains the
	// operations, so taking it inside an operation would deadlock.
	b.loginMu.Lock()
	defer b.loginMu.Unlock()
	_, done, err := b.op(ctx)
	if err != nil {
		return err
	}
	defer done()
	s := b.cur()
	c := s.wa
	if c == nil || c.DeviceStore().ID == nil {
		return fmt.Errorf("%w: not logged in", ErrNotReady)
	}
	b.lifecycleMu.Lock()
	qr := b.qrRunning
	b.lifecycleMu.Unlock()
	if qr {
		return fmt.Errorf("%w: pairing in progress", ErrNotReady)
	}
	b.stopSupervisor() // also resets the backoff and the published status
	c.Disconnect()     // a local disconnect: no events.Disconnected follows
	if !b.startSupervisor(s, true) && b.isClosing() {
		return ErrClosed
	}
	return nil
}
