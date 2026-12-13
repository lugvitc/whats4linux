package backend

import "go.mau.fi/whatsmeow/proto/waHistorySync"

// previewStats counts history photos and videos by the preview they carry:
// an embedded JPEGThumbnail (stored with the message), only a server-hosted
// thumbnail (ThumbnailDirectPath, not stored: the schema has no column for
// it), or none. Logged per history batch (counts only) because history
// media of a real account had almost no stored previews.
type previewStats struct{ media, inline, serverOnly int }

func (s previewStats) add(o previewStats) previewStats {
	return previewStats{s.media + o.media, s.inline + o.inline, s.serverOnly + o.serverOnly}
}

// thumbnailCarrier is what ImageMessage and VideoMessage share.
type thumbnailCarrier interface {
	GetJPEGThumbnail() []byte
	GetThumbnailDirectPath() string
}

// historyPreviews counts the photos and videos of a history conversation.
func historyPreviews(conv *waHistorySync.Conversation) previewStats {
	var s previewStats
	for _, hm := range conv.GetMessages() {
		msg := unwrapMessage(hm.GetMessage().GetMessage())
		if msg == nil {
			continue
		}
		var m thumbnailCarrier
		if img := imageOf(msg); img != nil {
			m = img
		} else if vid := videoOf(msg); vid != nil {
			m = vid
		} else {
			continue
		}
		s.media++
		switch {
		case len(m.GetJPEGThumbnail()) > 0:
			s.inline++
		case m.GetThumbnailDirectPath() != "":
			s.serverOnly++
		}
	}
	return s
}
