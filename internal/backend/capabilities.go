package backend

import (
	"context"

	"go.mau.fi/whatsmeow/types"

	"github.com/lugvitc/whats4linux/internal/model"
)

var (
	_ model.GroupMembers  = (*Backend)(nil)
	_ model.TypingSender  = (*Backend)(nil)
	_ model.LinkPreviewer = (*Backend)(nil) // media.go
	_ model.ChannelLister = (*Backend)(nil) // chats.go
)

// GroupMembers returns a group's participants as model members (GroupInfo).
// Performs network I/O; never call it on the GTK main thread.
func (b *Backend) GroupMembers(ctx context.Context, chatID string) ([]model.Member, error) {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return nil, opErr
	}
	defer done()
	g, err := b.GroupInfo(ctx, chatID)
	if err != nil {
		return nil, err
	}
	return modelMembers(g.Participants), nil
}

// modelMembers converts participants; Name stays "" when only the number
// (or JID) is known.
func modelMembers(ps []GroupParticipant) []model.Member {
	out := make([]model.Member, 0, len(ps))
	for _, p := range ps {
		c := p.Contact
		name := c.DisplayName()
		if name == c.Phone || name == c.JID {
			name = ""
		}
		out = append(out, model.Member{JID: c.JID, Name: name, Phone: c.Phone, IsAdmin: p.IsAdmin})
	}
	return out
}

// SetTyping sends "composing" (typing) or "paused" text presence for a chat.
// Performs network I/O; never call it on the GTK main thread.
func (b *Backend) SetTyping(ctx context.Context, chatID string, typing bool) error {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return opErr
	}
	defer done()
	state := types.ChatPresencePaused
	if typing {
		state = types.ChatPresenceComposing
	}
	return b.SendChatPresence(ctx, chatID, state, types.ChatPresenceMediaText)
}
