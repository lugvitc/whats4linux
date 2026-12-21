package fake

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

var (
	_ model.MessageActions = (*Backend)(nil)
	_ model.LinkPreviewer  = (*Backend)(nil)
)

const (
	pinDuration   = 7 * day        // WhatsApp's default pin duration
	maxPins       = 3              // active pins per chat; a fourth replaces the oldest
	revokeWindow  = 60 * time.Hour // "delete for everyone" limit (2 d 12 h), == view.RevokeWindow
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
	if m.Kind == model.KindPinNotice {
		return fmt.Errorf("fake: pin a pin notice: %w", model.ErrNotAllowed)
	}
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
	if pin {
		b.storePinNoticeLocked(chatID, m)
	}
	b.emitLocked(model.Event{Type: model.EventPinsChanged, ChatID: chatID})
	return nil
}

// storePinNoticeLocked appends the "You pinned a message" row for target.
// Like the real backend it never counts as unread and never notifies; the
// chat's last-message summary follows it. Caller holds b.mu.
func (b *Backend) storePinNoticeLocked(chatID string, target model.Message) {
	b.nextID++
	n := model.Message{
		ID: fmt.Sprintf("fake-pin-%d", b.nextID), ChatID: chatID, SenderID: selfJID, SenderName: selfName,
		FromMe: true, At: b.stampLocked(chatID), Kind: model.KindPinNotice, Status: model.StatusRead,
		ReplyToID: target.ID, ReplyToSender: target.SenderID,
	}
	if chat, ok := b.chats[chatID]; ok {
		b.appendLocked(chat, n)
	} else {
		b.msgs[chatID] = append(b.msgs[chatID], n)
	}
	cp := n
	b.emitLocked(model.Event{Type: model.EventNewMessage, ChatID: chatID, Message: &cp})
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
// ID fails with ErrNotFound). EventMessageRemoved follows, then
// EventChatUpdate with the refreshed preview (the real backend always
// publishes it).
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
	b.refreshSummaryLocked(chatID)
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
		chat.LastFileName, chat.LastGIF, chat.LastVideoNote = "", false, false
		chat.LastSender, chat.LastFromMe = "", false
	}
	cp := *chat
	b.emitLocked(model.Event{Type: model.EventChatUpdate, ChatID: chatID, Chat: &cp})
}

// Revoke deletes a message for everyone: ours, or anyone's in a group
// where we are admin (ErrNotAllowed otherwise), within revokeWindow
// (ErrExpired). Revoking a deleted message is a no-op; a pin notice or a
// message that is still pending or failed is ErrNotAllowed.
// EventMessageDeleted follows, then EventChatUpdate.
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
	m := &b.msgs[chatID][i]
	if m.Deleted {
		return nil
	}
	if m.Kind == model.KindPinNotice || m.Status == model.StatusPending || m.Status == model.StatusFailed || m.Status == model.StatusUnconfirmed {
		return fmt.Errorf("fake: revoke a notice or unsent message: %w", model.ErrNotAllowed)
	}
	if !m.FromMe && !b.selfAdminLocked(chatID) {
		return fmt.Errorf("fake: revoke someone else's message: %w", model.ErrNotAllowed)
	}
	if b.opts.Now().Sub(m.At) >= revokeWindow {
		return fmt.Errorf("fake: revoke after %v: %w", revokeWindow, model.ErrExpired)
	}
	*m = model.Message{
		ID: m.ID, ChatID: m.ChatID, SenderID: m.SenderID, SenderName: m.SenderName, FromMe: m.FromMe,
		At: m.At, Kind: model.KindDeleted, Status: m.Status, Deleted: true,
	}
	b.forgetLocked(msgKey{chatID, messageID})
	b.x.pins[chatID] = slices.DeleteFunc(slices.Clone(b.x.pins[chatID]), func(p model.PinnedMessage) bool { return p.MessageID == messageID })
	b.emitLocked(model.Event{Type: model.EventMessageDeleted, ChatID: chatID, MessageIDs: []string{messageID}})
	b.refreshSummaryLocked(chatID)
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

// MessageInfoOf reports the delivery state of a message we sent. Groups
// list every other member (fixture receipts, or derived from the aggregate
// status); direct chats list exactly one entry, the peer. Recipients are
// sorted like the real backend: status descending, newest time, name.
// Pin notices and messages not sent by us are ErrNotAllowed.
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
	if !m.FromMe || m.Kind == model.KindPinNotice {
		return model.MessageInfo{}, fmt.Errorf("fake: info of a message we did not send: %w", model.ErrNotAllowed)
	}
	info := model.MessageInfo{ChatID: chatID, MessageID: messageID, SentAt: m.At, Status: m.Status}
	if _, ok := b.chats[chatID]; !ok {
		return info, nil
	}
	info.Recipients = b.recipientsLocked(chatID, m)
	sortRecipients(info.Recipients)
	return info, nil
}

// recipientsLocked returns a copy of m's per-recipient state: the stored
// receipts, else a state derived from the aggregate status (groups: every
// member but us; direct chats: the peer). Caller holds b.mu.
func (b *Backend) recipientsLocked(chatID string, m model.Message) []model.RecipientStatus {
	if r, ok := b.x.receipts[msgKey{chatID, m.ID}]; ok {
		return slices.Clone(r)
	}
	derive := func(jid, name string) model.RecipientStatus {
		r := model.RecipientStatus{JID: jid, Name: name, Status: m.Status}
		if m.Status >= model.StatusDelivered && m.Status != model.StatusFailed && m.Status != model.StatusUnconfirmed {
			r.DeliveredAt = m.At.Add(time.Minute)
		}
		if m.Status == model.StatusRead || m.Status == model.StatusPlayed {
			r.ReadAt = m.At.Add(3 * time.Minute)
		}
		return r
	}
	chat := b.chats[chatID]
	if chat.Kind != model.ChatGroup {
		return []model.RecipientStatus{derive(chatID, chat.Name)}
	}
	out := []model.RecipientStatus{}
	for _, mb := range b.members[chatID] {
		if mb.JID != selfJID {
			out = append(out, derive(mb.JID, mb.Name))
		}
	}
	return out
}

// latest is the newest of a recipient's times.
func latest(r model.RecipientStatus) time.Time {
	t := r.DeliveredAt
	for _, x := range []time.Time{r.ReadAt, r.PlayedAt} {
		if x.After(t) {
			t = x
		}
	}
	return t
}

// sortRecipients orders by status descending, newest time, then name.
func sortRecipients(rs []model.RecipientStatus) {
	slices.SortStableFunc(rs, func(a, c model.RecipientStatus) int {
		if a.Status != c.Status {
			return int(c.Status) - int(a.Status)
		}
		if d := latest(c).Compare(latest(a)); d != 0 {
			return d
		}
		return strings.Compare(a.Name, c.Name)
	})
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

// SimulateReceipt is a test hook: recipientJID reports st (Delivered, Read
// or Played; anything else is ignored) for our message. The recipient's row
// only advances and keeps the first recorded time of each status. It emits
// EventReceipt when the row changed, then, when the aggregate advanced
// the message's own status, EventMessageStatus. Unknown chats, messages
// that are not ours, recipients that cannot receive it (a stranger in a
// direct chat) and a closed backend are ignored.
func (b *Backend) SimulateReceipt(chatID, messageID, recipientJID string, st model.MessageStatus) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.receiptLocked(chatID, messageID, recipientJID, st)
}

// receiptLocked implements SimulateReceipt. Caller holds b.mu.
func (b *Backend) receiptLocked(chatID, messageID, recipientJID string, st model.MessageStatus) {
	if st != model.StatusDelivered && st != model.StatusRead && st != model.StatusPlayed {
		return
	}
	i, err := b.msgIndexLocked(chatID, messageID)
	if err != nil {
		return
	}
	m := b.msgs[chatID][i]
	chat, listed := b.chats[chatID]
	if !m.FromMe || m.Deleted || m.Kind == model.KindPinNotice || !listed || recipientJID == selfJID {
		return
	}
	group := chat.Kind == model.ChatGroup
	if !group && recipientJID != chatID {
		return
	}
	if !isVoice(m) && st == model.StatusPlayed {
		st = model.StatusRead // only voice messages are played
	}
	rows := b.recipientsLocked(chatID, m)
	at := b.opts.Now()
	pos := slices.IndexFunc(rows, func(r model.RecipientStatus) bool { return r.JID == recipientJID })
	if pos < 0 {
		rows = append(rows, model.RecipientStatus{JID: recipientJID, Name: b.contactNameLocked(recipientJID)})
		pos = len(rows) - 1
	}
	r := &rows[pos]
	changed := false
	for _, f := range []struct {
		at   *time.Time
		when model.MessageStatus
	}{{&r.DeliveredAt, model.StatusDelivered}, {&r.ReadAt, model.StatusRead}, {&r.PlayedAt, model.StatusPlayed}} {
		if f.when == st && f.at.IsZero() {
			*f.at, changed = at, true
		}
	}
	if st > r.Status {
		r.Status, changed = st, true
	}
	if !changed {
		return
	}
	b.x.receipts[msgKey{chatID, messageID}] = rows
	b.emitLocked(model.Event{Type: model.EventReceipt, ChatID: chatID, MessageIDs: []string{messageID}, SenderID: recipientJID, NewStatus: st, At: at})
	next := st
	if group {
		next = aggregateAmong(rows, b.recipientSetLocked(chatID), isVoice(m))
	}
	b.advanceLocked(chatID, i, next)
}

// expectedLocked is the number of recipients of a group message: every
// member but us.
func (b *Backend) expectedLocked(chatID string) int {
	n := 0
	for _, mb := range b.members[chatID] {
		if mb.JID != selfJID {
			n++
		}
	}
	return n
}

// recipientSetLocked is the set of a group's expected recipients (every
// member but us); nil when no member besides us is known (roster unknown).
func (b *Backend) recipientSetLocked(chatID string) map[string]bool {
	var out map[string]bool
	for _, mb := range b.members[chatID] {
		if mb.JID == selfJID {
			continue
		}
		if out == nil {
			out = map[string]bool{}
		}
		out[mb.JID] = true
	}
	return out
}

// advanceLocked raises message i's status to st and emits
// EventMessageStatus. It never moves a status backwards and never touches
// a failed message (a late receipt is still recorded and announced by the
// caller, as the real backend does).
func (b *Backend) advanceLocked(chatID string, i int, st model.MessageStatus) {
	m := &b.msgs[chatID][i]
	if !view.StatusAdvances(m.Status, st) {
		return
	}
	m.Status = st
	if i == len(b.msgs[chatID])-1 {
		if c, ok := b.chats[chatID]; ok {
			c.LastStatus = st
		}
	}
	b.emitLocked(model.Event{Type: model.EventMessageStatus, ChatID: chatID, MessageIDs: []string{m.ID}, NewStatus: st})
}

// aggregateAmong is the group tick rule over the receipt rows of the
// expected recipients (members but us; the real backend's aggregateStatus,
// duplicated here on purpose): Played needs every recipient to have played
// a voice message, Read every one to have read it, Delivered every one to
// have it; otherwise Sent. Rows of non-members (someone who left) are kept
// for message info but never count. A nil set (roster unknown) falls back
// to "anyone delivered" over every row.
func aggregateAmong(rows []model.RecipientStatus, members map[string]bool, voice bool) model.MessageStatus {
	var delivered, read, played int
	for _, r := range rows {
		if members != nil && !members[r.JID] {
			continue
		}
		if r.Status >= model.StatusDelivered && r.Status != model.StatusFailed && r.Status != model.StatusUnconfirmed {
			delivered++
		}
		if r.Status >= model.StatusRead && r.Status != model.StatusFailed && r.Status != model.StatusUnconfirmed {
			read++
		}
		if r.Status == model.StatusPlayed {
			played++
		}
	}
	return aggregateCounts(delivered, read, played, len(members), voice)
}

func aggregateCounts(delivered, read, played, expected int, voice bool) model.MessageStatus {
	switch {
	case expected <= 0:
		if delivered > 0 {
			return model.StatusDelivered
		}
		return model.StatusSent
	case voice && played >= expected:
		return model.StatusPlayed
	case read >= expected:
		return model.StatusRead
	case delivered >= expected:
		return model.StatusDelivered
	}
	return model.StatusSent
}

// isVoice reports whether m is a voice note (the only kind that can be played).
func isVoice(m model.Message) bool { return m.Media != nil && m.Media.Voice }
