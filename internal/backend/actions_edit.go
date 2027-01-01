package backend

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/socket"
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
// stored message (an unconfirmed earlier edit whose text is put back is
// queued for its re-send again). When the outcome is unknown (timed out, not connected,
// or the socket failed or dropped around the write) the new text stays,
// is returned with an error matching model.ErrUnconfirmed, and the edit is
// sent once more (queueEditResend). The send intent is stored with the edit,
// so a restart restores the old text and resumes the send. Errors:
// model.ErrInvalid (blank, oversized or invalid UTF-8 markup, malformed
// IDs), model.ErrNotFound, model.ErrNotAllowed (not ours, unsent, deleted,
// a notice, forwarded, view-once, not a text or captioned media, a chat
// other than direct or group, a contact we blocked or a group we left), model.ErrExpired (older than the server's
// edit window by serverNow). Performs network and disk I/O; never call it
// on the GTK main thread.
func (b *Backend) EditMessage(ctx context.Context, chatID, messageID, markup string) (model.Message, error) {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return model.Message{}, opErr
	}
	defer done()
	client, err := b.loggedIn()
	if err != nil {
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
	if err := b.writeRefused(ctx, client, chat); err != nil {
		return model.Message{}, err
	}
	if b.serverNow().Sub(old.At) >= editServerWindow {
		return model.Message{}, fmt.Errorf("%w: edit window of %s/%s", model.ErrExpired, id, messageID)
	}
	ci := withGroupMentions(b.mentionContext(ctx, chat, markup, nil, nil), markup, old.Entities)
	content := editContent(old, media, markup, ci)
	var body converted
	fillContent(&body, content, b.canon)
	if strings.TrimSpace(body.msg.Text) == "" {
		return model.Message{}, fmt.Errorf("%w: empty edit", model.ErrInvalid)
	}
	previous, previousErr := b.st().PendingEdit(id, messageID)
	if previousErr != nil && !errors.Is(previousErr, store.ErrNotFound) {
		return model.Message{}, previousErr
	}
	mentionMutator(b, id, content) // LID members of LID-addressed groups
	msg := editMessage(chat, messageID, content, b.serverNow())
	payload, err := proto.Marshal(msg)
	if err != nil {
		return model.Message{}, fmt.Errorf("backend: marshal edit: %w", err)
	}
	pending, err := b.st().StageEdit(old, body.msg.Text, body.msg.Entities, payload)
	if err != nil {
		return model.Message{}, err
	}
	// After the store: a re-send of an earlier edit that has not read the
	// text yet sees ours and stops; one in flight is cancelled.
	dropped, hadResend := b.cancelEditResend(id, messageID)
	edited := b.publishEdited(id, messageID)
	if _, err := b.sendMutated(ctx, chat, msg, whatsmeow.SendRequestExtra{}); err != nil {
		if !sendNeverLeft(err) {
			// The stanza may have reached the server: the others may see
			// the new text, so it stays, and it is sent once more
			// (idempotent) to settle it.
			b.queueEditResend(queuedEdit{chat: chat, id: messageID, text: body.msg.Text, msg: msg, payload: payload})
			return edited, fmt.Errorf("backend: edit: %w", err)
		}
		var prior *store.PendingEdit
		if hadResend && dropped.text == old.Text && dropped.attempts < editResendAttempts && previousErr == nil {
			prior = &previous
		}
		restored, rerr := b.st().RestoreStagedEdit(id, messageID, body.msg.Text, old.Text, old.Entities, old.Edited, payload, prior)
		if rerr != nil {
			b.log.Warnf("edit %s/%s: restore after failed send: %v", id, messageID, rerr)
		}
		// Not restored: edited again (or revoked) meanwhile and already
		// published; that state stands.
		var cur model.Message
		if restored {
			cur = b.publishEdited(id, messageID)
			// The text put back is that of an unconfirmed edit whose
			// re-send ours dropped: it still needs settling.
			if hadResend && dropped.text == old.Text && dropped.attempts < editResendAttempts {
				b.queueEditResend(dropped)
			}
		} else {
			cur, _ = b.storedEdited(id, messageID)
		}
		if cur.ID == "" {
			cur = old
		}
		return cur, fmt.Errorf("backend: edit: %w", err)
	}
	if err := b.st().ClearPendingEdit(id, messageID, pending.Payload); err != nil {
		return edited, fmt.Errorf("backend: clear sent edit: %w", err)
	}
	return edited, nil
}

// sendNeverLeft reports whether a failed edit send certainly did not
// reach the server, so the edit can be reverted locally. Anything that
// may have been written keeps the new text (model.ErrUnconfirmed) and is
// sent once more (queueEditResend). nil is not a failure (false). Where
// whatsmeow's SendMessage fails (send.go, request.go, client.go,
// socket/), and what it means:
//
//	error                                      where                                outcome
//	ErrNotReady (no client)                    before SendMessage                   never left
//	ErrNotLoggedIn, ErrRecipientADJID,         SendMessage's own checks             never left
//	  ErrUnknownServer
//	ErrIQTimedOut, *IQError,                   group/device/LID lookups (IQs),      never left
//	  ErrRecipientNotOnWhatsApp,               encryption and marshalling, all
//	  ErrNoPermissionInGroup, encryption       before the message is written
//	  and store errors
//	ErrServerReturnedError                     the server answered with an error    never applied
//	ErrNotConnected                            no socket at the first write, or at  unknown
//	                                           the re-send after a reconnect
//	                                           (retryFrame): indistinguishable
//	socket.ErrSocketClosed, net/io/syscall     the write itself (possibly partial)  unknown
//	  write errors, "failed to send message    or the re-send after a reconnect
//	  node: …"
//	ErrMessageTimedOut, context errors         waiting for the server's answer      unknown
//	*DisconnectedError                         the socket dropped after the write   unknown
//
// Errors not listed count as never left unless they wrap one of the
// unknown ones.
func sendNeverLeft(err error) bool {
	return err != nil && !sendMayHaveLeft(err)
}

// sendMayHaveLeft reports whether a send error leaves the outcome unknown
// (the table at sendNeverLeft).
func sendMayHaveLeft(err error) bool {
	if err == nil {
		return false
	}
	var disc *whatsmeow.DisconnectedError
	var netErr net.Error
	for _, unknown := range unknownSendErrs {
		if errors.Is(err, unknown) {
			return true
		}
	}
	return errors.As(err, &disc) || errors.As(err, &netErr) ||
		strings.Contains(err.Error(), "failed to send message node")
}

// unknownSendErrs are the sentinel errors of an unknown send outcome.
var unknownSendErrs = []error{
	whatsmeow.ErrMessageTimedOut,
	context.DeadlineExceeded,
	context.Canceled,
	whatsmeow.ErrNotConnected,
	socket.ErrSocketClosed,
	net.ErrClosed,
	io.EOF,
	io.ErrUnexpectedEOF,
	io.ErrClosedPipe,
	syscall.EPIPE,
	syscall.ECONNRESET,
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
	case m.Deleted || m.Kind == model.KindDeleted || m.Kind.IsNotice() || unsent(m):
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
func editContent(m model.Message, media *store.Media, markup string, ci *waE2E.ContextInfo) *waE2E.Message {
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
