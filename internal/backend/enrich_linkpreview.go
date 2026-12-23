package backend

import (
	"bytes"
	"crypto/sha256"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
)

func init() { registerEnricher("linkpreview", enrichLinkPreviews) }

// linkPreviewsForSeam reads the link previews of a batch (a seam so tests
// count queries).
var linkPreviewsForSeam = func(st *store.Store, chatID string, ids []string) (map[string]store.LinkPreview, error) {
	return st.LinkPreviewsFor(chatID, ids)
}

// enrichLinkPreviews attaches LinkPreview to every text message of the
// batch that has a stored preview card and none attached yet, with one
// LinkPreviewsFor read for the batch. An embedded (or already downloaded)
// poster is written to the thumbnail cache (content-addressed, reused)
// and set as ThumbPath; HasPoster is also set when only a download
// reference was shipped (model.LinkPreviewer fetches it), and cleared when
// the embedded poster cannot be cached and there is no such reference. Deleted
// messages get none. A store error is logged and leaves every preview nil.
// No network.
func enrichLinkPreviews(b *Backend, chatID string, msgs []model.Message) {
	st := b.st()
	if st == nil {
		return
	}
	var ids []string
	for i := range msgs {
		if previewable(msgs[i]) {
			ids = append(ids, msgs[i].ID)
		}
	}
	if len(ids) == 0 {
		return
	}
	lps, err := linkPreviewsForSeam(st, chatID, ids)
	if err != nil {
		b.log.Warnf("enrich link previews of %s: %v", chatID, err)
		return
	}
	for i := range msgs {
		m := &msgs[i]
		lp, ok := lps[m.ID]
		if !ok || !previewable(*m) {
			continue
		}
		downloadable := lp.DirectPath != "" && len(lp.MediaKey) > 0
		out := &model.LinkPreview{URL: lp.URL, Title: lp.Title, Description: lp.Description,
			HasPoster:       len(lp.Thumbnail) > 0 || downloadable,
			HasLargerPoster: hasLargerPoster(lp)}
		if len(lp.Thumbnail) > 0 {
			if path, err := writeCacheFile(b.paths.thumbs, lp.Thumbnail, thumbnailExt); err == nil {
				out.ThumbPath = path
			} else {
				// Without a download reference nothing can produce the
				// poster later: reserve no poster area.
				out.HasPoster = downloadable
				b.log.Warnf("cache link preview poster %s: %v", m.ID, err)
			}
		}
		m.LinkPreview = out
	}
}

// previewable reports whether m may carry a link preview card: a text
// message that is not deleted and has none attached.
func previewable(m model.Message) bool {
	return m.LinkPreview == nil && m.Kind == model.KindText && !m.Deleted && m.ID != ""
}

// When WhatsApp sends both a tiny JPEG and a reference, the hash identifies
// the referenced poster. Once cached it replaces the JPEG in the same column.
func hasLargerPoster(lp store.LinkPreview) bool {
	if lp.DirectPath == "" || len(lp.MediaKey) == 0 || len(lp.FileSHA256) != sha256.Size || len(lp.Thumbnail) == 0 {
		return false
	}
	sum := sha256.Sum256(lp.Thumbnail)
	return !bytes.Equal(sum[:], lp.FileSHA256)
}
