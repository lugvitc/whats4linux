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
			b.trimPins(op.ChatID)
		} else if op.Kind == opPin && op.Live {
			by := b.groupNoticeName(jidOrEmpty(op.Msg.SenderID))
			b.saveGroupNotice(op.ChatID, op.Msg.ID, op.Msg.SenderID, op.Msg.At, by+" unpinned a message")
		}
	})
}

// PinMessage pins (for PinDuration, WhatsApp's 7 days) or unpins a
// message for everyone (model.MessageActions). Direct chats and groups
// only (model.ErrUnsupported otherwise). The message must be stored
// (model.ErrNotFound) and not be a notice; pinning also needs a sent
// message that is not deleted, and a chat we may write to
// (model.ErrNotAllowed: writeRefused). It sends a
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
	if err := b.writeRefused(ctx, client, chat); err != nil {
		return err
	}
	id := chat.String()
	m, err := b.storedMessage(id, messageID)
	if err != nil {
		return err
	}
	if m.Kind.IsNotice() || (pin && (m.Deleted || unsent(m))) {
		return fmt.Errorf("%w: pin a notice, deleted or unsent message", model.ErrNotAllowed)
	}
	participant := ""
	if !m.FromMe && m.SenderID != "" && chat.Server == types.GroupServer {
		participant = b.targetParticipant(ctx, chat, m.SenderID)
	}
	msg := b.pinMessage(id, m, participant, pin)
	noticeID := client.GenerateMessageID()
	resp, err := b.sendMessage(ctx, chat, msg, whatsmeow.SendRequestExtra{ID: noticeID})
	if err != nil {
		return fmt.Errorf("backend: pin: %w", err)
	}
	at := resp.Timestamp
	if at.IsZero() {
		at = b.serverNow().Truncate(time.Second) // listed among server-stamped messages (whole seconds, like the store)
	}
	own := b.ownJID()
	if err := b.st().ApplyMessagePin(id, messageID, own, pin, at, PinDuration); err != nil {
		return fmt.Errorf("backend: store pin %s/%s: %w", id, messageID, err)
	} else if pin {
		b.savePinNotice(id, noticeID, own, messageID, at, true)
		b.trimPins(id)
	} else {
		b.saveGroupNotice(id, noticeID, own, at, "You unpinned a message")
	}
	b.publish(model.Event{Type: model.EventPinsChanged, ChatID: id})
	return nil
}

// pinMessage builds the PinInChatMessage that pins or unpins m in chat;
// participant ("" = none) names the sender of someone else's group message.
func (b *Backend) pinMessage(chat string, m model.Message, participant string, pin bool) *waE2E.Message {
	key := &waCommon.MessageKey{RemoteJID: proto.String(chat), FromMe: proto.Bool(m.FromMe), ID: proto.String(m.ID)}
	if participant != "" {
		key.Participant = proto.String(participant)
	}
	typ := waE2E.PinInChatMessage_UNPIN_FOR_ALL
	if pin {
		typ = waE2E.PinInChatMessage_PIN_FOR_ALL
	}
	msg := &waE2E.Message{PinInChatMessage: &waE2E.PinInChatMessage{
		Key: key, Type: typ.Enum(), SenderTimestampMS: proto.Int64(b.senderStampMS()),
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
	pins, err := b.activePins(ctx, id)
	if err != nil {
		return nil, err
	}
	out := make([]model.PinnedMessage, 0, len(pins))
	for _, ap := range pins {
		p, m := ap.pin, ap.msg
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

// activePin is an unexpired pin with its (not deleted) message.
type activePin struct {
	pin store.PinnedMessage
	msg model.Message
}

// activePins returns chat's unexpired pins of messages that are stored,
// not revoked and not Hidden, oldest pin first. Local I/O.
func (b *Backend) activePins(ctx context.Context, chat string) ([]activePin, error) {
	pins, err := b.st().PinnedMessages(chat)
	if err != nil {
		return nil, err
	}
	out := make([]activePin, 0, len(pins))
	for _, p := range pins {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		m, err := b.st().Message(chat, p.MessageID)
		if err != nil || m.Deleted || store.Hidden(m) {
			continue // removed meanwhile, revoked, or nothing to show
		}
		out = append(out, activePin{p, m})
	}
	return out, nil
}

// trimPins keeps chat's newest maxActivePins pins: like WhatsApp, a fourth
// pin replaces the oldest. The older ones are unpinned locally only (each
// device applies the limit itself; no unpin is sent). Local I/O.
func (b *Backend) trimPins(chat string) {
	pins, err := b.activePins(context.Background(), chat)
	if err != nil {
		return
	}
	for _, ap := range pins[:max(0, len(pins)-maxActivePins)] {
		if err := b.st().ApplyMessagePin(chat, ap.pin.MessageID, ap.pin.SenderJID, false, time.Time{}, 0); err != nil {
			b.log.Warnf("trim pin %s/%s: %v", chat, ap.pin.MessageID, err)
		}
	}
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
	seq, inserted, err := st.SaveMessageIfAbsent(m) // one transaction: a redelivery cannot store it twice
	if err != nil {
		b.log.Warnf("save pin notice %s/%s: %v", chatID, noticeID, err)
		return
	}
	if !inserted {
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
