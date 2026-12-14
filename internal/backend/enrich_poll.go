package backend

import (
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
)

func init() { registerEnricher("poll", enrichPolls) }

// pollsForSeam reads the polls of a batch (a seam so tests count queries).
var pollsForSeam = func(st *store.Store, chatID string, ids []string) (map[string]store.Poll, error) {
	return st.PollsFor(chatID, ids)
}

// enrichPolls attaches Poll (with votes) to every KindPoll message of the
// batch that has none, with one PollsFor read for the whole batch. Polls
// that are not stored keep Poll nil; a store error is logged and leaves
// every Poll nil. An existing Poll pointer is never replaced.
func enrichPolls(b *Backend, chatID string, msgs []model.Message) {
	var ids []string
	for i := range msgs {
		if msgs[i].Kind == model.KindPoll && msgs[i].Poll == nil {
			ids = append(ids, msgs[i].ID)
		}
	}
	st := b.st()
	if len(ids) == 0 || st == nil {
		return
	}
	polls, err := pollsForSeam(st, chatID, ids)
	if err != nil {
		b.log.Warnf("enrich polls of %s: %v", chatID, err)
		return
	}
	own := b.ownJID()
	for i := range msgs {
		if msgs[i].Kind != model.KindPoll || msgs[i].Poll != nil {
			continue
		}
		if p, ok := polls[msgs[i].ID]; ok {
			mp := pollFromStore(p, own)
			msgs[i].Poll = &mp
		}
	}
}
