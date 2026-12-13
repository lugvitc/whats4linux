package store

import (
	"database/sql"
	"encoding/json"

	"github.com/lugvitc/whats4linux/internal/model"
)

// Business cards (schema v7): the footer, title and actions of a business
// message (model.BusinessCard), one row per message, removed with its
// message (cascade), by a revoke (MarkDeleted) and by an edit
// (EditMessage). Actions are stored as structured JSON, never as the raw
// protobuf: no media keys or quote chains are stored twice. Cards are
// sanitized (model.SanitizeCard) on save and again on read.

// cardActionJSON is the stored form of a model.CardAction (short keys; the
// field names of the model may change, these may not).
type cardActionJSON struct {
	Kind        model.CardActionKind `json:"k"`
	Label       string               `json:"l,omitempty"`
	ID          string               `json:"i,omitempty"`
	Value       string               `json:"v,omitempty"`
	Description string               `json:"d,omitempty"`
	Section     string               `json:"s,omitempty"`
	Index       uint32               `json:"x,omitempty"`
	Flow        string               `json:"f,omitempty"`
}

func encodeActions(actions []model.CardAction) string {
	out := make([]cardActionJSON, len(actions))
	for i, a := range actions {
		out[i] = cardActionJSON(a)
	}
	b, _ := json.Marshal(out) // strings and integers always marshal
	return string(b)
}

func decodeActions(s string) ([]model.CardAction, bool) {
	var in []cardActionJSON
	if err := json.Unmarshal([]byte(s), &in); err != nil {
		return nil, false
	}
	if len(in) == 0 {
		return nil, true
	}
	out := make([]model.CardAction, len(in))
	for i, a := range in {
		out[i] = model.CardAction(a)
	}
	return out, true
}

// SaveBusinessCard inserts or replaces the card of message (chatJID, id),
// sanitized first. A deleted message keeps no card (the save is a no-op).
// ErrMessageNotFound if the message is not stored.
func (s *Store) SaveBusinessCard(chatJID, id string, c model.BusinessCard) error {
	if err := validKey(chatJID, id); err != nil {
		return err
	}
	c = model.SanitizeCard(c)
	return s.write(func(tx *sql.Tx) error {
		if err := requireMessage(tx, chatJID, id); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO business_cards (chat_jid, message_id, format, title, footer, actions_json)
			SELECT ?1, ?2, ?3, ?4, ?5, ?6 FROM messages WHERE chat_jid = ?1 AND id = ?2 AND deleted = 0
			ON CONFLICT (chat_jid, message_id) DO UPDATE SET format = excluded.format, title = excluded.title,
			  footer = excluded.footer, actions_json = excluded.actions_json`,
			chatJID, id, int(c.Format), c.Title, c.Footer, encodeActions(c.Actions))
		return err
	})
}

// BusinessCard returns the card of message (chatJID, id), or ErrNotFound
// when it has none.
func (s *Store) BusinessCard(chatJID, id string) (model.BusinessCard, error) {
	m, err := s.BusinessCardsFor(chatJID, []string{id})
	if err != nil {
		return model.BusinessCard{}, err
	}
	c, ok := m[id]
	if !ok {
		return model.BusinessCard{}, ErrNotFound
	}
	return c, nil
}

// BusinessCardsFor returns the cards among the listed messages of a chat,
// keyed by message ID (sanitized). Messages without a card, deleted
// messages and unreadable rows are absent.
func (s *Store) BusinessCardsFor(chatJID string, ids []string) (map[string]model.BusinessCard, error) {
	out := make(map[string]model.BusinessCard)
	err := inChunks(ids, func(args []any, marks string) error {
		rows, err := s.db.Query(`SELECT b.message_id, b.format, b.title, b.footer, b.actions_json
			FROM business_cards b JOIN messages m ON m.chat_jid = b.chat_jid AND m.id = b.message_id
			WHERE b.chat_jid = ? AND m.deleted = 0 AND b.message_id IN (`+marks+`)`, append([]any{chatJID}, args...)...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id, actions string
			var c model.BusinessCard
			if err := rows.Scan(&id, &c.Format, &c.Title, &c.Footer, &actions); err != nil {
				return err
			}
			var ok bool
			if c.Actions, ok = decodeActions(actions); ok {
				out[id] = model.SanitizeCard(c)
			}
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// dropCard deletes the card of message (chatJID, id) inside tx.
func dropCard(tx *sql.Tx, chatJID, id string) error {
	_, err := tx.Exec(`DELETE FROM business_cards WHERE chat_jid = ? AND message_id = ?`, chatJID, id)
	return err
}
