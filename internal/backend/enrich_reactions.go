package backend

import (
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
)

func init() { registerEnricher("reactions", enrichReactions) }

// reactionsForSeam reads the reactions of a batch (a seam so tests count
// queries).
var reactionsForSeam = func(st *store.Store, chatID string, ids []string) (map[string][]store.Reaction, error) {
	return st.ReactionsFor(chatID, ids)
}

// enrichReactions attaches a ReactionSet (one entry per sender, in the
// order they reacted; FromMe for ours) to every message of the batch that
// has reactions and no set yet, with one ReactionsFor read for the batch.
// Messages without reactions keep Reactions nil; a store error is logged
// and leaves every set nil. An existing pointer is never replaced.
func enrichReactions(b *Backend, chatID string, msgs []model.Message) {
	st := b.st()
	if st == nil {
		return
	}
	ids := make([]string, 0, len(msgs))
	for i := range msgs {
		if msgs[i].Reactions == nil && msgs[i].ID != "" {
			ids = append(ids, msgs[i].ID)
		}
	}
	if len(ids) == 0 {
		return
	}
	all, err := reactionsForSeam(st, chatID, ids)
	if err != nil {
		b.log.Warnf("enrich reactions of %s: %v", chatID, err)
		return
	}
	if len(all) == 0 {
		return
	}
	own := b.ownJIDs()
	for i := range msgs {
		m := &msgs[i]
		rs, ok := all[m.ID]
		if !ok || m.Reactions != nil {
			continue
		}
		items := make([]model.Reaction, 0, len(rs))
		for _, r := range rs {
			if r.Emoji == "" || r.SenderJID == "" {
				continue
			}
			items = append(items, model.Reaction{SenderID: r.SenderJID, Emoji: r.Emoji, FromMe: own[r.SenderJID]})
		}
		if len(items) > 0 {
			m.Reactions = &model.ReactionSet{Items: items}
		}
	}
}
