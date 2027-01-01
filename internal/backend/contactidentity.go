package backend

import (
	"context"

	"github.com/lugvitc/whats4linux/internal/model"
)

var _ model.ContactIdentityService = (*Backend)(nil)

// ContactIdentity returns a user's locally stored identity: the saved
// address book name (full name, else first name), the push name (else the
// business name as its fallback) and the phone number. It reads the local
// contact store only, never the network. Errors: model.ErrInvalid for
// anything but a phone-number or LID user JID; unknown valid user JIDs
// return zero names and a nil error. Performs disk I/O; never call it on
// the GTK main thread. No events follow.
func (b *Backend) ContactIdentity(ctx context.Context, jid string) (model.ContactIdentity, error) {
	j, err := parseUserJID(jid)
	if err != nil {
		return model.ContactIdentity{}, err
	}
	ctx, done, err := b.op(ctx)
	if err != nil {
		return model.ContactIdentity{}, err
	}
	defer done()
	c, _ := b.contactRecord(j)
	name := c.FullName
	if blankName(name) {
		name = c.FirstName
	}
	if blankName(name) {
		name = ""
	} else {
		name = validUTF8(name)
	}
	push := c.PushName
	if blankName(push) {
		push = ""
	} else {
		push = validUTF8(push)
	}
	return model.ContactIdentity{Name: name, PushName: push, Phone: c.Phone}, ctx.Err()
}
