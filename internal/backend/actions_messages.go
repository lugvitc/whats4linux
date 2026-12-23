package backend

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

// Message actions (M3): reply, react and delete for everyone. Pins live
// in actions_pins.go, delete for me in actions_deleteforme.go.

// revokeWindow is how long after sending a message can be deleted for
// everyone: 2 days 12 hours, like WhatsApp (== view.RevokeWindow).
const revokeWindow = 60 * time.Hour

// maxReactionBytes bounds a reaction. The longest RGI emoji (a kiss or
// couple ZWJ sequence with two skin tones) is 35 bytes; 64 leaves room
// for future sequences while rejecting text.
const maxReactionBytes = 64

// maxMessageIDLen bounds message IDs accepted from the UI; real ones are
// far shorter (WhatsApp IDs are 16–32 characters).
const maxMessageIDLen = 256

// actionChat validates a chat JID given by the UI and returns it
// canonical (LID chats become their phone number when known). Errors wrap
// model.ErrInvalid.
func (b *Backend) actionChat(chatID string) (types.JID, error) {
	if chatID == "" || len(chatID) > maxJIDLen {
		return types.JID{}, fmt.Errorf("%w: chat JID of %d bytes", model.ErrInvalid, len(chatID))
	}
	j, err := parseJID(chatID)
	if err != nil || j.User == "" {
		return types.JID{}, fmt.Errorf("%w: chat %q", model.ErrInvalid, chatID)
	}
	return b.canon(j.ToNonAD()), nil
}

// validMessageID rejects empty and oversized message IDs (model.ErrInvalid).
func validMessageID(id string) error {
	if id == "" || len(id) > maxMessageIDLen {
		return fmt.Errorf("%w: message ID of %d bytes", model.ErrInvalid, len(id))
	}
	return nil
}

// storedMessage reads message id of chat; a missing one is model.ErrNotFound.
func (b *Backend) storedMessage(chat, id string) (model.Message, error) {
	if err := validMessageID(id); err != nil {
		return model.Message{}, err
	}
	m, err := b.st().Message(chat, id)
	if errors.Is(err, store.ErrNotFound) {
		return model.Message{}, fmt.Errorf("%w: message %s/%s", model.ErrNotFound, chat, id)
	}
	return m, err
}

// unsent reports whether m is our message that never reached the server.
func unsent(m model.Message) bool {
	return m.Status == model.StatusPending || m.Status == model.StatusFailed || m.Status == model.StatusUnconfirmed
}

// SendTextWith is SendText with options (model.MessageActions). A reply
// (opts.QuotedID) must name a stored message of chatID that is neither
// deleted nor a notice: model.ErrNotFound / model.ErrNotAllowed otherwise.
// It delegates to Send (pending echo first, EventNewMessage then
// EventMessageStatus); the result carries ReplyToID, ReplyToSender and
// Quote (the quote enricher's, else one built from the stored message).
// Performs network and disk I/O; never call it on the GTK main thread.
func (b *Backend) SendTextWith(ctx context.Context, chatID, markup string, opts model.SendOptions) (model.Message, error) {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return model.Message{}, opErr
	}
	defer done()
	if _, err := b.loggedIn(); err != nil {
		return model.Message{}, err
	}
	chat, err := b.actionChat(chatID)
	if err != nil {
		return model.Message{}, err
	}
	id := chat.String()
	var quoted model.Message
	if opts.QuotedID != "" {
		if quoted, err = b.storedMessage(id, opts.QuotedID); err != nil {
			return model.Message{}, err
		}
		if quoted.Deleted || quoted.Kind.IsNotice() {
			return model.Message{}, fmt.Errorf("%w: reply to a deleted message or notice", model.ErrNotAllowed)
		}
	}
	m, err := b.Send(ctx, id, Outgoing{Kind: OutText, Text: markup, QuotedID: opts.QuotedID, QuoteSelection: opts.QuoteSelection})
	if opts.QuotedID != "" && m.ID != "" && m.Quote == nil {
		q := quoteOf(quoted).WithSelection(opts.QuoteSelection)
		m.Quote = &q
	}
	return m, err
}

// quoteOf is the Quote of a stored message (used when no quote enricher
// attached one).
func quoteOf(q model.Message) *model.Quote {
	return &model.Quote{MessageID: q.ID, SenderID: q.SenderID, FromMe: q.FromMe, Kind: q.Kind,
		Text: q.Text, Entities: q.Entities, FileName: q.FileName}
}

// validReaction accepts "" (remove) or a reaction of valid UTF-8 of at
// most maxReactionBytes without whitespace or control characters. It does
// not check that the text is a single emoji (WhatsApp clients send
// sequences the Unicode tables may not know yet).
func validReaction(emoji string) error {
	if emoji == "" {
		return nil
	}
	if len(emoji) > maxReactionBytes || !utf8.ValidString(emoji) ||
		strings.IndexFunc(emoji, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return fmt.Errorf("%w: reaction of %d bytes", model.ErrInvalid, len(emoji))
	}
	return nil
}

// React sets our reaction to a message; "" removes it
// (model.MessageActions). The emoji must pass validReaction
// (model.ErrInvalid); the message must be stored (model.ErrNotFound) and
// be a sent, not deleted message that is not a notice, in a chat we may
// write to (model.ErrNotAllowed: writeRefused); channels need their own API
// (model.ErrUnsupported). In LID-addressed groups the key names the
// sender by LID (keyParticipant). After the server accepted it the
// reaction is stored, its time recorded (history sync never overwrites
// it with an older one) and EventReaction{ChatID, MessageIDs: [id],
// SenderID: our JID, Emoji, At: its SenderTimestampMS} is published; a failed send stores
// nothing.
// Performs network and disk I/O; never call it on the GTK main thread.
func (b *Backend) React(ctx context.Context, chatID, messageID, emoji string) error {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return opErr
	}
	defer done()
	if err := validReaction(emoji); err != nil {
		return err
	}
	client, err := b.loggedIn()
	if err != nil {
		return err
	}
	chat, err := b.actionChat(chatID)
	if err != nil {
		return err
	}
	if chat.Server == types.NewsletterServer {
		return fmt.Errorf("%w: reactions in channels", model.ErrUnsupported)
	}
	if err := b.writeRefused(ctx, client, chat); err != nil {
		return err
	}
	id := chat.String()
	m, err := b.storedMessage(id, messageID)
	if err != nil {
		return err
	}
	if m.Deleted || m.Kind.IsNotice() || unsent(m) {
		return fmt.Errorf("%w: react to a deleted, unsent or notice message", model.ErrNotAllowed)
	}
	sender := types.EmptyJID
	if !m.FromMe {
		if sender, err = types.ParseJID(b.targetParticipant(ctx, chat, m.SenderID)); err != nil {
			sender = types.EmptyJID
		}
	}
	msg := client.BuildReaction(chat, sender, messageID, emoji)
	if r := msg.GetReactionMessage(); r != nil {
		r.SenderTimestampMS = proto.Int64(b.senderStampMS()) // whatsmeow stamps the local clock
	}
	if _, err := b.sendMessage(ctx, chat, msg, whatsmeow.SendRequestExtra{}); err != nil {
		return fmt.Errorf("backend: react: %w", err)
	}
	// The reaction's time is the one it was sent with (SenderTimestampMS),
	// so the phone and history compare against the same value.
	own, at := b.ownJID(), reactionTime(msg, b.serverNow())
	b.reactTimes().record(reactionTimeKey(id, messageID, own), unixMS(at))
	if err := b.st().AddReaction(id, messageID, own, emoji); err != nil {
		return fmt.Errorf("backend: store own reaction %s/%s: %w", id, messageID, err)
	}
	b.publish(model.Event{Type: model.EventReaction, ChatID: id, MessageIDs: []string{messageID}, SenderID: own, Emoji: emoji, At: at})
	return nil
}

// Revoke deletes a message for everyone (model.MessageActions):
//   - model.ErrNotFound: not stored; an already deleted message is a
//     no-op (nil, nothing sent);
//   - model.ErrNotAllowed: a notice, an unsent (pending/failed) message,
//     or someone else's message outside a group or while we are not one
//     of its admins (or that cannot be checked);
//   - model.ErrExpired: revokeWindow (60 h) has passed since it was sent.
//
// Admin rights come from the group admin cache, else the roster (fetched
// when older than rosterMaxAge); WhatsApp enforces them as well. The
// REVOKE protocol message names the sender of someone else's group
// message in the group's addressing (targetParticipant: the roster is
// made fresh first, so a LID-addressed group gets the LID). On success the message is
// marked deleted and EventMessageDeleted, EventChatUpdate (and
// EventPinsChanged when it was pinned) follow.
// Performs network and disk I/O; never call it on the GTK main thread.
func (b *Backend) Revoke(ctx context.Context, chatID, messageID string) error {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return opErr
	}
	defer done()
	if _, err := b.loggedIn(); err != nil {
		return err
	}
	chat, err := b.actionChat(chatID)
	if err != nil {
		return err
	}
	id := chat.String()
	m, err := b.storedMessage(id, messageID)
	if err != nil {
		return err
	}
	if err := b.mayRevoke(ctx, chat, m); err != nil || m.Deleted {
		return err
	}
	b.cancelEditResend(id, messageID) // no edit after the revoke
	key := &waCommon.MessageKey{RemoteJID: proto.String(id), FromMe: proto.Bool(m.FromMe), ID: proto.String(messageID)}
	if !m.FromMe {
		key.Participant = proto.String(b.targetParticipant(ctx, chat, m.SenderID))
	}
	msg := &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_REVOKE.Enum(), Key: key}}
	if _, err := b.sendMessage(ctx, chat, msg, whatsmeow.SendRequestExtra{}); err != nil {
		return fmt.Errorf("backend: revoke: %w", err)
	}
	pinned := b.isPinned(id, messageID)
	if err := b.st().MarkDeleted(id, messageID); err != nil {
		return fmt.Errorf("backend: store revoke %s/%s: %w", id, messageID, err)
	}
	b.publish(model.Event{Type: model.EventMessageDeleted, ChatID: id, MessageIDs: []string{messageID}})
	b.publishChatUpdate(id)
	if pinned {
		b.publish(model.Event{Type: model.EventPinsChanged, ChatID: id})
	}
	return nil
}

// mayRevoke applies Revoke's rules to stored message m of chat (nil for
// an already deleted message: Revoke then does nothing).
func (b *Backend) mayRevoke(ctx context.Context, chat types.JID, m model.Message) error {
	switch {
	case m.Deleted:
		return nil
	case m.Kind.IsNotice() || unsent(m):
		return fmt.Errorf("%w: revoke a notice or unsent message", model.ErrNotAllowed)
	case !m.FromMe && chat.Server != types.GroupServer:
		return fmt.Errorf("%w: revoke someone else's message", model.ErrNotAllowed)
	case b.clock().Sub(m.At) >= revokeWindow:
		return fmt.Errorf("%w: sent more than %v ago", model.ErrExpired, revokeWindow)
	case m.FromMe:
		return nil
	}
	return b.selfAdmin(ctx, chat.String())
}

// selfAdmin returns nil when we are an admin of group chatID: per the
// admin cache when it knows, else per the roster (fetched when older than
// rosterMaxAge). It returns ctx's error when ctx ended, else
// model.ErrNotAllowed (not an admin, or the rights cannot be checked).
func (b *Backend) selfAdmin(ctx context.Context, chatID string) error {
	if _, admin, known := b.admins().selfState(chatID); known && admin {
		return nil
	}
	r, err := b.roster(ctx, chatID, rosterMaxAge)
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(markOffline(err), model.ErrOffline):
		return fmt.Errorf("backend: admin rights of %s: %w", chatID, markOffline(err))
	case err != nil:
		return fmt.Errorf("%w: admin rights of %s unknown: %v", model.ErrNotAllowed, chatID, err)
	case !r.SelfAdmin:
		return fmt.Errorf("%w: not an admin of %s", model.ErrNotAllowed, chatID)
	}
	return nil
}

// targetParticipant is the participant naming sender (someone else) in
// the key of an action on their message in chat, in the form the chat
// addresses members by. Direct chats need none: sender is returned as is.
// In groups it makes sure a roster no older than rosterMaxAge is cached
// (fetching it: network I/O, so never on the GTK main thread or the event
// goroutine) and lets keyParticipant decide (the LID in LID-addressed
// groups). When no roster can be had at all (offline, fetch failure) the
// local LID store decides: the sender's LID when known, else sender.
func (b *Backend) targetParticipant(ctx context.Context, chat types.JID, sender string) string {
	if chat.Server != types.GroupServer {
		return sender
	}
	id := chat.String()
	if _, err := b.roster(ctx, id, rosterMaxAge); err != nil {
		if _, cached := b.cachedRoster(id); !cached {
			return b.lidOf(sender)
		}
	}
	return b.keyParticipant(id, sender)
}

// lidOf is the LID of phone-number JID sender from the local LID store,
// else sender unchanged. No network.
func (b *Backend) lidOf(sender string) string {
	pn, err := types.ParseJID(sender)
	if err != nil || pn.Server != types.DefaultUserServer {
		return sender
	}
	ctx := b.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	if lid, ok := lidForPN(ctx, b.lidMap(), pn.ToNonAD()); ok {
		return lid.String()
	}
	return sender
}

// isPinned reports whether message id of chat is an active pin (local).
func (b *Backend) isPinned(chat, id string) bool {
	pins, err := b.st().PinnedMessages(chat)
	if err != nil {
		return false
	}
	for _, p := range pins {
		if p.MessageID == id {
			return true
		}
	}
	return false
}
