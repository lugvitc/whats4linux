package store

import (
	"database/sql"
	"errors"
)

// Reaction is one sender's emoji reaction to a message.
type Reaction struct {
	MessageID string
	SenderJID string
	Emoji     string
}

// AddReaction sets senderJID's reaction to message (chatJID, id), replacing
// any previous one; an empty emoji removes it (a no-op when there is none,
// even if the message is not stored). ErrMessageNotFound when adding to a
// message that is not stored.
func (s *Store) AddReaction(chatJID, id, senderJID, emoji string) error {
	if err := validKey(chatJID, id); err != nil {
		return err
	}
	if senderJID == "" {
		return errors.New("store: empty reaction sender")
	}
	return s.write(func(tx *sql.Tx) error {
		if emoji != "" {
			if err := requireMessage(tx, chatJID, id); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`DELETE FROM reactions WHERE chat_jid = ? AND message_id = ? AND sender_id = ?`,
			chatJID, id, senderJID); err != nil {
			return err
		}
		if emoji == "" {
			return nil
		}
		_, err := tx.Exec(`INSERT INTO reactions (chat_jid, message_id, sender_id, emoji) VALUES (?, ?, ?, ?)`,
			chatJID, id, senderJID, emoji)
		return err
	})
}

// Reactions returns the reactions to a message in the order they were made.
func (s *Store) Reactions(chatJID, id string) ([]Reaction, error) {
	m, err := s.ReactionsFor(chatJID, []string{id})
	return m[id], err
}

// ReactionsFor returns the reactions to the listed messages of a chat, keyed
// by message ID, each in the order they were made. Messages without
// reactions are absent from the map.
func (s *Store) ReactionsFor(chatJID string, ids []string) (map[string][]Reaction, error) {
	out := make(map[string][]Reaction)
	err := inChunks(ids, func(args []any, marks string) error {
		rows, err := s.db.Query(`SELECT message_id, sender_id, emoji FROM reactions
			WHERE chat_jid = ? AND message_id IN (`+marks+`) ORDER BY id`,
			append([]any{chatJID}, args...)...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var r Reaction
			if err := rows.Scan(&r.MessageID, &r.SenderJID, &r.Emoji); err != nil {
				return err
			}
			out[r.MessageID] = append(out[r.MessageID], r)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
