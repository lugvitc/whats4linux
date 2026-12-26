package backend

import (
	"context"
	"fmt"

	"github.com/lugvitc/whats4linux/internal/model"
)

var (
	_ model.MediaGallery       = (*Backend)(nil)
	_ model.GlobalMediaGallery = (*Backend)(nil)
)

// maxGalleryChatLen bounds the chat JIDs accepted from the UI.
const maxGalleryChatLen = 1024

// galleryKinds maps a gallery section to the message kinds it lists and
// whether it lists messages with links: Media → images and videos (GIFs
// are videos), Docs → documents, Links → messages carrying a URL entity.
// Any other value is an error wrapping model.ErrInvalid.
func galleryKinds(k model.GalleryKind) (kinds []model.MessageKind, links bool, err error) {
	switch k {
	case model.GalleryMedia:
		return []model.MessageKind{model.KindImage, model.KindVideo}, false, nil
	case model.GalleryDocs:
		return []model.MessageKind{model.KindDocument}, false, nil
	case model.GalleryLinks:
		return nil, true, nil
	}
	return nil, false, fmt.Errorf("%w: gallery kind %d", model.ErrInvalid, k)
}

// ChatGallery pages a chat's media, links or documents newest→oldest,
// strictly before `before` (nil = newest); limit is clamped to 1..200.
// Deleted messages are left out. Incoming messages carry sender names and
// the aux data of the registered enrichers (Media once the media enricher
// is merged; nil otherwise). The chat is taken in its canonical form (a
// mapped LID reads its phone-number chat). Errors: model.ErrInvalid for an
// unknown kind or an empty, oversized or unparsable chat JID, ErrClosed,
// ErrNotReady after logout, context errors and store errors. Disk I/O only;
// never call it on the GTK main thread.
func (b *Backend) ChatGallery(ctx context.Context, chatID string, kind model.GalleryKind, limit int, before *model.Cursor) ([]model.Message, error) {
	_, done, err := b.op(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	kinds, links, err := galleryKinds(kind)
	if err != nil {
		return nil, err
	}
	if chatID == "" || len(chatID) > maxGalleryChatLen {
		return nil, fmt.Errorf("%w: chat JID of %d bytes", model.ErrInvalid, len(chatID))
	}
	j, err := parseJID(chatID)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", model.ErrInvalid, err)
	}
	id := b.canon(j).String()
	msgs, err := b.st().GalleryMessages(id, kinds, links, limit, before)
	if err != nil {
		return nil, err
	}
	b.fillSenderNames(msgs)
	b.enrich(id, msgs)
	return msgs, nil
}

// GlobalGallery pages media, links, or documents across all chats
// newest→oldest, strictly before `before` (nil = newest).
func (b *Backend) GlobalGallery(ctx context.Context, kind model.GalleryKind, limit int, before *model.Cursor) ([]model.Message, error) {
	_, done, err := b.op(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	kinds, links, err := galleryKinds(kind)
	if err != nil {
		return nil, err
	}
	msgs, err := b.st().GlobalGalleryMessages(kinds, links, limit, before)
	if err != nil {
		return nil, err
	}
	b.fillSenderNames(msgs)
	byChat := make(map[string][]int)
	for i := range msgs {
		byChat[msgs[i].ChatID] = append(byChat[msgs[i].ChatID], i)
	}
	for chatID, idxs := range byChat {
		sub := make([]model.Message, len(idxs))
		for j, idx := range idxs {
			sub[j] = msgs[idx]
		}
		b.enrich(chatID, sub)
		for j, idx := range idxs {
			msgs[idx] = sub[j]
		}
	}
	return msgs, nil
}
