package fake

import (
	"context"
	"fmt"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
)

var _ model.BusinessReplier = (*Backend)(nil)

// SendBusinessReply answers a reply action of a stored business card like
// the real backend: the arguments are checked (model.CheckBusinessReply),
// the card message is looked up in chatID (ErrNotFound), and the stored
// card decides what is sent (model.BusinessReplyAction: ErrNotAllowed for
// our own or a deleted card, ErrInvalid for anything but that reply
// action; ErrNotAllowed in a chat that takes no replies: a channel,
// status, a broadcast list or a community's parent group). The reply is a text message quoting the card
// (model.ReplyText), echoed as EventNewMessage. Offline it fails with an
// error matching model.ErrOffline.
func (b *Backend) SendBusinessReply(ctx context.Context, chatID, messageID string, action int, actionID string) (model.Message, error) {
	if err := ctx.Err(); err != nil {
		return model.Message{}, err
	}
	if err := model.CheckBusinessReply(chatID, messageID, action, actionID); err != nil {
		return model.Message{}, err
	}
	if err := model.BusinessReplyChat(chatID); err != nil {
		return model.Message{}, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.netLocked(); err != nil {
		return model.Message{}, err
	}
	if c, err := b.chatLocked(chatID); err == nil && (c.IsParent || c.Kind == model.ChatCommunity) {
		return model.Message{}, fmt.Errorf("%w: business reply in a community's parent group", model.ErrNotAllowed)
	}
	i, err := b.msgIndexLocked(chatID, messageID)
	if err != nil {
		return model.Message{}, err
	}
	card := b.msgs[chatID][i]
	a, err := model.BusinessReplyAction(card, action, actionID)
	if err != nil {
		return model.Message{}, err
	}
	text, ents := textfmt.Parse(model.ReplyText(card.Card.Format, a), nil)
	return b.sendLocked(chatID, model.SendOptions{QuotedID: messageID}, true, func(m *model.Message) {
		m.Kind, m.Text, m.Entities = model.KindText, text, ents
	})
}
