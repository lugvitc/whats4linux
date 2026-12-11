package fake

import (
	"context"

	"github.com/lugvitc/whats4linux/internal/model"
)

var _ model.ContactNamer = (*Backend)(nil)

// ContactName returns the fixture name of jid: a direct chat's name or a
// group member's sender name; "" when unknown (and for ourselves).
func (b *Backend) ContactName(ctx context.Context, jid string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return "", ErrClosed
	}
	if jid == "" || jid == selfJID {
		return "", nil
	}
	if c, ok := b.chats[jid]; ok && c.Kind == model.ChatDirect {
		return c.Name, nil
	}
	for _, msgs := range b.msgs {
		for _, m := range msgs {
			if !m.FromMe && m.SenderID == jid && m.SenderName != "" {
				return m.SenderName, nil
			}
		}
	}
	return "", nil
}
