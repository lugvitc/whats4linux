package fake

import (
	"context"
	"fmt"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

var _ model.MessageForwarder = (*Backend)(nil)

// ForwardMessage sends a copy of a message to 1..model.MaxForwardChats
// chats (model.MessageForwarder) with the real backend's rules
// (view.CanForward; a message forwarded many times goes to one chat; the
// forwarding score rises by one except for our own originals). Each copy
// is a pending own message echoed as EventNewMessage, like a send.
func (b *Backend) ForwardMessage(ctx context.Context, chatID, messageID string, toChatIDs []string) ([]model.Message, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(toChatIDs) == 0 || len(toChatIDs) > model.MaxForwardChats {
		return nil, fmt.Errorf("fake: forward to %d chats: %w", len(toChatIDs), model.ErrInvalid)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	i, err := b.msgIndexLocked(chatID, messageID)
	if err != nil {
		return nil, err
	}
	src := b.msgs[chatID][i]
	if !view.CanForward(src) {
		return nil, fmt.Errorf("fake: forward %s: %w", messageID, model.ErrNotAllowed)
	}
	if len(toChatIDs) > 1 && src.ForwardingScore >= model.ForwardedManyScore {
		return nil, fmt.Errorf("fake: forward %s to %d chats: %w", messageID, len(toChatIDs), model.ErrNotAllowed)
	}
	seen := map[string]bool{}
	for _, to := range toChatIDs {
		chat, err := b.chatLocked(to)
		if err != nil {
			return nil, err
		}
		if chat.Kind != model.ChatDirect && chat.Kind != model.ChatGroup {
			return nil, fmt.Errorf("fake: forward to %s: %w", to, model.ErrNotAllowed)
		}
		if seen[to] {
			return nil, fmt.Errorf("fake: duplicate forward target %s: %w", to, model.ErrInvalid)
		}
		seen[to] = true
	}
	score := 0 // our own original: no label
	if !src.FromMe || src.Forwarded || src.ForwardingScore > 0 {
		prev := src.ForwardingScore
		if src.Forwarded {
			prev = max(prev, 1)
		}
		score = prev + 1
	}
	out := make([]model.Message, 0, len(toChatIDs))
	for _, to := range toChatIDs {
		m, err := b.sendLocked(to, model.SendOptions{}, true, func(m *model.Message) {
			m.Kind, m.Text, m.Entities, m.FileName = src.Kind, src.Text, src.Entities, src.FileName
			m.Media, m.Contact = src.Media, src.Contact
			m.Forwarded, m.ForwardingScore = score > 0, score
		})
		if err != nil {
			return out, err
		}
		out = append(out, m)
	}
	return out, nil
}
