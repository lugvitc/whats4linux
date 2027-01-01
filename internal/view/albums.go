package view

import (
	"slices"
	"strings"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// AlbumRows collapses consecutive children of the same WhatsApp parent
// and short runs of standalone photos/videos from clients that omit it.
// A failed child keeps its retry UI.
// Bound each grid to three rows so even a very large send stays scrollable.
func AlbumRows(rows []Row) []Row {
	out := rows[:0]
	for i := 0; i < len(rows); {
		r := rows[i]
		end := i + 1
		if albumItem(r) {
			for end < len(rows) && end-i < 11 {
				next := rows[end]
				if !sameAlbum(r, next) {
					break
				}
				end++
			}
			// Look ahead two items so a ten-item group splits 8+2, not 9+1.
			if end-i == 10 {
				end = i + 8
			} else if end-i > 9 {
				end = i + 9
			}
			if end > i+1 {
				r.Album = make([]model.Message, 0, end-i)
				r.albumKeys = make([]string, 0, end-i)
				for _, child := range rows[i:end] {
					r.Album = append(r.Album, *child.Msg)
					r.albumKeys = append(r.albumKeys, child.Key)
				}
				r.LastInGroup = rows[end-1].LastInGroup
			}
		}
		out = append(out, r)
		i = end
	}
	clear(rows[len(out):])
	return out
}

// IsAlbumItem reports whether row r can participate in an album group.
func IsAlbumItem(r Row) bool {
	return albumItem(r)
}

func albumItem(r Row) bool {
	m := r.Msg
	if m == nil || m.Deleted || m.ViewOnce || m.Status == model.StatusFailed || m.Media == nil ||
		m.Media.VideoNote || m.Media.GIF || (m.Kind != model.KindImage && m.Kind != model.KindVideo) {
		return false
	}
	if r.AlbumID != "" {
		return true
	}
	// Don't hide a standalone caption, reply, reaction or send action in a grid.
	return !m.At.IsZero() && m.Text == "" && m.ReplyToID == "" && m.Quote == nil &&
		!m.Starred && (m.Reactions == nil || len(m.Reactions.Items) == 0) &&
		(!m.FromMe || m.Status != model.StatusPending && m.Status != model.StatusUnconfirmed)
}

func sameAlbum(first, next Row) bool {
	if !albumItem(next) || first.AlbumID != next.AlbumID || first.Msg.ChatID != next.Msg.ChatID || !sameSender(*first.Msg, *next.Msg) {
		return false
	}
	if first.AlbumID != "" {
		return true
	}
	// Limit the whole burst, so a steady stream never becomes one long album.
	delta := next.Msg.At.Sub(first.Msg.At)
	return delta >= 0 && delta <= 2*time.Minute && ForwardedLabel(*first.Msg) == ForwardedLabel(*next.Msg)
}

// ContainsKey reports whether key is r's or that of a message shown in it.
func (r Row) ContainsKey(key string) bool {
	return key == r.Key || slices.Contains(r.albumKeys, key)
}

// AlbumCaptions preserves individual captions and their link/mention spans.
func AlbumCaptions(items []model.Message, names NameFunc) (string, []AttrSpan) {
	var text strings.Builder
	var spans []AttrSpan
	for _, item := range items {
		caption, attrs := CaptionRichWithNames(item, names)
		if caption == "" {
			continue
		}
		if text.Len() > 0 {
			text.WriteByte('\n')
		}
		spans = append(spans, shiftSpans(attrs, text.Len())...)
		text.WriteString(caption)
	}
	return text.String(), spans
}
