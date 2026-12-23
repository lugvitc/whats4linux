package store

import (
	"database/sql"

	"github.com/lugvitc/whats4linux/internal/model"
)

// RestoreText puts back a message's text, entities and edited flag (an
// optimistic edit whose send failed), but only while its text still is
// expect (the optimistic text): an edit that arrived meanwhile (from
// another device) or a revoke is left alone. restored reports whether the
// text was put back. ErrNotFound if missing, ErrInvalidEntity if an
// entity splits a UTF-8 sequence.
func (s *Store) RestoreText(chatJID, id, expect, text string, ents []model.Entity, edited bool) (restored bool, err error) {
	if err := validKey(chatJID, id); err != nil {
		return false, err
	}
	if err := checkEntities(text, ents); err != nil {
		return false, err
	}
	err = s.write(func(tx *sql.Tx) error {
		var err error
		restored, err = restoreTextTx(tx, chatJID, id, expect, text, ents, edited)
		return err
	})
	if err != nil {
		return false, err
	}
	return restored, nil
}

func restoreTextTx(tx *sql.Tx, chatJID, id, expect, text string, ents []model.Entity, edited bool) (bool, error) {
	res, err := tx.Exec(`UPDATE messages SET text = ?, edited = ?
			WHERE chat_jid = ? AND id = ? AND deleted = 0 AND text = ?`, text, boolInt(edited), chatJID, id, expect)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		ok, err := exists(tx, chatJID, id)
		if err != nil {
			return false, err
		}
		if !ok {
			return false, ErrNotFound
		}
		return false, nil
	}
	return true, replaceEntities(tx, chatJID, id, text, ents)
}
