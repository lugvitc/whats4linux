package store

import (
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/lugvitc/whats4linux/internal/model"
)

// PendingEdit is a locally displayed edit whose server outcome is not yet known.
type PendingEdit struct {
	ChatID, ID, OriginalText, NewText string
	OriginalEntities, NewEntities     []model.Entity
	OriginalEdited                    bool
	Payload                           []byte
}

// StageEdit records the send intent and changes the displayed message in one
// transaction, so closing the app cannot leave an untracked local edit.
func (s *Store) StageEdit(old model.Message, text string, ents []model.Entity, payload []byte) (PendingEdit, error) {
	if err := validKey(old.ChatID, old.ID); err != nil {
		return PendingEdit{}, err
	}
	if err := checkEntities(text, ents); err != nil {
		return PendingEdit{}, err
	}
	prior, err := json.Marshal(old.Entities)
	if err != nil {
		return PendingEdit{}, err
	}
	next, err := json.Marshal(ents)
	if err != nil {
		return PendingEdit{}, err
	}
	var staged PendingEdit
	err = s.write(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO pending_edits
			(chat_jid,message_id,original_text,original_entities,original_edited,new_text,new_entities,payload)
			VALUES (?,?,?,?,?,?,?,?) ON CONFLICT(chat_jid,message_id) DO UPDATE SET
			new_text=excluded.new_text,new_entities=excluded.new_entities,payload=excluded.payload`,
			old.ChatID, old.ID, old.Text, string(prior), boolInt(old.Edited), text, string(next), payload); err != nil {
			return err
		}
		changed, err := editMessageTx(tx, old.ChatID, old.ID, text, ents)
		if err != nil {
			return err
		}
		if !changed {
			return ErrNotFound
		}
		staged, err = scanPendingEdit(tx.QueryRow(`SELECT `+pendingEditColumns+` FROM pending_edits WHERE chat_jid=? AND message_id=?`, old.ChatID, old.ID).Scan)
		return err
	})
	if err != nil {
		return PendingEdit{}, err
	}
	return staged, nil
}

func scanPendingEdit(scan func(...any) error) (PendingEdit, error) {
	var p PendingEdit
	var original, next string
	var edited int
	if err := scan(&p.ChatID, &p.ID, &p.OriginalText, &original, &edited, &p.NewText, &next, &p.Payload); err != nil {
		return p, err
	}
	p.OriginalEdited = edited != 0
	if err := json.Unmarshal([]byte(original), &p.OriginalEntities); err != nil {
		return p, err
	}
	if err := json.Unmarshal([]byte(next), &p.NewEntities); err != nil {
		return p, err
	}
	return p, nil
}

const pendingEditColumns = `chat_jid,message_id,original_text,original_entities,original_edited,new_text,new_entities,payload`

func (s *Store) PendingEdit(chatID, id string) (PendingEdit, error) {
	p, err := scanPendingEdit(s.db.QueryRow(`SELECT `+pendingEditColumns+` FROM pending_edits WHERE chat_jid=? AND message_id=?`, chatID, id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	return p, err
}

func (s *Store) PendingEdits() ([]PendingEdit, error) {
	rows, err := s.db.Query(`SELECT ` + pendingEditColumns + ` FROM pending_edits`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PendingEdit
	for rows.Next() {
		p, err := scanPendingEdit(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ClearPendingEdit removes only the send intent that completed; a newer edit
// of the same message keeps its own intent.
func (s *Store) ClearPendingEdit(chatID, id string, payload []byte) error {
	return s.write(func(tx *sql.Tx) error {
		_, err := tx.Exec(`DELETE FROM pending_edits WHERE chat_jid=? AND message_id=? AND payload=?`, chatID, id, payload)
		return err
	})
}

// RestoreStagedEdit reverses a definitely unsent edit and either restores the
// previous pending intent or clears this one, atomically.
func (s *Store) RestoreStagedEdit(chatID, id, expect, text string, ents []model.Entity, edited bool, payload []byte, previous *PendingEdit) (bool, error) {
	if err := validKey(chatID, id); err != nil {
		return false, err
	}
	if err := checkEntities(text, ents); err != nil {
		return false, err
	}
	var originalJSON, nextJSON []byte
	var err error
	if previous != nil {
		originalJSON, err = json.Marshal(previous.OriginalEntities)
		if err != nil {
			return false, err
		}
		nextJSON, err = json.Marshal(previous.NewEntities)
		if err != nil {
			return false, err
		}
	}
	var restored bool
	err = s.write(func(tx *sql.Tx) error {
		var present int
		if err := tx.QueryRow(`SELECT count(*) FROM pending_edits WHERE chat_jid=? AND message_id=? AND payload=?`, chatID, id, payload).Scan(&present); err != nil {
			return err
		}
		if present == 0 {
			return nil
		}
		var err error
		restored, err = restoreTextTx(tx, chatID, id, expect, text, ents, edited)
		if err != nil {
			return err
		}
		if restored && previous != nil {
			_, err = tx.Exec(`UPDATE pending_edits SET original_text=?,original_entities=?,original_edited=?,new_text=?,new_entities=?,payload=? WHERE chat_jid=? AND message_id=? AND payload=?`,
				previous.OriginalText, string(originalJSON), boolInt(previous.OriginalEdited), previous.NewText, string(nextJSON), previous.Payload, chatID, id, payload)
		} else {
			_, err = tx.Exec(`DELETE FROM pending_edits WHERE chat_jid=? AND message_id=? AND payload=?`, chatID, id, payload)
		}
		return err
	})
	return restored, err
}
