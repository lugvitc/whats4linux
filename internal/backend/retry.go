package backend

import (
	"context"
	"strings"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/proto/waE2E"
)

// RetryMessage never creates another local row or message ID. Rebuild from
// storage so retry also works after a restart, without retaining file bytes.
func (b *Backend) RetryMessage(ctx context.Context, chatID, id string) error {
	ctx, done, err := b.op(ctx)
	if err != nil {
		return err
	}
	defer done()
	chat, err := b.actionChat(chatID)
	if err != nil {
		return err
	}
	if err = validMessageID(id); err != nil {
		return err
	}
	client, err := b.loggedIn()
	if err != nil {
		return err
	}
	chatID = chat.String()
	m, md, err := b.st().MessageWithMedia(chatID, id)
	if err != nil {
		return err
	}
	if !m.FromMe || (m.Status != model.StatusFailed && m.Status != model.StatusUnconfirmed) || m.Deleted || m.ViewOnce {
		return model.ErrNotAllowed
	}
	if err = b.writeRefused(ctx, client, chat); err != nil {
		return err
	}
	var msg *waE2E.Message
	switch m.Kind {
	case model.KindEvent:
		ev, err := b.st().Event(chatID, id)
		if err != nil {
			return err
		}
		if ev.Canceled || ev.PrimaryOnly() || ev.Ended(b.clock()) {
			return model.ErrNotAllowed
		}
		msg = newEventMessage(ev.Draft())
	case model.KindPoll:
		p, err := b.st().Poll(chatID, id)
		if err != nil {
			return err
		}
		msg = client.BuildPollCreation(p.Name, p.Options, p.SelectableCount)
		if p.HideVoterNames || !p.EndTime.IsZero() {
			msg.PollCreationMessageV6 = msg.PollCreationMessage
			msg.PollCreationMessage = nil
			msg.PollCreationMessageV6.HideParticipantName = &p.HideVoterNames
			if !p.EndTime.IsZero() {
				end := p.EndTime.UnixMilli()
				msg.PollCreationMessageV6.EndTime = &end
			}
		}
	case model.KindContact:
		name, phone, found := strings.Cut(m.Text, "\n")
		if !found {
			return model.ErrInvalid
		}
		msg, err = contactCardMessage(name, phone)
		if err != nil {
			return err
		}
	case model.KindText, model.KindImage, model.KindVideo, model.KindDocument, model.KindAudio, model.KindSticker:
		if m.Kind != model.KindText && (md == nil || len(md.MediaKey) == 0 || (md.URL == "" && md.DirectPath == "")) {
			return model.ErrExpired
		}
		ci, err := b.quotedContext(ctx, chat, m.ReplyToID, m.ReplySelection)
		if err != nil {
			return err
		}
		if now := b.serverNow(); needsReupload(m, md, now) {
			fresh, err := b.reuploadMedia(ctx, client, m, *md, now)
			if err != nil {
				return err
			}
			md = &fresh
		}
		msg = outgoingContent(m, md, b.canon, max(m.ForwardingScore, boolInt(m.Forwarded)), ci)
		if md != nil && md.AlbumID != "" {
			associateAlbum(msg, chatID, md.AlbumID)
		}
	default:
		return model.ErrNotAllowed
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	ok, err := b.st().BeginRetry(chatID, id)
	if err != nil {
		return err
	}
	if !ok {
		return model.ErrNotAllowed
	}
	m.Status = model.StatusPending
	b.publish(model.Event{Type: model.EventMessageStatus, ChatID: chatID, MessageIDs: []string{id}, NewStatus: model.StatusPending, Retry: true})
	b.publishChatUpdate(chatID)
	_, err = b.deliverStored(ctx, chat, b.mutateSend(chatID, msg), m, true)
	return err
}
