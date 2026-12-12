package backend

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

// Message pins (M3) and the "X pinned a message" system rows.

// maxActivePins is how many messages a chat shows pinned: WhatsApp keeps
// three, a fourth pin replaces the oldest.
const maxActivePins = 3

func init() {
	// A pin applied from a live message (another member, or us on another
	// device) or from history sync stores its notice row. Unpins and pins
	// of messages that are not stored add nothing.
	registerOpAppliedHook(func(b *Backend, _ *session, op appliedOp) {
		if op.Kind == opPin && op.Pin {
			b.savePinNotice(op.ChatID, op.Msg.ID, op.Msg.SenderID, op.TargetID, op.Msg.At, op.Live)
		}
	})
}

// PinMessage pins (for PinDuration, WhatsApp's 7 days) or unpins a
// message for everyone (model.MessageActions). Direct chats and groups
// only (model.ErrUnsupported otherwise). The message must be stored
// (model.ErrNotFound) and not be a notice; pinning also needs a sent
// message that is not deleted (model.ErrNotAllowed). It sends a
// PinInChatMessage under a fresh message ID, records the pin, stores the
// pin's notice row (EventNewMessage) and publishes EventPinsChanged.
// Performs network and disk I/O; never call it on the GTK main thread.
func (b *Backend) PinMessage(ctx context.Context, chatID, messageID string, pin bool) error {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return opErr
	}
	defer done()
	client, err := b.loggedIn()
	if err != nil {
		return err
	}
	chat, err := b.actionChat(chatID)
	if err != nil {
		return err
	}
	if chat.Server != types.GroupServer && !isDirect(chat) {
		return fmt.Errorf("%w: pins in %s", model.ErrUnsupported, chat.Server)
	}
	id := chat.String()
	m, err := b.storedMessage(id, messageID)
	if err != nil {
		return err
	}
	if m.Kind == model.KindPinNotice || (pin && (m.Deleted || unsent(m))) {
		return fmt.Errorf("%w: pin a notice, deleted or unsent message", model.ErrNotAllowed)
	}
	msg := b.pinMessage(id, m, pin)
	noticeID := client.GenerateMessageID()
	resp, err := b.sendMessage(ctx, chat, msg, whatsmeow.SendRequestExtra{ID: noticeID})
	if err != nil {
		return fmt.Errorf("backend: pin: %w", err)
	}
	at := resp.Timestamp
	if at.IsZero() {
		at = b.clock()
	}
	own := b.ownJID()
	if err := b.st().ApplyMessagePin(id, messageID, own, pin, at, PinDuration); err != nil {
		b.log.Warnf("store pin %s/%s: %v", id, messageID, err)
	} else if pin {
		b.savePinNotice(id, noticeID, own, messageID, at, true)
	}
	b.publish(model.Event{Type: model.EventPinsChanged, ChatID: id})
	return nil
}

// pinMessage builds the PinInChatMessage that pins or unpins m in chat.
func (b *Backend) pinMessage(chat string, m model.Message, pin bool) *waE2E.Message {
	key := &waCommon.MessageKey{RemoteJID: proto.String(chat), FromMe: proto.Bool(m.FromMe), ID: proto.String(m.ID)}
	if !m.FromMe && m.SenderID != "" {
		if j, err := types.ParseJID(chat); err == nil && j.Server == types.GroupServer {
			key.Participant = proto.String(b.keyParticipant(chat, m.SenderID))
		}
	}
	typ := waE2E.PinInChatMessage_UNPIN_FOR_ALL
	if pin {
		typ = waE2E.PinInChatMessage_PIN_FOR_ALL
	}
	msg := &waE2E.Message{PinInChatMessage: &waE2E.PinInChatMessage{
		Key: key, Type: typ.Enum(), SenderTimestampMS: proto.Int64(b.clock().UnixMilli()),
	}}
	if pin {
		msg.MessageContextInfo = &waE2E.MessageContextInfo{
			MessageAddOnDurationInSecs: proto.Uint32(uint32(PinDuration / time.Second)),
		}
	}
	return msg
}

// ListPinned returns a chat's active pins, oldest pin first, at most the
// newest three (model.MessageActions). Expired pins and pins of deleted
// messages are left out; Kind, Text and Entities are the pinned
// message's, ExpiresAt is PinnedAt plus the pin's duration (zero = no
// end). Unknown chats return model.ErrNotFound, malformed JIDs
// model.ErrInvalid. Performs disk I/O; never call it on the GTK main
// thread.
func (b *Backend) ListPinned(ctx context.Context, chatID string) ([]model.PinnedMessage, error) {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return nil, opErr
	}
	defer done()
	chat, err := b.actionChat(chatID)
	if err != nil {
		return nil, err
	}
	id := chat.String()
	if _, err := b.st().Chat(id); errors.Is(err, store.ErrNotFound) {
		return nil, fmt.Errorf("%w: chat %s", model.ErrNotFound, id)
	} else if err != nil {
		return nil, err
	}
	pins, err := b.st().PinnedMessages(id)
	if err != nil {
		return nil, err
	}
	out := make([]model.PinnedMessage, 0, len(pins))
	for _, p := range pins {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		m, err := b.st().Message(id, p.MessageID)
		if err != nil || m.Deleted {
			continue // removed meanwhile, or revoked
		}
		pm := model.PinnedMessage{MessageID: p.MessageID, SenderID: p.SenderJID, PinnedAt: p.PinnedAt,
			Kind: m.Kind, Text: m.Text, Entities: m.Entities}
		if p.Expiry > 0 {
			pm.ExpiresAt = p.PinnedAt.Add(p.Expiry)
		}
		out = append(out, pm)
	}
	if len(out) > maxActivePins {
		out = out[len(out)-maxActivePins:]
	}
	return out, nil
}

// savePinNotice stores the system row "<pinner> pinned a message" for a
// pin of targetID in chatID: {ID: noticeID, Kind: KindPinNotice, SenderID:
// pinner, FromMe, At: at, ReplyToID: target, ReplyToSender: the target's
// sender}. The chat's preview and order follow it, but it never counts as
// unread and never notifies. Live rows are published as EventNewMessage;
// history rows are quiet. It is idempotent on noticeID and skips targets
// that are not stored. Local I/O only (it runs on whatsmeow's event
// goroutine as an op-applied hook, and after PinMessage).
func (b *Backend) savePinNotice(chatID, noticeID, pinnerJID, targetID string, at time.Time, live bool) {
	st := b.st()
	if st == nil || chatID == "" || noticeID == "" || targetID == "" || pinnerJID == "" {
		return
	}
	if exists, err := st.HasMessage(chatID, noticeID); err != nil || exists {
		return
	}
	target, err := st.Message(chatID, targetID)
	if err != nil {
		return
	}
	m := model.Message{
		ID: noticeID, ChatID: chatID, SenderID: pinnerJID, FromMe: b.self().has(jidOrEmpty(pinnerJID)),
		At: at, Kind: model.KindPinNotice, Status: model.StatusSent,
		ReplyToID: targetID, ReplyToSender: target.SenderID,
	}
	b.prepareChat(chatID)
	seq, err := st.SaveMessageSeq(m)
	if err != nil {
		b.log.Warnf("save pin notice %s/%s: %v", chatID, noticeID, err)
		return
	}
	m.Seq = seq
	b.warnIf(b.touchChat(m, false), "touch chat", m)
	if live {
		pub := []model.Message{m}
		b.fillSenderNames(pub)
		b.publish(model.Event{Type: model.EventNewMessage, ChatID: chatID, Message: &pub[0]})
	}
}

// jidOrEmpty parses s (an empty JID when it is malformed).
func jidOrEmpty(s string) types.JID {
	j, err := types.ParseJID(s)
	if err != nil {
		return types.EmptyJID
	}
	return j
}
