package backend

import (
	"os"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	mtypes "github.com/lugvitc/whats4linux/internal/types"
)

func init() { registerEnricher("media", enrichMedia) }

// mediaSummaries reads the media rows of a page (a variable so tests can
// count the queries).
var mediaSummaries = func(st *store.Store, chatID string, ids []string) (map[string]store.MediaSummary, error) {
	return st.MediaSummaries(chatID, ids)
}

// isMediaKind reports the kinds that carry a model.Media.
func isMediaKind(k model.MessageKind) bool {
	switch k {
	case model.KindImage, model.KindVideo, model.KindAudio, model.KindDocument, model.KindSticker:
		return true
	}
	return false
}

// enrichMedia attaches Media to the image, video, audio, document and
// sticker messages of a page that have a media row (no row: Media stays
// nil and the UI shows the placeholder; deleted messages are skipped).
// Mime, size, duration and voice come from the row (file_length, seconds,
// ptt). State is Downloading with its progress while a download runs, else
// Ready when the file is cached (image_index, one store.Images batch, or the
// media path: LocalPath set, Size from stat, Duration from the probe cache
// for audio and video when the row has none), else Expired or Failed when
// this session saw that, else Remote (Expired without a download
// reference). ThumbPath is set only when the thumbnail file already exists.
// One MediaSummaries query per page, no network and no blob reads; runs on
// backend goroutines.
func enrichMedia(b *Backend, chatID string, msgs []model.Message) {
	st := b.st()
	if st == nil {
		return
	}
	ids := make([]string, 0, len(msgs))
	for _, m := range msgs {
		if isMediaKind(m.Kind) && !m.Deleted {
			ids = append(ids, m.ID)
		}
	}
	if len(ids) == 0 {
		return
	}
	sums, err := mediaSummaries(st, chatID, ids)
	if err != nil {
		b.log.Warnf("enrich media of %s: %v", chatID, err)
		return
	}
	if len(sums) == 0 {
		return
	}
	var imgIDs []string
	for id, s := range sums {
		if t := mtypes.MediaType(s.Type); t == mtypes.MediaTypeImage || t == mtypes.MediaTypeSticker {
			imgIDs = append(imgIDs, id)
		}
	}
	var imgs map[string]store.Image
	if len(imgIDs) > 0 {
		if imgs, err = st.Images(imgIDs); err != nil {
			b.log.Warnf("enrich media images of %s: %v", chatID, err)
		}
	}
	ms := b.mediaFor()
	for i := range msgs {
		m := &msgs[i]
		s, ok := sums[m.ID]
		if !ok || !isMediaKind(m.Kind) || m.Deleted {
			continue
		}
		md := b.pageMedia(ms, mediaKey{chatID, m.ID}, s, m.FileName, imgs)
		m.Media = &md
	}
}

// pageMedia is the Media of one enriched message (see enrichMedia).
func (b *Backend) pageMedia(ms *mediaState, k mediaKey, s store.MediaSummary, fileName string, imgs map[string]store.Image) model.Media {
	md := baseMedia(s, fileName)
	if info, err := os.Lstat(b.thumbCachePath(k.chatID, k.messageID)); err == nil && info.Mode().IsRegular() {
		md.ThumbPath = b.thumbCachePath(k.chatID, k.messageID)
	}
	ms.mu.Lock()
	d := ms.inflight[k]
	progress := 0
	if d != nil {
		progress = d.progress
	}
	failed, expired := ms.failed[k], ms.expired[k]
	ms.mu.Unlock()
	if d != nil {
		md.State, md.Progress = model.MediaDownloading, progress
		return md
	}
	if img, ok := imgs[k.messageID]; ok && imageMatches(img, s.FileSHA256) {
		if info, err := os.Stat(img.Path); err == nil {
			return b.readyMedia(ms, md, s.Type, img.Path, info)
		}
	}
	path := b.mediaPathFor(k.chatID, k.messageID, s.FileSHA256, md.Mime, md.FileName)
	if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
		return b.readyMedia(ms, md, s.Type, path, info)
	}
	switch {
	case expired:
		md.State = model.MediaExpired
	case failed:
		md.State = model.MediaFailed
	}
	return md
}
