package backend

import (
	"os"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"go.mau.fi/whatsmeow/types"
)

func init() { registerEnricher("quote", enrichQuotes) }

// Seams so tests count the store reads of one enrich call.
var (
	messagesByIDSeam = func(st *store.Store, chatID string, ids []string) (map[string]model.Message, error) {
		return st.MessagesByID(chatID, ids)
	}
	thumbnailsForSeam = func(st *store.Store, chatID string, ids []string) (map[string][]byte, error) {
		return st.ThumbnailsFor(chatID, ids)
	}
)

// quoted reports whether m shows a quote: a reply that is not deleted and
// not a pin notice (whose ReplyToID is the pinned message).
func quoted(m model.Message) bool {
	return m.ReplyToID != "" && m.Quote == nil && !m.Deleted &&
		m.Kind != model.KindDeleted && !m.Kind.IsNotice()
}

// hasQuoteThumb reports the kinds whose quote shows a thumbnail.
func hasQuoteThumb(k model.MessageKind) bool {
	return k == model.KindImage || k == model.KindVideo || k == model.KindSticker
}

// enrichQuotes attaches Quote to every reply of the batch that has none:
// the stored original (KindDeleted when revoked, with entities, file name
// and, for images, videos and stickers, the cached thumbnail file), or —
// when the original is not stored or is a Hidden row — a Missing quote
// built from the reply's own snippet (ReplyToSender, ReplyToKind,
// ReplyToText). One MessagesByID
// read for the batch, plus one ThumbnailsFor read for quoted media whose
// thumbnail file is not cached yet (written to the thumbnail cache). A
// store error is logged and leaves every Quote nil. No network.
func enrichQuotes(b *Backend, chatID string, msgs []model.Message) {
	st := b.st()
	if st == nil {
		return
	}
	var ids []string
	for i := range msgs {
		if quoted(msgs[i]) {
			ids = append(ids, msgs[i].ReplyToID)
		}
	}
	if len(ids) == 0 {
		return
	}
	found, err := messagesByIDSeam(st, chatID, ids)
	if err != nil {
		b.log.Warnf("enrich quotes of %s: %v", chatID, err)
		return
	}
	thumbs := b.quoteThumbs(st, chatID, found)
	own := b.ownJIDs()
	quotes := make(map[string]*model.Quote, len(found)) // one pointer per original
	for i := range msgs {
		m := &msgs[i]
		if !quoted(*m) {
			continue
		}
		if q, ok := quotes[m.ReplyToID]; ok {
			m.Quote = selectedQuote(q, m.ReplySelection)
			continue
		}
		orig, ok := found[m.ReplyToID]
		if !ok || store.Hidden(orig) {
			m.Quote = missingQuote(*m, own)
			continue
		}
		q := &model.Quote{
			MessageID: orig.ID, SenderID: orig.SenderID, FromMe: orig.FromMe || own[orig.SenderID],
			Kind: orig.Kind, Text: orig.Text, Entities: orig.Entities, FileName: orig.FileName,
			ThumbPath: thumbs[orig.ID],
		}
		quotes[m.ReplyToID] = q
		m.Quote = selectedQuote(q, m.ReplySelection)
	}
}

// Replies to the same message may quote different excerpts. The cached
// full quote is shared, so never mutate it.
func selectedQuote(full *model.Quote, selection string) *model.Quote {
	if selection != "" {
		if q := full.WithSelection(selection); q.Partial {
			return &q
		}
	}
	return full
}

// missingQuote is the quote of reply m whose original is not stored.
func missingQuote(m model.Message, own map[string]bool) *model.Quote {
	return &model.Quote{
		MessageID: m.ReplyToID, SenderID: m.ReplyToSender, FromMe: m.ReplyToSender != "" && own[m.ReplyToSender],
		Kind: m.ReplyToKind, Text: m.ReplyToText, Missing: true,
	}
}

// quoteThumbs returns the thumbnail files of the quoted images, videos and
// stickers in found, keyed by message ID: the cached file when it exists,
// else the stored preview written to the cache (one batch read). Messages
// without a preview (or with the "unavailable" marker) are absent.
func (b *Backend) quoteThumbs(st *store.Store, chatID string, found map[string]model.Message) map[string]string {
	out := map[string]string{}
	var need []string
	for id, m := range found {
		if !hasQuoteThumb(m.Kind) {
			continue
		}
		path := b.thumbCachePath(chatID, id)
		if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
			out[id] = path
			continue
		}
		need = append(need, id)
	}
	if len(need) == 0 {
		return out
	}
	blobs, err := thumbnailsForSeam(st, chatID, need)
	if err != nil {
		b.log.Warnf("enrich quote thumbnails of %s: %v", chatID, err)
		return out
	}
	for id, data := range blobs {
		if isUnavailableThumbnail(data) {
			continue
		}
		path := b.thumbCachePath(chatID, id)
		if err := writeFileAtomic(path, data); err != nil {
			b.log.Warnf("cache quote thumbnail %s: %v", id, err)
			continue
		}
		out[id] = path
	}
	return out
}

// ownJIDs is the set of JIDs that are us: the canonical phone-number JID
// and our LID (both without device). Empty when not logged in.
func (b *Backend) ownJIDs() map[string]bool {
	own := map[string]bool{}
	if pn := b.ownJID(); pn != "" {
		own[pn] = true
	}
	if c := b.client(); c != nil && c.DeviceStore() != nil {
		if lid := c.DeviceStore().GetLID(); !lid.IsEmpty() && lid.User != "" {
			own[types.JID{User: lid.User, Server: types.HiddenUserServer}.String()] = true
		}
	}
	return own
}
