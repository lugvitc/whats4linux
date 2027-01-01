package backend

import (
	"context"
	"errors"
	"strings"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"go.mau.fi/whatsmeow/types"
)

var _ model.ContactNamer = (*Backend)(nil)

// ContactName is the name the UI shows for jid (address book name, then
// push name, then business name) or "" when only the number is known. The UI uses it to label
// mentions and typing members. For a group it is the stored name of its chat.
// Reads local data only: the JID may be anything that a stranger wrote into
// a message. Never call it on the GTK main thread.
func (b *Backend) ContactName(ctx context.Context, jid string) (string, error) {
	if jid == "" {
		return "", nil // not ourselves: Contact("") means the own account
	}
	if j, err := types.ParseJID(jid); err == nil && j.Server == types.GroupServer {
		return b.storedGroupName(ctx, j)
	}
	c, err := b.Contact(ctx, jid)
	if err != nil {
		return "", err
	}
	// PushName already falls back to the business name (contactFor).
	return contactName(types.ContactInfo{FullName: c.FullName, FirstName: c.FirstName, PushName: c.PushName}), nil
}

// storedGroupName is the name of a group or community in our store, "" for
// one we have never been in.
func (b *Backend) storedGroupName(ctx context.Context, j types.JID) (string, error) {
	_, done, err := b.op(ctx)
	if err != nil {
		return "", err
	}
	defer done()
	c, err := b.st().Chat(j.String())
	if errors.Is(err, store.ErrNotFound) || err == nil && blankName(c.Name) {
		return "", nil
	}
	return strings.TrimSpace(c.Name), err
}
