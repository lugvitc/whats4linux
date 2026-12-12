package backend

import (
	"context"
	"errors"
	"fmt"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"go.mau.fi/whatsmeow/types"
)

// ReportChat would report a contact or group to WhatsApp. whatsmeow offers
// no report API and the client deliberately sends no undocumented report
// query (user decision), so after validating chatID it always returns an
// error wrapping model.ErrUnsupported; the UI still performs the "also
// block" / "also exit group" choices itself. Errors: model.ErrInvalid for
// anything but a user or group JID (newsletters, broadcast lists, garbage,
// empty or oversized input), model.ErrNotFound for chats that are not
// stored, ErrClosed/ErrNotReady and context errors. Disk I/O only; never
// call it on the GTK main thread.
func (b *Backend) ReportChat(ctx context.Context, chatID string) error {
	_, done, err := b.op(ctx)
	if err != nil {
		return err
	}
	defer done()
	if chatID == "" || len(chatID) > maxBlockJIDLen {
		return fmt.Errorf("%w: chat JID of %d bytes", model.ErrInvalid, len(chatID))
	}
	j, err := parseJID(chatID)
	if err != nil {
		return fmt.Errorf("%w: %v", model.ErrInvalid, err)
	}
	if j.User == "" {
		return fmt.Errorf("%w: %q cannot be reported", model.ErrInvalid, chatID)
	}
	switch j.Server {
	case types.DefaultUserServer, types.HiddenUserServer, types.GroupServer:
	default:
		return fmt.Errorf("%w: %q cannot be reported", model.ErrInvalid, chatID)
	}
	id := b.canon(j).String()
	if _, err := b.st().Chat(id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("%w: chat %s", model.ErrNotFound, id)
		}
		return err
	}
	return fmt.Errorf("%w: reporting chats", model.ErrUnsupported)
}
