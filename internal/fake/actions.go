package fake

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/model"
)

var (
	_ model.MessageActions = (*Backend)(nil)
	_ model.LinkPreviewer  = (*Backend)(nil)
)

const (
	pinDuration   = 7 * day        // WhatsApp's default pin duration
	maxPins       = 3              // active pins per chat; a fourth replaces the oldest
	revokeWindow  = 48 * time.Hour // the fake's "delete for everyone" limit
	maxEmojiBytes = 64             // longest accepted reaction (ZWJ sequences included)
)

// SendTextWith is SendText with options: a reply carries ReplyToID,
// ReplyToSender and Quote. The pending message is echoed as EventNewMessage.
func (b *Backend) SendTextWith(ctx context.Context, chatID, markup string, opts model.SendOptions) (model.Message, error) {
	return b.sendText(ctx, chatID, markup, opts, true)
}

// React sets our reaction to a message ("" removes it): our entry keeps
// its position when changed. EventReaction follows.
func (b *Backend) React(ctx context.Context, chatID, messageID, emoji string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(emoji) > maxEmojiBytes || !utf8.ValidString(emoji) || strings.TrimSpace(emoji) != emoji {
		return fmt.Errorf("fake: reaction %q: %w", emoji, model.ErrInvalid)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	i, err := b.msgIndexLocked(chatID, messageID)
	if err != nil {
		return err
	}
	m := &b.msgs[chatID][i]
	if m.Deleted {
		return fmt.Errorf("fake: react to a deleted message: %w", model.ErrNotAllowed)
	}
	var items []model.Reaction
	if m.Reactions != nil {
		items = make([]model.Reaction, 0, len(m.Reactions.Items)+1)
		items = append(items, m.Reactions.Items...)
	}
	pos := slices.IndexFunc(items, func(r model.Reaction) bool { return r.SenderID == selfJID })
	switch {
	case emoji == "" && pos >= 0:
		items = slices.Delete(items, pos, pos+1)
	case emoji == "":
	case pos >= 0:
		items[pos].Emoji = emoji
	default:
		items = append(items, model.Reaction{SenderID: selfJID, Emoji: emoji, FromMe: true})
	}
	m.Reactions = &model.ReactionSet{Items: items}
	b.emitLocked(model.Event{Type: model.EventReaction, ChatID: chatID, MessageIDs: []string{messageID}, SenderID: selfJID, Emoji: emoji})
	return nil
}

// PinMessage pins a message for everyone for 7 days (re-pinning refreshes
// it; a fourth pin replaces the oldest) or unpins it (a no-op when not
// pinned). EventPinsChanged follows.
func (b *Backend) PinMessage(ctx context.Context, chatID, messageID string, pin bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	i, err := b.msgIndexLocked(chatID, messageID)
	if err != nil {
		return err
	}
	m := b.msgs[chatID][i]
	if pin && m.Deleted {
		return fmt.Errorf("fake: pin a deleted message: %w", model.ErrNotAllowed)
	}
	now := b.opts.Now()
	pins := slices.DeleteFunc(b.activePinsLocked(chatID, now), func(p model.PinnedMessage) bool { return p.MessageID == messageID })
	if pin {
		pins = append(pins, model.PinnedMessage{
			MessageID: messageID, SenderID: selfJID, PinnedAt: now, ExpiresAt: now.Add(pinDuration),
			Kind: m.Kind, Text: m.Text, Entities: m.Entities,
		})
		if len(pins) > maxPins {
			pins = pins[len(pins)-maxPins:]
		}
	}
	b.x.pins[chatID] = pins
	b.emitLocked(model.Event{Type: model.EventPinsChanged, ChatID: chatID})
	return nil
}

// activePinsLocked returns a new slice of chatID's unexpired pins, oldest
// pin first. Caller holds b.mu.
func (b *Backend) activePinsLocked(chatID string, now time.Time) []model.PinnedMessage {
	var out []model.PinnedMessage
	for _, p := range b.x.pins[chatID] {
		if p.ExpiresAt.IsZero() || p.ExpiresAt.After(now) {
			out = append(out, p)
		}
	}
	slices.SortStableFunc(out, func(a, c model.PinnedMessage) int { return a.PinnedAt.Compare(c.PinnedAt) })
	return out
}

// ListPinned returns the chat's active pins, oldest pin first.
func (b *Backend) ListPinned(ctx context.Context, chatID string) ([]model.PinnedMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, ErrClosed
	}
	if _, ok := b.msgs[chatID]; !ok {
		return nil, errUnknownChat(chatID)
	}
	return b.activePinsLocked(chatID, b.opts.Now()), nil
}

// DeleteForMe removes messages from the chat (all or nothing: an unknown
// ID fails with ErrNotFound). EventMessageRemoved follows, and
// EventChatUpdate when the chat's newest message changed.
func (b *Backend) DeleteForMe(ctx context.Context, chatID string, messageIDs []string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return ErrClosed
	}
	msgs, ok := b.msgs[chatID]
	if !ok {
		return errUnknownChat(chatID)
	}
	drop := map[string]bool{}
	var ids []string
	for _, id := range messageIDs {
		if drop[id] {
			continue
		}
		if !slices.ContainsFunc(msgs, func(m model.Message) bool { return m.ID == id }) {
			return errUnknownMessage(chatID, id)
		}
		drop[id] = true
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return nil
	}
	lastID := msgs[len(msgs)-1].ID
	kept := make([]model.Message, 0, len(msgs)-len(ids))
	for _, m := range msgs {
		if !drop[m.ID] {
			kept = append(kept, m)
		}
	}
	b.msgs[chatID] = kept
	for _, id := range ids {
		b.forgetLocked(msgKey{chatID, id})
	}
	b.x.pins[chatID] = slices.DeleteFunc(slices.Clone(b.x.pins[chatID]), func(p model.PinnedMessage) bool { return drop[p.MessageID] })
	b.emitLocked(model.Event{Type: model.EventMessageRemoved, ChatID: chatID, MessageIDs: ids})
	if drop[lastID] {
		b.refreshSummaryLocked(chatID)
	}
	return nil
}

// forgetLocked drops the per-message capability state of k.
func (b *Backend) forgetLocked(k msgKey) {
	delete(b.x.receipts, k)
	delete(b.x.mediaSrc, k)
	delete(b.x.failOnce, k)
}

// refreshSummaryLocked recomputes a listed chat's summary from its newest
// message and emits EventChatUpdate. Caller holds b.mu.
func (b *Backend) refreshSummaryLocked(chatID string) {
	chat, ok := b.chats[chatID]
	if !ok {
		return
	}
	if msgs := b.msgs[chatID]; len(msgs) > 0 {
		applyLast(chat, msgs[len(msgs)-1])
	} else {
		chat.LastMessage, chat.LastEntities, chat.LastKind = "", nil, model.KindText
		chat.LastSender, chat.LastFromMe = "", false
	}
	cp := *chat
	b.emitLocked(model.Event{Type: model.EventChatUpdate, ChatID: chatID, Chat: &cp})
}

// Revoke deletes a message for everyone: ours, or anyone's in a group
// where we are admin (ErrNotAllowed otherwise), within 48 h (ErrExpired).
// Revoking a deleted message is a no-op. EventMessageDeleted follows.
func (b *Backend) Revoke(ctx context.Context, chatID, messageID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	i, err := b.msgIndexLocked(chatID, messageID)
	if err != nil {
		return err
	}
	msgs := b.msgs[chatID]
	m := &msgs[i]
	if m.Deleted {
		return nil
	}
	if !m.FromMe && !b.selfAdminLocked(chatID) {
		return fmt.Errorf("fake: revoke someone else's message: %w", model.ErrNotAllowed)
	}
	if b.opts.Now().Sub(m.At) > revokeWindow {
		return fmt.Errorf("fake: revoke after %v: %w", revokeWindow, model.ErrExpired)
	}
	*m = model.Message{
		ID: m.ID, ChatID: m.ChatID, SenderID: m.SenderID, SenderName: m.SenderName, FromMe: m.FromMe,
		At: m.At, Kind: model.KindDeleted, Status: m.Status, Deleted: true,
	}
	b.forgetLocked(msgKey{chatID, messageID})
	b.x.pins[chatID] = slices.DeleteFunc(slices.Clone(b.x.pins[chatID]), func(p model.PinnedMessage) bool { return p.MessageID == messageID })
	b.emitLocked(model.Event{Type: model.EventMessageDeleted, ChatID: chatID, MessageIDs: []string{messageID}})
	if i == len(msgs)-1 {
		b.refreshSummaryLocked(chatID)
	}
	return nil
}

// selfAdminLocked reports whether we are an admin of group chatID.
func (b *Backend) selfAdminLocked(chatID string) bool {
	for _, mb := range b.members[chatID] {
		if mb.JID == selfJID {
			return mb.IsAdmin
		}
	}
	return false
}

// MessageInfoOf reports the delivery state of a message we sent: group
// messages list every other member (fixture receipts, or derived from the
// aggregate status), direct messages have nil Recipients.
func (b *Backend) MessageInfoOf(ctx context.Context, chatID, messageID string) (model.MessageInfo, error) {
	if err := ctx.Err(); err != nil {
		return model.MessageInfo{}, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	i, err := b.msgIndexLocked(chatID, messageID)
	if err != nil {
		return model.MessageInfo{}, err
	}
	m := b.msgs[chatID][i]
	if !m.FromMe {
		return model.MessageInfo{}, fmt.Errorf("fake: info of a message we did not send: %w", model.ErrNotAllowed)
	}
	info := model.MessageInfo{ChatID: chatID, MessageID: messageID, SentAt: m.At, Status: m.Status}
	if c, ok := b.chats[chatID]; !ok || c.Kind != model.ChatGroup {
		return info, nil
	}
	if r, ok := b.x.receipts[msgKey{chatID, messageID}]; ok {
		info.Recipients = slices.Clone(r)
		return info, nil
	}
	info.Recipients = []model.RecipientStatus{}
	for _, mb := range b.members[chatID] {
		if mb.JID == selfJID {
			continue
		}
		r := model.RecipientStatus{JID: mb.JID, Name: mb.Name, Status: m.Status}
		if m.Status >= model.StatusDelivered && m.Status != model.StatusFailed {
			r.DeliveredAt = m.At.Add(time.Minute)
		}
		if m.Status == model.StatusRead || m.Status == model.StatusPlayed {
			r.ReadAt = m.At.Add(3 * time.Minute)
		}
		info.Recipients = append(info.Recipients, r)
	}
	return info, nil
}

// LinkPreviewImagePath returns the preview poster of a message ("" when
// the preview has none); ErrNotFound when the message has no preview.
func (b *Backend) LinkPreviewImagePath(ctx context.Context, chatID, messageID string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	i, err := b.msgIndexLocked(chatID, messageID)
	if err != nil {
		return "", err
	}
	lp := b.msgs[chatID][i].LinkPreview
	if lp == nil {
		return "", fmt.Errorf("fake: message %q has no link preview: %w", messageID, model.ErrNotFound)
	}
	return lp.ThumbPath, nil
}
