package view

import (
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
		if albumItem(r.Msg) {
			for end < len(rows) && end-i < 11 {
				next := rows[end].Msg
				if !albumItem(next) || next.Media.AlbumID != r.Msg.Media.AlbumID || next.ChatID != r.Msg.ChatID || next.FromMe != r.Msg.FromMe || next.SenderID != r.Msg.SenderID {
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
				for _, child := range rows[i:end] {
					r.Album = append(r.Album, *child.Msg)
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

func albumItem(m *model.Message) bool {
	return m != nil && !m.Deleted && !m.ViewOnce && m.Status != model.StatusFailed && m.Media != nil && m.Media.AlbumID != "" && !m.Media.VideoNote && !m.Media.GIF && (m.Kind == model.KindImage || m.Kind == model.KindVideo)
}

func (r Row) ContainsKey(key string) bool {
	if key == r.Key {
		return true
	}
	for _, m := range r.Album {
		if key == "m_"+m.ID {
			return true
		}
	}
	return false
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
