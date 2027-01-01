package store

import (
	"database/sql"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// SetAutoUnarchive stores the account preference. A pairing snapshot has
// no timestamp and must not replace a setting received via app state.
func (s *Store) SetAutoUnarchive(enabled bool, at time.Time) error {
	return s.write(func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO archive_settings (id, enabled, changed_at) VALUES (1, ?, ?)
			ON CONFLICT(id) DO UPDATE SET enabled = excluded.enabled, changed_at = excluded.changed_at
			WHERE excluded.changed_at >= archive_settings.changed_at`, boolInt(enabled), at.UnixMilli())
		return err
	})
}

// SetArchive remembers the decision time so delayed messages and stale
// app-state snapshots cannot undo a newer choice.
func (s *Store) SetArchive(jid string, archived bool, at time.Time) error {
	return s.write(func(tx *sql.Tx) error {
		if err := ensureChat(tx, jid, model.ChatDirect); err != nil {
			return err
		}
		_, err := tx.Exec(`UPDATE chats SET archived = ?1, archive_at = ?2
			WHERE jid = ?3 AND archive_at <= ?2`, boolInt(archived), max(int64(0), at.UnixMilli()), jid)
		return err
	})
}

// UnarchiveOnMessage only moves an archived chat when the phone explicitly
// enabled auto-unarchive. Older messages may arrive after the archive action.
func (s *Store) UnarchiveOnMessage(jid string, at time.Time) (bool, error) {
	var changed bool
	err := s.write(func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE chats SET archived = 0, archive_at = ?1
			WHERE jid = ?2 AND archived = 1 AND archive_at < ?1
			AND EXISTS (SELECT 1 FROM archive_settings WHERE enabled = 1 AND changed_at <= ?1)`, at.UnixMilli(), jid)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		changed = n != 0
		return err
	})
	return changed && err == nil, err
}
