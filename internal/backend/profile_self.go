package backend

import (
	"context"
	"fmt"
	"log/slog"

	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/types"
)

// SetPushName updates the account's push name (shown to others).
func (b *Backend) SetPushName(ctx context.Context, name string) error {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return opErr
	}
	defer done()
	client, err := b.loggedIn()
	if err != nil {
		return err
	}
	if err := client.SendAppState(ctx, appstate.BuildSettingPushName(name)); err != nil {
		return fmt.Errorf("set push name: %w", err)
	}
	slog.Info("push name updated", "len", len(name))
	return nil
}

// SetStatusMessage updates the account "About" status text.
func (b *Backend) SetStatusMessage(ctx context.Context, text string) error {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return opErr
	}
	defer done()
	client, err := b.loggedIn()
	if err != nil {
		return err
	}
	if err := client.SetStatusMessage(ctx, types.SetStatusInput{Text: &text}); err != nil {
		return fmt.Errorf("set status message: %w", err)
	}
	slog.Info("status message updated", "len", len(text))
	return nil
}
