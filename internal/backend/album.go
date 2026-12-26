package backend

import (
	"context"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

var _ model.AlbumSender = (*Backend)(nil)

func associateAlbum(msg *waE2E.Message, chat, id string) {
	if msg.MessageContextInfo == nil {
		msg.MessageContextInfo = &waE2E.MessageContextInfo{}
	}
	msg.MessageContextInfo.MessageAssociation = &waE2E.MessageAssociation{
		AssociationType:  waE2E.MessageAssociation_MEDIA_ALBUM.Enum(),
		ParentMessageKey: &waCommon.MessageKey{RemoteJID: proto.String(chat), FromMe: proto.Bool(true), ID: proto.String(id)},
	}
}

// reportFailure tells the observer of an album's file that it is not sent.
func reportFailure(ctx context.Context, err error) {
	if ctx == nil || ctx.Err() != nil {
		return // cancelled: its owner knows
	}
	if o := model.UploadFrom(ctx); o != nil {
		o.Fail(err)
	}
}

// SendAlbum uploads serially. A cancelled or failed upload never contributes
// to the counts. Every surviving item still has its own ID, caption and
// receipts. The parent is protocol bookkeeping, not a visible chat message.
func (b *Backend) SendAlbum(ctx context.Context, chatID string, items []model.AlbumItem, opts model.SendOptions) []model.AlbumResult {
	result := make([]model.AlbumResult, len(items))
	fail := func(err error) []model.AlbumResult {
		for i := range result {
			if result[i].Err == nil {
				result[i].Err = err
			}
		}
		return result
	}
	ctx, done, err := b.op(ctx)
	if err != nil {
		return fail(err)
	}
	defer done()
	client, err := b.loggedIn()
	if err != nil {
		return fail(err)
	}
	chat, err := parseJID(chatID)
	if err != nil {
		return fail(model.ErrInvalid)
	}
	if chat.Server == types.NewsletterServer {
		return fail(model.ErrUnsupported)
	}
	type child struct {
		msg   *waE2E.Message
		file  sentFile
		id    string
		index int
	}
	var ready []child
	for i, it := range items {
		if err := ctx.Err(); err != nil {
			return fail(err)
		}
		if !it.Attachment.AlbumEligible() || it.Context == nil {
			result[i].Err = model.ErrInvalid
			reportFailure(it.Context, model.ErrInvalid)
			continue
		}
		if err := it.Context.Err(); err != nil {
			result[i].Err = err
			continue
		}
		part, cancel := context.WithCancel(it.Context)
		stop := context.AfterFunc(ctx, cancel)
		msg, file, err := b.uploadMessage(part, client, chat, it.Attachment, opts, true)
		stop()
		cancel()
		if err != nil {
			result[i].Err = err
			if ctx.Err() == nil {
				reportFailure(it.Context, err)
			}
			continue
		}
		ready = append(ready, child{msg: msg, file: file, index: i})
	}
	if err := ctx.Err(); err != nil {
		return fail(err)
	}
	if len(ready) == 0 {
		return result
	}
	if err := b.writeRefused(ctx, client, chat); err != nil {
		return fail(err)
	}
	var photos, videos uint32
	committed := ready[:0]
	for _, ch := range ready {
		itemCtx := items[ch.index].Context
		ch.id = client.GenerateMessageID()
		hook := model.UploadFrom(itemCtx)
		if itemCtx.Err() != nil || (hook != nil && !hook.BeginSend(ch.id)) {
			result[ch.index].Err = context.Canceled
			continue
		}
		if ch.msg.GetImageMessage() != nil {
			photos++
		} else {
			videos++
		}
		committed = append(committed, ch)
	}
	if len(committed) > 1 {
		parent := client.GenerateMessageID()
		header := &waE2E.Message{AlbumMessage: &waE2E.AlbumMessage{ExpectedImageCount: &photos, ExpectedVideoCount: &videos}}
		if _, err = b.sendMutated(ctx, chat, b.mutateSend(chat.String(), header), whatsmeow.SendRequestExtra{ID: parent}); err != nil {
			return fail(err)
		}
		for _, ch := range committed {
			associateAlbum(ch.msg, chat.String(), parent)
		}
	}
	for _, ch := range committed {
		r := &result[ch.index]
		r.Message, r.Err = b.sendWithID(ctx, client, chat, ch.msg, ch.id, ch.file)
	}
	return result
}
