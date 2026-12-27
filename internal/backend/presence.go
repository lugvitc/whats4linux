package backend

import (
	"context"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

type presenceClient interface {
	SubscribePresence(context.Context, types.JID) error
}

var _ presenceClient = waAdapter{}

func (b *Backend) subscribeActivePresence() {
	b.activeMu.RLock()
	id := b.activeChat
	b.activeMu.RUnlock()
	if id == "" {
		return
	}
	ctx, cancel := context.WithTimeout(b.ctx, 10*time.Second)
	defer cancel()
	_ = b.subscribePresence(ctx, id) // best effort, privacy settings may prevent updates
}

func (b *Backend) subscribePresence(ctx context.Context, id string) error {
	j, err := parseUserJID(id)
	if err != nil {
		return err
	}
	ctx, done, err := b.op(ctx)
	if err != nil {
		return err
	}
	defer done()
	c, err := b.loggedIn()
	if err != nil {
		return err
	}
	pc, ok := c.(presenceClient)
	if !ok {
		return model.ErrUnsupported
	}
	if b.self().has(j) {
		return nil
	}
	if blocked, _ := b.IsBlocked(ctx, id); blocked {
		return nil
	}
	if !b.isActiveChat(id) {
		return nil
	}
	return pc.SubscribePresence(ctx, j)
}

// WhatsApp can continue sending events after a chat closes. Do not
// retain a history of other contacts' presence.
func (b *Backend) handlePresence(e *events.Presence) {
	j := b.canon(e.From)
	id := j.String()
	if !b.isActiveChat(id) || b.self().has(j) {
		return
	}
	_, forms := b.blockForms(j)
	if _, blocked := b.blocks().has(forms); blocked {
		return
	}
	b.publish(model.Event{Type: model.EventPresence, ChatID: id, Online: !e.Unavailable, At: e.LastSeen})
}
