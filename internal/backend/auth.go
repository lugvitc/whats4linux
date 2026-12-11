package backend

import (
	"context"
	"fmt"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
)

// Login connects. Without a paired device it starts the QR flow and
// returns: codes arrive as EventQR, the outcome as EventStatus
// (logged_in / timeout / error). With a paired device it connects and
// publishes EventStatus logged_in. Calling it again restarts a QR flow.
func (b *Backend) Login(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	b.loginMu.Lock()
	defer b.loginMu.Unlock()
	if b.isClosing() {
		return ErrClosed
	}
	client := b.client
	if client == nil {
		return ErrNotReady
	}
	if client.Store.ID == nil {
		return b.startQRLogin(client)
	}
	if !client.IsConnected() {
		if err := client.Connect(); err != nil {
			return fmt.Errorf("backend: connect: %w", err)
		}
	}
	if b.isClosing() {
		return ErrClosed
	}
	b.publish(model.Event{Type: model.EventStatus, Status: model.LoginLoggedIn})
	return nil
}

func (b *Backend) startQRLogin(client *whatsmeow.Client) error {
	b.lifecycleMu.Lock()
	if b.loginCancel != nil {
		b.loginCancel()
	}
	loginCtx, cancel := context.WithCancel(b.ctx)
	b.loginCancel = cancel
	b.lifecycleMu.Unlock()

	qrChan, err := client.GetQRChannel(loginCtx)
	if err != nil {
		cancel()
		return fmt.Errorf("backend: QR login channel: %w", err)
	}
	if err := client.Connect(); err != nil {
		cancel()
		return fmt.Errorf("backend: connect: %w", err)
	}
	if !b.startBackground(func() { b.consumeQR(loginCtx, cancel, qrChan) }) {
		cancel()
		return ErrClosed
	}
	return nil
}

// consumeQR forwards QR channel items as events until the flow ends.
func (b *Backend) consumeQR(ctx context.Context, cancel context.CancelFunc, ch <-chan whatsmeow.QRChannelItem) {
	defer cancel()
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
func (b *Backend) Self(ctx context.Context) (model.Profile, error) {
	if err := ctx.Err(); err != nil {
		return model.Profile{}, err
	}
	client, err := b.loggedIn()
	if err != nil {
		return model.Profile{}, err
	}
	return model.Profile{JID: b.canon(client.Store.GetJID()).String(), Name: client.Store.PushName}, nil
}

// ownJID is our canonical phone-number JID ("" when not logged in).
func (b *Backend) ownJID() string {
	if b.client == nil || b.client.Store == nil || b.client.Store.ID == nil {
		return ""
	}
	return b.canon(b.client.Store.GetJID()).String()
}
