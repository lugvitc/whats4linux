package store

import (
	"database/sql"
	"errors"
	"fmt"
)

// DeleteMessages deletes the listed messages of a chat ("delete for me"):
// their child rows (entities, media, reactions, receipts, polls, votes,
// link previews, pins) cascade. When the chat's preview message
// (chats.last_message_id) was among them, the preview moves to the newest
// remaining message of the chat by (ts, seq, id), or to none when the chat
// is empty; last_activity is kept, so the chat keeps its place in the list.
//
// It returns the IDs actually deleted, in input order without duplicates;
// unknown IDs are ignored. Empty or blank input deletes nothing. Any number
// of IDs is accepted (bound in chunks of 500); everything happens in one
// transaction.
func (s *Store) DeleteMessages(chatJID string, ids []string) ([]string, error) {
	if chatJID == "" {
		return nil, errors.New("store: empty chat JID")
	}
	uniq := make([]string, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if id != "" && !seen[id] {
			seen[id] = true
			uniq = append(uniq, id)
		}
	}
	if len(uniq) == 0 {
		return nil, nil
	}
	var out []string
	err := s.write(func(tx *sql.Tx) error {
		gone := map[string]bool{}
		err := inChunks(uniq, func(args []any, marks string) error {
			return deleteChunk(tx, chatJID, args, marks, gone)
		})
		if err != nil {
			return err
		}
		out = out[:0]
		for _, id := range uniq {
			if gone[id] {
				out = append(out, id)
			}
		}
		if len(out) == 0 {
			return nil
		}
		return repointPreview(tx, chatJID, gone)
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// deleteChunk deletes one chunk of message IDs and records the deleted
// ones in gone.
func deleteChunk(tx *sql.Tx, chatJID string, args []any, marks string, gone map[string]bool) error {
	rows, err := tx.Query(`DELETE FROM messages WHERE chat_jid = ? AND id IN (`+marks+`) RETURNING id`,
		append([]any{chatJID}, args...)...)
	if err != nil {
		return fmt.Errorf("store: delete messages: %w", err)
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		gone[id] = true
	}
	return errors.Join(rows.Err(), rows.Close())
}

// repointPreview moves chatJID's preview to its newest remaining message
// when the current preview was deleted (gone).
func repointPreview(tx *sql.Tx, chatJID string, gone map[string]bool) error {
	var last sql.NullString
	err := tx.QueryRow(`SELECT last_message_id FROM chats WHERE jid = ?`, chatJID).Scan(&last)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && (!last.Valid || !gone[last.String])) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = tx.Exec(`UPDATE chats SET last_message_id = (SELECT id FROM messages WHERE chat_jid = ?1
		ORDER BY ts DESC, COALESCE(seq, 0) DESC, id DESC LIMIT 1) WHERE jid = ?1`, chatJID)
	return err
}
