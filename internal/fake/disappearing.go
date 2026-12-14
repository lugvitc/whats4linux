package fake

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

var _ model.DisappearingSetter = (*Backend)(nil)

// Disappearing timers live beside Backend (this file must not change the
// shared Backend struct): per backend, chat JID → timer. Lock order: b.mu,
// then timersMu.
var (
	timersMu sync.Mutex
	timers   = map[*Backend]map[string]time.Duration{}
)

// SetDisappearingTimer sets a chat's disappearing-messages timer
// (model.DisappearingSetter). Groups and community chats publish
// EventGroupUpdate (Group nil: GroupDetails has the details), direct chats
// EventChatUpdate with a copy of the chat. Channels and broadcast lists are
// ErrUnsupported; the fake lets every member change group settings.
func (b *Backend) SetDisappearingTimer(ctx context.Context, chatID string, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := model.CheckDisappearingTimer(d); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return ErrClosed
	}
	chat, ok := b.chats[chatID]
	if !ok {
		return fmt.Errorf("%w: chat %q", model.ErrNotFound, chatID)
	}
	var ev model.Event
	switch chat.Kind {
	case model.ChatDirect:
		cp := *chat
		ev = model.Event{Type: model.EventChatUpdate, ChatID: chatID, Chat: &cp}
	case model.ChatGroup, model.ChatCommunity:
		ev = model.Event{Type: model.EventGroupUpdate, ChatID: chatID}
	default:
		return fmt.Errorf("%w: disappearing messages in chat kind %d", model.ErrUnsupported, chat.Kind)
	}
	timersMu.Lock()
	m := timers[b]
	if m == nil {
		m = map[string]time.Duration{}
		timers[b] = m
	}
	if d == 0 {
		delete(m, chatID)
	} else {
		m[chatID] = d
	}
	timersMu.Unlock()
	b.emitLocked(ev)
	return nil
}

// disappearingTimer returns a chat's timer (0 = off) for the fake's
// GroupDetails / ContactDetails (GroupInfo/ContactInfo.DisappearingTimer).
func (b *Backend) disappearingTimer(chatID string) time.Duration {
	timersMu.Lock()
	defer timersMu.Unlock()
	return timers[b][chatID]
}
