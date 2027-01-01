package fake

import (
	"context"

	"github.com/lugvitc/whats4linux/internal/model"
)

var _ model.ContactNamer = (*Backend)(nil)

// ContactName returns the fixture name of jid: a chat's name or a group
// member's sender name, then the scenario's address book; "" when
// unknown (and for ourselves).
func (b *Backend) ContactName(ctx context.Context, jid string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return "", ErrClosed
	}
	return b.contactNameLocked(jid), nil
}

// contactNameLocked is ContactName without checks. Caller holds b.mu.
func (b *Backend) contactNameLocked(jid string) string {
	if jid == "" || jid == selfJID {
		return ""
	}
	if c, ok := b.chats[jid]; ok && (c.Kind == model.ChatDirect || c.Kind == model.ChatGroup) {
		return c.Name
	}
	for _, msgs := range b.msgs {
		for _, m := range msgs {
			if !m.FromMe && m.SenderID == jid && m.SenderName != "" {
				return m.SenderName
			}
		}
	}
	return b.x.names[jid]
}
