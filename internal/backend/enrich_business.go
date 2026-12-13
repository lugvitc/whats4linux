package backend

import (
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
)

func init() { registerEnricher("business", enrichCards) }

// cardsForSeam reads the business cards of a batch (a seam so tests count
// queries).
var cardsForSeam = func(st *store.Store, chatID string, ids []string) (map[string]model.BusinessCard, error) {
	return st.BusinessCardsFor(chatID, ids)
}

// enrichCards attaches Card to every message of the batch that has a
// stored business card, with one BusinessCardsFor read for the whole
// batch. Deleted messages never get one; an existing Card pointer is never
// replaced; a store error is logged (IDs only) and leaves every Card nil.
func enrichCards(b *Backend, chatID string, msgs []model.Message) {
	var ids []string
	for i := range msgs {
		if cardCandidate(msgs[i]) {
			ids = append(ids, msgs[i].ID)
		}
	}
	st := b.st()
	if len(ids) == 0 || st == nil {
		return
	}
	cards, err := cardsForSeam(st, chatID, ids)
	if err != nil {
		b.log.Warnf("enrich business cards of %s: %v", chatID, err)
		return
	}
	for i := range msgs {
		if !cardCandidate(msgs[i]) {
			continue
		}
		if c, ok := cards[msgs[i].ID]; ok {
			msgs[i].Card = &c
		}
	}
}

// cardCandidate reports whether m may get a card attached.
func cardCandidate(m model.Message) bool {
	return m.Card == nil && !m.Deleted && m.Kind != model.KindDeleted
}
