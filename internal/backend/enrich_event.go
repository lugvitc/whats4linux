package backend

import (
	"os"
	"strings"

	"github.com/lugvitc/whats4linux/internal/store"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types/events"
)

func init() { registerEnricher("event", enrichEvents) }

// enrichEvents attaches CalendarEvent data to every KindEvent message of the
// batch that has none, with one EventsFor read for the whole batch.
func enrichEvents(b *Backend, chatID string, msgs []model.Message) {
	var ids []string
	for i := range msgs {
		m := &msgs[i]
		// Old builds flattened invites to text. Restore the card on first
		// read even if the user has never opened the Events tab. Keep the
		// original row until a real payload arrives from history.
		if m.Kind == model.KindText && !m.Deleted && strings.HasPrefix(m.Text, "📅 ") {
			if ev, ok := store.LegacyEvent(*m); ok {
				m.Kind, m.Event, m.Text, m.Entities = model.KindEvent, &ev, ev.Title, nil
			}
		} else if m.Kind == model.KindEvent && m.Event == nil && !m.Deleted {
			ids = append(ids, msgs[i].ID)
		}
	}
	st := b.st()
	if len(ids) == 0 || st == nil {
		return
	}
	events, err := st.EventsFor(chatID, ids)
	if err != nil {
		b.log.Warnf("enrich events of %s: %v", chatID, err)
		return
	}
	for i := range msgs {
		if msgs[i].Kind != model.KindEvent || msgs[i].Event != nil {
			continue
		}
		if ev, ok := events[msgs[i].ID]; ok {
			b.attachEventCover(&ev)
			msgs[i].Event = &ev
		}
	}
}

// Event covers are associated children, never separate timeline messages.
// Like other inline previews, use only the supplied thumbnail and let the
// media cache evict it with the parent. No automatic full image download.
type eventCover struct {
	parent string
	author model.Message
	thumb  []byte
}

func (b *Backend) eventCoverFor(v *events.Message) (eventCover, bool) {
	var parent string
	var thumb []byte
	for layer := v.Message; layer != nil; {
		a := layer.GetMessageContextInfo().GetMessageAssociation()
		if a.GetAssociationType() == waE2E.MessageAssociation_EVENT_COVER_IMAGE {
			parent = a.GetParentMessageKey().GetID()
		}
		if child := layer.GetEventCoverImage().GetMessage(); child != nil {
			layer = child
			continue
		}
		if img := layer.GetImageMessage(); img != nil {
			if img.GetViewOnce() {
				return eventCover{}, false
			}
			thumb = img.GetJPEGThumbnail()
		}
		layer = unwrapOnce(layer)
	}
	if parent == "" || len(thumb) == 0 || len(thumb) > 128<<10 || validMessageID(parent) != nil {
		return eventCover{}, false
	}
	author := model.Message{ChatID: b.canon(v.Info.Chat).String(), SenderID: b.canon(v.Info.Sender).String(), FromMe: v.Info.IsFromMe}
	return eventCover{parent, author, thumb}, true
}

func (b *Backend) saveEventCover(c eventCover, live bool) {
	st := b.st()
	if st == nil || b.paths.thumbs == "" {
		return
	}
	chat := c.author.ChatID
	original, err := st.Message(chat, c.parent)
	if err != nil || original.Deleted || original.Kind != model.KindEvent || !sameAuthor(original, c.author, b.canon) {
		return
	}
	if err := writeFileAtomic(b.thumbCachePath(chat, c.parent), c.thumb); err != nil {
		b.log.Warnf("cache event cover: %v", err)
		return
	}
	if live {
		if ev, err := st.Event(chat, c.parent); err == nil {
			b.publishCalendar(ev)
		}
	}
}

func (b *Backend) attachEventCover(ev *model.CalendarEvent) {
	if ev.Unavailable || b.paths.thumbs == "" {
		return
	}
	path := b.thumbCachePath(ev.ChatID, ev.ID)
	if fi, err := os.Stat(path); err == nil && fi.Mode().IsRegular() {
		ev.CoverPath = path
	}
}
