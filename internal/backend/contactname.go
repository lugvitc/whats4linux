package backend

import (
	"context"

	"github.com/lugvitc/whats4linux/internal/model"
)

var _ model.ContactNamer = (*Backend)(nil)

// ContactName is the name the UI shows for jid (address book name, then
// push name) or "" when only the number is known. The UI uses it to label
// mentions and typing members. Reads the local contact store only; never
// call it on the GTK main thread.
func (b *Backend) ContactName(ctx context.Context, jid string) (string, error) {
	if jid == "" {
		return "", nil // not ourselves: Contact("") means the own account
	}
	c, err := b.Contact(ctx, jid)
	if err != nil {
		return "", err
	}
	switch {
	case c.FullName != "":
		return c.FullName, nil
	case c.FirstName != "":
		return c.FirstName, nil
	}
	return c.PushName, nil
}
