package backend

import (
	"context"
	"fmt"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
)

// loginClient is the part of the whatsmeow client that Login drives
// (*whatsmeow.Client; replaced in tests).
type loginClient interface {
	GetQRChannel(ctx context.Context) (<-chan whatsmeow.QRChannelItem, error)
	// ConnectContext dials with the backend's lifetime context, so Close
	// cancels a dial in progress instead of waiting for it.
	ConnectContext(ctx context.Context) error
	IsConnected() bool
	Disconnect()
}

func (b *Backend) loginClientFor() loginClient {
	if b.loginOverride != nil {
		return b.loginOverride
	}
	return b.client
}

// Login connects. Without a paired device it starts the QR flow and
// returns: codes arrive as EventQR, the outcome as EventStatus
// (logged_in / timeout / error). While a QR flow is running, Login is a
// no-op. With a paired device it connects and publishes EventStatus
// logged_in.
//
// Performs network I/O (connect); never call it on the GTK main thread.
func (b *Backend) Login(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	b.loginMu.Lock()
	defer b.loginMu.Unlock()
	if b.isClosing() {
		return ErrClosed
	}
	if b.client == nil {
		return ErrNotReady
	}
	lc := b.loginClientFor()
	if b.client.Store.ID == nil {
		b.lifecycleMu.Lock()
		running := b.qrRunning
		b.lifecycleMu.Unlock()
		if running {
			return nil
		}
		return b.startQRLogin(lc)
	}
	if !lc.IsConnected() {
		if err := lc.ConnectContext(b.ctx); err != nil {
			return fmt.Errorf("backend: connect: %w", err)
		}
	}
	if b.isClosing() {
		return ErrClosed
	}
	b.publish(model.Event{Type: model.EventStatus, Status: model.LoginLoggedIn})
	return nil
}

func (b *Backend) startQRLogin(lc loginClient) error {
	// A socket left over from an ended flow (timeout, error) makes
	// GetQRChannel fail with ErrQRAlreadyConnected: drop it first.
	if lc.IsConnected() {
		lc.Disconnect()
	}
	loginCtx, cancel := context.WithCancel(b.ctx)
	qrChan, err := lc.GetQRChannel(loginCtx)
	if err != nil {
		cancel()
		return fmt.Errorf("backend: QR login channel: %w", err)
	}
	if err := lc.ConnectContext(b.ctx); err != nil {
		cancel()
		return fmt.Errorf("backend: connect: %w", err)
	}
	b.lifecycleMu.Lock()
	b.loginCancel, b.qrRunning = cancel, true
	b.lifecycleMu.Unlock()
	if !b.startBackground(func() { b.consumeQR(loginCtx, cancel, qrChan) }) {
		b.endQR()
		cancel()
		return ErrClosed
	}
	return nil
}

func (b *Backend) endQR() {
	b.lifecycleMu.Lock()
	b.qrRunning = false
	b.lifecycleMu.Unlock()
}

// consumeQR forwards QR channel items as events until the flow ends.
func (b *Backend) consumeQR(ctx context.Context, cancel context.CancelFunc, ch <-chan whatsmeow.QRChannelItem) {
	defer cancel()
	defer b.endQR()
	for {
		select {
		case <-ctx.Done():
			return
		case item, ok := <-ch:
			if !ok {
				return
			}
			b.publish(qrEvent(item))
		}
	}
}

// Logout unlinks this device from the account and publishes EventLoggedOut.
// Performs network I/O; never call it on the GTK main thread.
// TODO(M2): wipe local data and recreate the client so Login shows a new QR.
func (b *Backend) Logout(ctx context.Context) error {
	client, err := b.loggedIn()
	if err != nil {
		return err
	}
	if err := client.Logout(ctx); err != nil {
		return fmt.Errorf("backend: logout: %w", err)
	}
	b.publish(model.Event{Type: model.EventLoggedOut, Status: model.LoginLoggedOut})
	return nil
}

// Self returns the logged-in account (canonical phone-number JID).
// Performs disk I/O (LID lookup); never call it on the GTK main thread.
func (b *Backend) Self(ctx context.Context) (model.Profile, error) {
	if err := ctx.Err(); err != nil {
		return model.Profile{}, err
	}
	client, err := b.loggedIn()
	if err != nil {
		return model.Profile{}, err
	}
	return model.Profile{JID: b.canon(client.Store.GetJID()).String(), Name: validUTF8(client.Store.PushName)}, nil
}

// ownJID is our canonical phone-number JID ("" when not logged in).
func (b *Backend) ownJID() string {
	if b.client == nil || b.client.Store == nil || b.client.Store.ID == nil {
		return ""
	}
	return b.canon(b.client.Store.GetJID()).String()
}
