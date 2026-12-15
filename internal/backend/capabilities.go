package backend

import (
	"context"
	"errors"
	"slices"

	"go.mau.fi/whatsmeow/types"

	"github.com/lugvitc/whats4linux/internal/model"
)

var (
	_ model.GroupMembers  = (*Backend)(nil)
	_ model.TypingSender  = (*Backend)(nil)
	_ model.LinkPreviewer = (*Backend)(nil) // media.go
	_ model.ChannelLister = (*Backend)(nil) // chats.go
)

// GroupMembers shares a live roster with mentions, receipts and group actions.
func (b *Backend) GroupMembers(ctx context.Context, chatID string) ([]model.Member, error) {
	ctx, done, err := b.op(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	j, err := parseGroupJID(chatID)
	if err != nil {
		return nil, err
	}
	id := j.String()
	s := b.cur()
	prev, had := b.cachedRoster(id)
	r, err := b.roster(ctx, id, rosterMaxAge)
	if ctx.Err() == nil && b.cur() == s {
		if errors.Is(err, model.ErrNotFound) || (err == nil && (!had || !prev.FetchedAt.Equal(r.FetchedAt))) {
			b.saveSuggestions(id, r)
		}
	}
	if err != nil {
		return nil, err
	}
	return slices.Clone(r.Members), nil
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
