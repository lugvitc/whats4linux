package backend

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

var _ model.StatusResponses = (*Backend)(nil)
var _ model.StatusPublisher = (*Backend)(nil)

// Derive the destination from the stored update. The broadcast address
// belongs in the quoted key, never in the recipient of a response.
func (b *Backend) statusTarget(id string) (types.JID, error) {
	m, err := b.storedMessage(model.StatusBroadcastJID, id)
	if err != nil {
		return types.EmptyJID, err
	}
	to, err := parseJID(m.SenderID)
	if err != nil || !isDirect(to) || m.Deleted || m.FromMe || !m.At.After(b.now().Add(-statusWindow)) {
		return types.EmptyJID, model.ErrNotAllowed
	}
	return to.ToNonAD(), nil
}

func (b *Backend) ReplyStatus(ctx context.Context, id, text string) error {
	ctx, done, err := b.op(ctx)
	if err != nil {
		return err
	}
	defer done()
	text = strings.TrimSpace(text)
	if text == "" || len(text) > maxTextBytes {
		return model.ErrInvalid
	}
	client, err := b.loggedIn()
	if err != nil {
		return err
	}
	to, err := b.statusTarget(id)
	if err != nil {
		return err
	}
	ci, err := b.quotedContext(ctx, types.StatusBroadcastJID, id, "")
	if err != nil {
		return err
	}
	ci.RemoteJID = proto.String(model.StatusBroadcastJID)
	msg := &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String(text), ContextInfo: ci}}
	_, err = b.sendAndStore(ctx, client, to, msg, nil, "")
	return err
}

func (b *Backend) LikeStatus(ctx context.Context, id string, like bool) error {
	ctx, done, err := b.op(ctx)
	if err != nil {
		return err
	}
	defer done()
	client, err := b.loggedIn()
	if err != nil {
		return err
	}
	to, err := b.statusTarget(id)
	if err != nil {
		return err
	}
	if err = b.writeRefused(ctx, client, to); err != nil {
		return err
	}
	emoji := ""
	if like {
		emoji = "❤️"
	}
	msg := client.BuildReaction(types.StatusBroadcastJID, to, id, emoji)
	msg.ReactionMessage.SenderTimestampMS = proto.Int64(b.senderStampMS())
	if _, err = b.sendMessage(ctx, to, msg, whatsmeow.SendRequestExtra{}); err != nil {
		return err
	}
	own, at := b.ownJID(), reactionTime(msg, b.serverNow())
	b.reactTimes().record(reactionTimeKey(model.StatusBroadcastJID, id, own), unixMS(at))
	if err := b.st().AddReaction(model.StatusBroadcastJID, id, own, emoji); err != nil {
		return fmt.Errorf("backend: store status like: %w", err)
	}
	b.publish(model.Event{Type: model.EventReaction, ChatID: model.StatusBroadcastJID, MessageIDs: []string{id}, SenderID: own, Emoji: emoji, At: at})
	return nil
}

type statusPrivacyReader interface {
	GetStatusPrivacy(context.Context) ([]types.StatusPrivacy, error)
}

func fetchStatusAudience(ctx context.Context, client waClient) (model.StatusAudience, error) {
	var a model.StatusAudience
	reader, ok := client.(statusPrivacyReader)
	if !ok {
		return a, model.ErrUnsupported
	}
	options, err := reader.GetStatusPrivacy(ctx)
	if err != nil {
		return a, err
	}
	if len(options) == 0 {
		return a, model.ErrNotAllowed
	}
	p := options[0]
	switch p.Type {
	case types.StatusPrivacyTypeContacts, types.StatusPrivacyTypeBlacklist, types.StatusPrivacyTypeWhitelist:
		a.Mode = string(p.Type)
	default:
		return a, model.ErrNotAllowed
	}
	for _, j := range p.List {
		a.List = append(a.List, j.String())
	}
	slices.Sort(a.List)
	return a, nil
}

func (b *Backend) StatusPrivacy(ctx context.Context) (model.StatusAudience, error) {
	ctx, done, err := b.op(ctx)
	if err != nil {
		return model.StatusAudience{}, err
	}
	defer done()
	client, err := b.loggedIn()
	if err != nil {
		return model.StatusAudience{}, err
	}
	return fetchStatusAudience(ctx, client)
}

func (b *Backend) PostStatus(ctx context.Context, p model.StatusPost) error {
	ctx, done, err := b.op(ctx)
	if err != nil {
		return err
	}
	defer done()
	client, err := b.loggedIn()
	if err != nil {
		return err
	}
	check := func() error {
		current, err := fetchStatusAudience(ctx, client)
		if err != nil {
			return err
		}
		if current.Mode != p.Audience.Mode || !slices.Equal(current.List, p.Audience.List) || current.Mode == "whitelist" && len(current.List) == 0 {
			return fmt.Errorf("%w: status audience empty or changed", model.ErrNotAllowed)
		}
		return nil
	}
	if err := check(); err != nil {
		return err
	}
	var msg *waE2E.Message
	var data []byte
	var mime string
	if p.Media != nil {
		if p.Media.Kind != model.KindImage && p.Media.Kind != model.KindVideo {
			return model.ErrInvalid
		}
		msg, data, mime, err = b.uploadMessage(ctx, client, types.StatusBroadcastJID, *p.Media, model.SendOptions{}, false)
		if err != nil {
			return err
		}
		if err := check(); err != nil {
			return err
		}
	} else {
		text := strings.TrimSpace(p.Text)
		if text == "" || utf8.RuneCountInString(text) > 700 {
			return model.ErrInvalid
		}
		msg = &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String(text), BackgroundArgb: proto.Uint32(p.Background | 0xff000000), TextArgb: proto.Uint32(0xffffffff), Font: waE2E.ExtendedTextMessage_FontType(p.Font).Enum()}}
	}
	_, err = b.sendAndStore(ctx, client, types.StatusBroadcastJID, msg, data, mime)
	return err
}

func (b *Backend) OwnStatus(ctx context.Context) (model.StatusGroup, error) {
	ctx, done, err := b.op(ctx)
	if err != nil {
		return model.StatusGroup{}, err
	}
	defer done()
	var group model.StatusGroup
	all, err := b.statusMessages(ctx, b.now().Add(-statusWindow))
	if err != nil {
		return group, err
	}
	for _, m := range all {
		if !m.FromMe || m.Deleted || unsent(m) || !m.At.After(b.now().Add(-statusWindow)) {
			continue
		}
		group.SenderID = m.SenderID
		group.Updates = append(group.Updates, m)
	}
	slices.SortFunc(group.Updates, func(a, c model.Message) int { return model.CursorOf(a).Compare(model.CursorOf(c)) })
	if n := len(group.Updates); n > 0 {
		group.LastAt = group.Updates[n-1].At
		b.enrichStatuses(group.Updates)
	}
	return group, nil
}
