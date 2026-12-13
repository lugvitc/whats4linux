package store

import (
	"database/sql"
	"errors"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// MaxStarred bounds one StarredMessages listing.
const MaxStarred = 500

// SetStarred stars (at: when) or unstars message (chatJID, id). The
// message need not be stored yet (a star synced from another device may
// precede it); a revoked message is never starred (WhatsApp unstars
// revoked messages, and a full sync may replay an older star). It reports
// whether the stored state changed; re-starring keeps the first star
// time.
func (s *Store) SetStarred(chatJID, id string, starred bool, at time.Time) (bool, error) {
	if err := validKey(chatJID, id); err != nil {
		return false, err
	}
	var changed bool
	err := s.write(func(tx *sql.Tx) error {
		var res sql.Result
		var err error
		if starred {
			res, err = tx.Exec(`INSERT INTO starred_messages (chat_jid, message_id, starred_at)
				SELECT ?1, ?2, ?3 WHERE NOT EXISTS
				  (SELECT 1 FROM messages WHERE chat_jid = ?1 AND id = ?2 AND deleted = 1)
				ON CONFLICT (chat_jid, message_id) DO NOTHING`, chatJID, id, at.Unix())
		} else {
			res, err = tx.Exec(`DELETE FROM starred_messages WHERE chat_jid = ? AND message_id = ?`, chatJID, id)
		}
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		changed = n > 0
		return nil
	})
	return changed, err
}

// StarredMessages returns the starred messages that are stored and not
// revoked, most recently starred first (then newest message first), of
// chatJID or of every chat when chatJID is "", at most limit (1..
// MaxStarred; out of range = MaxStarred), with their entities.
func (s *Store) StarredMessages(chatJID string, limit int) ([]model.Message, error) {
	if limit <= 0 || limit > MaxStarred {
		limit = MaxStarred
	}
	rows, err := s.db.Query(`SELECT `+messageCols+` `+messageFrom+`
		JOIN starred_messages st ON st.chat_jid = m.chat_jid AND st.message_id = m.id
		WHERE (?1 = '' OR m.chat_jid = ?1) AND m.deleted = 0
		ORDER BY st.starred_at DESC, m.ts DESC, m.id DESC LIMIT ?2`, chatJID, limit)
	if err != nil {
		return nil, err
	}
	var out []model.Message
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, m)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	byChat := map[string][]int{}
	for i, m := range out {
		byChat[m.ChatID] = append(byChat[m.ChatID], i)
	}
	for chat, idx := range byChat {
		part := make([]model.Message, len(idx))
		for j, i := range idx {
			part[j] = out[i]
		}
		if err := s.loadEntities(chat, part); err != nil {
			return nil, err
		}
		for j, i := range idx {
			out[i].Entities = part[j].Entities
		}
	}
	return out, nil
}
