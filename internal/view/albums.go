package view

import (
	"slices"
	"strings"

	"github.com/lugvitc/whats4linux/internal/model"
)

// AlbumRows collapses consecutive children of the same WhatsApp parent.
// Never infer albums from timestamps. A failed child keeps its retry UI.
// Bound each grid to three rows so even a very large send stays scrollable.
func AlbumRows(rows []Row) []Row {
	out := rows[:0]
	for i := 0; i < len(rows); {
		r := rows[i]
		end := i + 1
		if albumItem(r) {
			for end < len(rows) && end-i < 11 {
				next := rows[end]
				if !albumItem(next) || next.AlbumID != r.AlbumID || next.Msg.ChatID != r.Msg.ChatID || !sameSender(*next.Msg, *r.Msg) {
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

func albumItem(r Row) bool {
	m := r.Msg
	return m != nil && r.AlbumID != "" && !m.Deleted && !m.ViewOnce && m.Status != model.StatusFailed && m.Media != nil && !m.Media.VideoNote && !m.Media.GIF && (m.Kind == model.KindImage || m.Kind == model.KindVideo)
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
