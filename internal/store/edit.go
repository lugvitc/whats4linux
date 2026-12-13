package store

import (
	"database/sql"

	"github.com/lugvitc/whats4linux/internal/model"
)

// RestoreText puts back a message's text, entities and edited flag (an
// optimistic edit whose send failed). A revoked message is left alone.
// ErrNotFound if missing, ErrInvalidEntity if an entity splits a UTF-8
// sequence.
func (s *Store) RestoreText(chatJID, id, text string, ents []model.Entity, edited bool) error {
	if err := validKey(chatJID, id); err != nil {
		return err
	}
	if err := checkEntities(text, ents); err != nil {
		return err
	}
	return s.write(func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE messages SET text = ?, edited = ?
			WHERE chat_jid = ? AND id = ? AND deleted = 0`, text, boolInt(edited), chatJID, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			ok, err := exists(tx, chatJID, id)
			if err != nil {
				return err
			}
			if !ok {
				return ErrNotFound
			}
			return nil
		}
		return replaceEntities(tx, chatJID, id, text, ents)
	})
}
