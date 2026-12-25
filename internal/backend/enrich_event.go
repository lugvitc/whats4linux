package backend

import (
	"github.com/lugvitc/whats4linux/internal/model"
)

func init() { registerEnricher("event", enrichEvents) }

// enrichEvents attaches CalendarEvent data to every KindEvent message of the
// batch that has none, with one EventsFor read for the whole batch.
func enrichEvents(b *Backend, chatID string, msgs []model.Message) {
	var ids []string
	for i := range msgs {
		if msgs[i].Kind == model.KindEvent && msgs[i].Event == nil {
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
			cp := ev
			msgs[i].Event = &cp
		}
	}
}
