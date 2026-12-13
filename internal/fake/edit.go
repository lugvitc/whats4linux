package fake

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

var (
	_ model.MessageEditor = (*Backend)(nil)
	_ model.ServerClock   = (*Backend)(nil)
)

// editServerWindow is how long the "server" accepts edits (WhatsApp's 20
// minutes; the UI offers Edit for view.EditWindow).
const editServerWindow = 20 * time.Minute

// ServerNow is the fake's clock (model.ServerClock).
func (b *Backend) ServerNow() time.Time { return b.opts.Now() }

// FailEdits makes every following EditMessage fail with err after its
// optimistic update (nil = edits succeed again), like a send that fails.
// An err matching model.ErrUnconfirmed keeps the new text (an unknown
// outcome); any other restores the old one.
func (b *Backend) FailEdits(err error) {
	b.mu.Lock()
	b.editErr = err
	b.mu.Unlock()
}

// EditMessage replaces the text of our message (model.MessageEditor) with
// the rules of the real backend: view.CanEdit except the window, which is
// the server's 20 minutes (model.ErrExpired). EventMessageUpdate follows;
// with FailEdits set, a second one restores the old text and the error is
// returned.
func (b *Backend) EditMessage(ctx context.Context, chatID, messageID, markup string) (model.Message, error) {
	if err := ctx.Err(); err != nil {
		return model.Message{}, err
	}
	if !utf8.ValidString(markup) || strings.TrimSpace(markup) == "" || len(markup) > maxTextBytes {
		return model.Message{}, fmt.Errorf("fake: edit of %d bytes: %w", len(markup), model.ErrInvalid)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	chat, err := b.chatLocked(chatID)
	if err != nil {
		return model.Message{}, err
	}
	i, err := b.msgIndexLocked(chatID, messageID)
	if err != nil {
		return model.Message{}, err
	}
	old := b.msgs[chatID][i]
	if !view.CanEdit(old, *chat, false, old.At) {
		return model.Message{}, fmt.Errorf("fake: edit %s: %w", messageID, model.ErrNotAllowed)
	}
	if b.opts.Now().Sub(old.At) >= editServerWindow {
		return model.Message{}, fmt.Errorf("fake: edit %s: %w", messageID, model.ErrExpired)
	}
	text, ents, err := parseMarkupWith(markup, false, b.mentionJIDsLocked(chatID, markup))
	if err != nil {
		return model.Message{}, fmt.Errorf("%w: %w", model.ErrInvalid, err)
	}
	m := &b.msgs[chatID][i]
	// An edit drops the preview and the business card (like the store).
	m.Text, m.Entities, m.Edited, m.LinkPreview, m.Card = text, ents, true, nil, nil
	edited := *m
	b.emitUpdateLocked(chatID, edited)
	if b.editErr != nil && !errors.Is(b.editErr, model.ErrUnconfirmed) {
		m.Text, m.Entities, m.Edited, m.LinkPreview, m.Card = old.Text, old.Entities, old.Edited, old.LinkPreview, old.Card
		b.emitUpdateLocked(chatID, *m)
		return old, fmt.Errorf("fake: edit: %w", b.editErr)
	}
	editErr := b.editErr
	if last := len(b.msgs[chatID]) - 1; last == i {
		applyLast(chat, edited)
		cp := *chat
		b.emitLocked(model.Event{Type: model.EventChatUpdate, ChatID: chatID, Chat: &cp})
	}
	if editErr != nil {
		return edited, fmt.Errorf("fake: edit: %w", editErr)
	}
	return edited, nil
}

// emitUpdateLocked publishes m as an EventMessageUpdate. Caller holds b.mu.
func (b *Backend) emitUpdateLocked(chatID string, m model.Message) {
	cp := m
	b.emitLocked(model.Event{Type: model.EventMessageUpdate, ChatID: chatID, MessageIDs: []string{m.ID}, Message: &cp})
}
