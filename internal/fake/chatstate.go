package fake

import (
	"context"
	"fmt"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// ToggleChatPin pins or unpins a chat and publishes EventChatUpdate, like
// the real backend.
func (b *Backend) ToggleChatPin(ctx context.Context, chatID string, pinned bool) error {
	return b.updateChat(ctx, chatID, func(c *model.Chat) {
		c.Pinned, c.PinnedAt = pinned, time.Time{}
		if pinned {
			c.PinnedAt = b.opts.Now()
		}
	})
}

// ToggleChatArchive archives or unarchives a chat and publishes
// EventChatUpdate.
func (b *Backend) ToggleChatArchive(ctx context.Context, chatID string, archived bool) error {
	return b.updateChat(ctx, chatID, func(c *model.Chat) { c.Archived = archived })
}

// ToggleChatMute mutes (forever) or unmutes a chat and publishes
// EventChatMuted.
func (b *Backend) ToggleChatMute(ctx context.Context, chatID string, muted bool) error {
	return b.mute(ctx, chatID, muted, time.Time{})
}

// MuteChatFor mutes a chat until a time (zero = forever) and publishes
// EventChatMuted, like the real backend (model.TimedMuter). An end that
// has already passed is refused.
func (b *Backend) MuteChatFor(ctx context.Context, chatID string, until time.Time) error {
	if !until.IsZero() && !until.After(b.opts.Now()) {
		return fmt.Errorf("fake: mute end %v has passed", until)
	}
	return b.mute(ctx, chatID, true, until)
}

var _ model.TimedMuter = (*Backend)(nil)

func (b *Backend) mute(ctx context.Context, chatID string, muted bool, until time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	chat, err := b.chatLocked(chatID)
	if err != nil {
		return err
	}
	chat.Muted, chat.MutedUntil = muted, until
	cp := *chat
	b.emitLocked(model.Event{Type: model.EventChatMuted, ChatID: chatID, Muted: muted, Chat: &cp})
	return nil
}

func (b *Backend) updateChat(ctx context.Context, chatID string, f func(*model.Chat)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	chat, err := b.chatLocked(chatID)
	if err != nil {
		return err
	}
	f(chat)
	cp := *chat
	b.emitLocked(model.Event{Type: model.EventChatUpdate, ChatID: chatID, Chat: &cp})
	return nil
}

// chatLocked returns the stored chat. Caller holds b.mu.
func (b *Backend) chatLocked(chatID string) (*model.Chat, error) {
	if b.closed {
		return nil, ErrClosed
	}
	chat, ok := b.chats[chatID]
	if !ok {
		return nil, fmt.Errorf("fake: unknown chat %q", chatID)
	}
	return chat, nil
}
