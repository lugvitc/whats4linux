package backend

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

// Editing our own messages (wave 3). The UI offers Edit for 15 minutes
// (view.EditWindow); the server accepts edits for 20 (whatsmeow's
// EditWindow), so an edit started near the end of the UI's window can
// still be saved.

// editServerWindow is how long after sending the server accepts an edit.
const editServerWindow = whatsmeow.EditWindow

var (
	_ model.MessageEditor = (*Backend)(nil)
	_ model.ServerClock   = (*Backend)(nil)
)

// ServerNow is the estimated server time (model.ServerClock): the local
// clock corrected by the offset WhatsApp reported. Local work only.
func (b *Backend) ServerNow() time.Time { return b.serverNow() }

// EditMessage replaces the text (or caption) of our message with markup
// (model.MessageEditor). The edit is stored and published
// (EventMessageUpdate with the stored message, then EventChatUpdate for
// the preview) before it is sent as a MESSAGE_EDIT protocol message; when
// the send provably never left (sendNeverLeft), the previous text,
// entities and edited flag are put back unless another edit replaced
// ours meanwhile, published again, and the error is returned with the
// stored message. When the outcome is unknown (timed out or disconnected
// after the write) the new text stays and is returned with an error
// matching model.ErrUnconfirmed. Errors:
// model.ErrInvalid (blank, oversized or invalid UTF-8 markup, malformed
// IDs), model.ErrNotFound, model.ErrNotAllowed (not ours, unsent, deleted,
// a notice, forwarded, view-once, not a text or captioned media, a chat
// other than direct or group), model.ErrExpired (older than the server's
// edit window by serverNow). Performs network and disk I/O; never call it
// on the GTK main thread.
func (b *Backend) EditMessage(ctx context.Context, chatID, messageID, markup string) (model.Message, error) {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return model.Message{}, opErr
	}
	defer done()
	if _, err := b.loggedIn(); err != nil {
		return model.Message{}, err
	}
	if err := validEditMarkup(markup); err != nil {
		return model.Message{}, err
	}
	chat, err := b.actionChat(chatID)
	if err != nil {
		return model.Message{}, err
	}
	id := chat.String()
	if err := validMessageID(messageID); err != nil {
		return model.Message{}, err
	}
	old, media, err := b.st().MessageWithMedia(id, messageID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return model.Message{}, fmt.Errorf("%w: message %s/%s", model.ErrNotFound, id, messageID)
		}
		return model.Message{}, err
	}
	if err := editable(chat, old); err != nil {
		return model.Message{}, err
	}
	if b.serverNow().Sub(old.At) >= editServerWindow {
		return model.Message{}, fmt.Errorf("%w: edit window of %s/%s", model.ErrExpired, id, messageID)
	}
	content := editContent(old, media, markup)
	var body converted
	fillContent(&body, content, b.canon)
	if strings.TrimSpace(body.msg.Text) == "" {
		return model.Message{}, fmt.Errorf("%w: empty edit", model.ErrInvalid)
	}
	if err := b.st().EditMessage(id, messageID, body.msg.Text, body.msg.Entities); err != nil {
		return model.Message{}, err
	}
	edited := b.publishEdited(id, messageID)
	mentionMutator(b, id, content) // LID members of LID-addressed groups
	msg := editMessage(chat, messageID, content, b.serverNow())
	if _, err := b.sendMutated(ctx, chat, msg, whatsmeow.SendRequestExtra{}); err != nil {
		if !sendNeverLeft(err) {
			// The stanza may have reached the server: the others may see
			// the new text, so it stays.
			return edited, fmt.Errorf("backend: edit: %w: %w", model.ErrUnconfirmed, err)
		}
		restored, rerr := b.st().RestoreText(id, messageID, body.msg.Text, old.Text, old.Entities, old.Edited)
		if rerr != nil {
			b.log.Warnf("edit %s/%s: restore after failed send: %v", id, messageID, rerr)
		}
		// Not restored: edited again (or revoked) meanwhile and already
		// published; that state stands.
		var cur model.Message
		if restored {
			cur = b.publishEdited(id, messageID)
		} else {
			cur, _ = b.storedEdited(id, messageID)
		}
		if cur.ID == "" {
			cur = old
		}
		return cur, fmt.Errorf("backend: edit: %w", err)
	}
	return edited, nil
}

// sendNeverLeft reports whether a failed SendMessage certainly did not
// reach the server: whatsmeow returns ErrMessageTimedOut or the context's
// error while waiting for the server's answer after the stanza was
// written, and a DisconnectedError when the socket dropped after it, so
// those are unknown outcomes. Everything else (not connected or logged
// in, device or encryption failures before the write, a server
// rejection) means nobody got the message. nil is not a failure (false).
func sendNeverLeft(err error) bool {
	var disc *whatsmeow.DisconnectedError
	switch {
	case err == nil,
		errors.Is(err, whatsmeow.ErrMessageTimedOut),
		errors.Is(err, context.DeadlineExceeded),
		errors.Is(err, context.Canceled),
		errors.As(err, &disc):
		return false
	}
	return true
}

// validEditMarkup rejects blank, oversized and invalid UTF-8 markup.
func validEditMarkup(markup string) error {
	switch {
	case !utf8.ValidString(markup):
		return fmt.Errorf("%w: edit is not valid UTF-8", model.ErrInvalid)
	case strings.TrimSpace(markup) == "":
		return fmt.Errorf("%w: empty edit", model.ErrInvalid)
	case len(markup) > maxTextBytes:
		return fmt.Errorf("%w: edit of %d bytes (max %d)", model.ErrInvalid, len(markup), maxTextBytes)
	}
	return nil
}

// editable reports why m of chat cannot be edited (nil = it can): the
// rules of view.CanEdit except the time window.
func editable(chat types.JID, m model.Message) error {
	switch {
	case chat.Server != types.GroupServer && !isDirect(chat):
		return fmt.Errorf("%w: edits in %s", model.ErrNotAllowed, chat.Server)
	case !m.FromMe:
		return fmt.Errorf("%w: edit someone else's message", model.ErrNotAllowed)
	case m.Deleted || m.Kind == model.KindDeleted || m.Kind == model.KindPinNotice || unsent(m):
		return fmt.Errorf("%w: edit a deleted, unsent or notice message", model.ErrNotAllowed)
	case m.Forwarded || m.ForwardingScore > 0 || m.ViewOnce:
		return fmt.Errorf("%w: edit a forwarded or view-once message", model.ErrNotAllowed)
	}
	switch m.Kind {
	case model.KindText, model.KindImage, model.KindVideo, model.KindDocument:
	default:
		return fmt.Errorf("%w: edit a message of kind %d", model.ErrNotAllowed, m.Kind)
	}
	if strings.TrimSpace(m.Text) == "" {
		return fmt.Errorf("%w: edit a message without text", model.ErrNotAllowed)
	}
	return nil
}

// editContent is the new content of an edit of m: the markup as a text
// message, or m's media message (rebuilt from its media row) with the
// markup as caption. "@<number>" tokens are sent as mentions.
func editContent(m model.Message, media *store.Media, markup string) *waE2E.Message {
	var ci *waE2E.ContextInfo
	if mentions := mentionJIDs(markup); len(mentions) > 0 {
		ci = &waE2E.ContextInfo{MentionedJID: mentions}
	}
	if m.Kind != model.KindText {
		if msg, ok := storedMediaMessage(m.Kind, media, markup, ci); ok {
			return msg
		}
	}
	if ci == nil {
		return &waE2E.Message{Conversation: proto.String(markup)}
	}
	return &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String(markup), ContextInfo: ci}}
}

// editMessage wraps content as the edit of our message id in chat, like
// whatsmeow's BuildEdit but stamped with at (the server-time estimate)
// rather than the local clock.
func editMessage(chat types.JID, id string, content *waE2E.Message, at time.Time) *waE2E.Message {
	return &waE2E.Message{EditedMessage: &waE2E.FutureProofMessage{Message: &waE2E.Message{
		ProtocolMessage: &waE2E.ProtocolMessage{
			Key:           &waCommon.MessageKey{FromMe: proto.Bool(true), ID: proto.String(id), RemoteJID: proto.String(chat.String())},
			Type:          waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(),
			EditedMessage: content,
			TimestampMS:   proto.Int64(at.UnixMilli()),
		},
	}}}
}

// publishEdited publishes the stored message id of chat as an
// EventMessageUpdate and the chat's preview, and returns the message (with
// its sender name). A message that cannot be read is not published.
func (b *Backend) publishEdited(chat, id string) model.Message {
	m, ok := b.storedEdited(chat, id)
	if !ok {
		return model.Message{}
	}
	pub := m
	b.publish(model.Event{Type: model.EventMessageUpdate, ChatID: chat, MessageIDs: []string{id}, Message: &pub})
	b.publishChatUpdate(chat)
	return m
}

// storedEdited reads the stored message id of chat with its sender name;
// false (logged) when it cannot be read.
func (b *Backend) storedEdited(chat, id string) (model.Message, bool) {
	m, err := b.st().Message(chat, id)
	if err != nil {
		b.log.Warnf("edit %s/%s: read back: %v", chat, id, err)
		return model.Message{}, false
	}
	one := []model.Message{m}
	b.fillSenderNames(one)
	return one[0], true
}
