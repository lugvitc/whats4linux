package backend

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"github.com/lugvitc/whats4linux/internal/textfmt"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

// Forwarding (wave 3): a stored message is sent again to other chats,
// rebuilt from the store. Recent media keeps its server reference (media
// key, direct path, hashes), so nothing is uploaded again; media whose key
// is older than forwardReuploadAge is uploaded again first (the CDN drops
// old media). Like WhatsApp, a
// forward of someone else's message (or of a forward) is labelled
// "Forwarded" with the forwarding score raised by one; a forward of our
// own original message is not labelled.

var _ model.MessageForwarder = (*Backend)(nil)

// ForwardMessage sends a copy of message messageID of chatID to each of
// toChatIDs (model.MessageForwarder), in order, through the normal send
// path (pending echo, EventNewMessage, then EventMessageStatus). Errors:
// model.ErrInvalid (no target, more than model.MaxForwardChats,
// duplicates or malformed JIDs), model.ErrNotFound, model.ErrNotAllowed
// (a deleted, unsent, notice, view-once or non-forwardable message, media
// without its server reference, a target that is not a direct or group
// chat, or more than one target for a message forwarded many times),
// model.ErrExpired (old media the server no longer has). When
// some targets fail, an error names them (a target we may not write to,
// writeRefused: a blocked contact or a group we left, fails alone with
// model.ErrNotAllowed and nothing is stored for it); every copy that was stored is
// returned (those whose send failed with model.StatusFailed or StatusUnconfirmed), so a caller
// does not send them again. Performs network and disk I/O; never
// call it on the GTK main thread.
func (b *Backend) ForwardMessage(ctx context.Context, chatID, messageID string, toChatIDs []string) ([]model.Message, error) {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return nil, opErr
	}
	defer done()
	client, err := b.loggedIn()
	if err != nil {
		return nil, err
	}
	chat, err := b.actionChat(chatID)
	if err != nil {
		return nil, err
	}
	if err := validMessageID(messageID); err != nil {
		return nil, err
	}
	m, media, err := b.st().MessageWithMedia(chat.String(), messageID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, fmt.Errorf("%w: message %s/%s", model.ErrNotFound, chat, messageID)
	} else if err != nil {
		return nil, err
	}
	if err := forwardable(m, media); err != nil {
		return nil, err
	}
	targets, err := b.forwardTargets(toChatIDs, m)
	if err != nil {
		return nil, err
	}
	if now := b.serverNow(); needsReupload(m, media, now) {
		fresh, err := b.reuploadMedia(ctx, client, m, *media, now)
		if err != nil {
			return nil, err
		}
		media = &fresh
	}
	content := forwardContent(m, media, b.canon)
	var out []model.Message
	var failed []string
	var errs []error
	for _, to := range targets {
		if err := ctx.Err(); err != nil {
			failed, errs = append(failed, to.String()), append(errs, err)
			continue
		}
		sent, err := b.sendAndStore(ctx, client, to, proto.Clone(content).(*waE2E.Message), sentFile{})
		if err != nil {
			failed, errs = append(failed, to.String()), append(errs, err)
			if ok, _ := b.st().HasMessage(sent.ChatID, sent.ID); ok {
				out = append(out, sent) // stored as failed: no second copy
			}
			continue
		}
		out = append(out, sent)
	}
	if len(errs) > 0 {
		return out, fmt.Errorf("backend: forward to %s: %w", strings.Join(failed, ", "), errors.Join(errs...))
	}
	return out, nil
}

// forwardable reports why m cannot be forwarded (nil = it can): view.CanForward,
// plus media must still have its server reference.
func forwardable(m model.Message, media *store.Media) error {
	switch {
	case m.Deleted || m.Kind == model.KindDeleted || m.Kind.IsNotice() || (m.FromMe && unsent(m)):
		return fmt.Errorf("%w: forward a deleted, unsent or notice message", model.ErrNotAllowed)
	case m.ViewOnce:
		return fmt.Errorf("%w: forward a view-once message", model.ErrNotAllowed)
	}
	switch m.Kind {
	case model.KindText:
		if strings.TrimSpace(m.Text) == "" {
			return fmt.Errorf("%w: forward an empty message", model.ErrNotAllowed)
		}
		return nil
	case model.KindImage, model.KindVideo, model.KindAudio, model.KindDocument, model.KindSticker:
		if media == nil || !media.CanDownload() && (len(media.MediaKey) == 0 || media.URL == "") {
			return fmt.Errorf("%w: forward media that is no longer available", model.ErrNotAllowed)
		}
		return nil
	}
	return fmt.Errorf("%w: forward a message of kind %d", model.ErrNotAllowed, m.Kind)
}

// forwardTargets validates and canonicalises the target chats of a
// forward of m.
func (b *Backend) forwardTargets(ids []string, m model.Message) ([]types.JID, error) {
	if len(ids) == 0 || len(ids) > model.MaxForwardChats {
		return nil, fmt.Errorf("%w: forward to %d chats (1..%d)", model.ErrInvalid, len(ids), model.MaxForwardChats)
	}
	if len(ids) > 1 && m.ForwardingScore >= model.ForwardedManyScore {
		return nil, fmt.Errorf("%w: a message forwarded many times goes to one chat at a time", model.ErrNotAllowed)
	}
	seen := make(map[string]bool, len(ids))
	out := make([]types.JID, 0, len(ids))
	for _, id := range ids {
		j, err := b.actionChat(id)
		if err != nil {
			return nil, err
		}
		if j.Server != types.GroupServer && !isDirect(j) {
			return nil, fmt.Errorf("%w: forward to %s", model.ErrNotAllowed, j.Server)
		}
		if seen[j.String()] {
			return nil, fmt.Errorf("%w: duplicate forward target %s", model.ErrInvalid, j)
		}
		seen[j.String()] = true
		out = append(out, j)
	}
	return out, nil
}

// forwardScore is the forwarding score a forward of m carries (0 = not
// labelled): one more than m's, unless m is our own original.
func forwardScore(m model.Message) int {
	if m.FromMe && !m.Forwarded && m.ForwardingScore == 0 {
		return 0
	}
	return max(m.ForwardingScore, boolInt(m.Forwarded)) + 1
}

// boolInt is 1 for true.
func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

// forwardContent is the message a forward of m sends: its text (as
// markup, mentions kept as the text shows them: forwardMentionJID, with
// pnOf mapping a LID to its phone number) or its media rebuilt from the
// media row with the caption, and the forwarding context.
func forwardContent(m model.Message, media *store.Media, pnOf func(types.JID) types.JID) *waE2E.Message {
	return outgoingContent(m, media, pnOf, forwardScore(m), nil)
}

// Retries keep the original score and quoted context. Forwarding increments
// the score and starts a new context.
func outgoingContent(m model.Message, media *store.Media, pnOf func(types.JID) types.JID, score int, ci *waE2E.ContextInfo) *waE2E.Message {
	if score > 0 {
		if ci == nil {
			ci = &waE2E.ContextInfo{}
		}
		ci.IsForwarded, ci.ForwardingScore = proto.Bool(true), proto.Uint32(uint32(score))
	}
	var mentions []string
	for _, e := range m.Entities {
		if e.Type == textfmt.Mention && e.Data != "" && !mentionsGroup(m.Text, e) {
			mentions = append(mentions, forwardMentionJID(m.Text, e, pnOf))
		}
	}
	if len(mentions) > 0 {
		if ci == nil {
			ci = &waE2E.ContextInfo{}
		}
		ci.MentionedJID = mentions
	}
	markup := textfmt.Format(m.Text, m.Entities)
	ci = withGroupMentions(ci, markup, m.Entities)
	if msg, ok := storedMediaMessage(m.Kind, media, markup, ci); ok {
		return msg
	}
	if ci == nil {
		return &waE2E.Message{Conversation: proto.String(markup)}
	}
	return &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String(markup), ContextInfo: ci}}
}

// mentionsGroup reports whether mention entity e of text names a group, which
// does not belong in MentionedJID: that lists people. Older rows may hold a
// person for the digits of a group token.
func mentionsGroup(text string, e model.Entity) bool {
	_, group := textfmt.MentionToken(text, e.Offset)
	return group || strings.HasSuffix(e.Data, "@"+types.GroupServer)
}

// forwardMentionJID is the JID a forward mentions for mention entity e of
// text: e.Data (stored as the phone-number JID) unless the text shows other
// digits that are the LID of that same person. A mention received in a
// LID-addressed group keeps "@<LID digits>" in its text, and recipients
// link a mention by those digits, so it is sent as that LID — but only
// when pnOf (the LID store; nil = none) maps "<digits>@lid" to e.Data;
// other digits (an unknown LID, someone else's) keep e.Data.
func forwardMentionJID(text string, e model.Entity, pnOf func(types.JID) types.JID) string {
	if e.Offset < 0 || e.Length < 2 || e.Offset+e.Length > len(text) || pnOf == nil {
		return e.Data
	}
	span := text[e.Offset : e.Offset+e.Length]
	digits := span[1:]
	if span[0] != '@' || strings.Trim(digits, "0123456789") != "" {
		return e.Data
	}
	if user, _, ok := strings.Cut(e.Data, "@"); !ok || user == digits {
		return e.Data
	}
	lid := types.NewJID(digits, types.HiddenUserServer)
	if pn := pnOf(lid); pn.Server != types.DefaultUserServer || pn.ToNonAD().String() != e.Data {
		return e.Data
	}
	return lid.String()
}
