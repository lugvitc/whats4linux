package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Status metadata (schema v5): which status updates the user viewed
// (status_views) and the raw sender JID each arrived with
// (status_senders). Both are keyed by status ID (status@broadcast is a
// single chat), carry local-clock Unix seconds and are pruned together
// with the 24-hour status window (PruneStatusMeta).

// maxStatusKey bounds a status ID and a raw sender JID (bytes): real ones
// are a few dozen bytes; anything longer is refused rather than stored.
const maxStatusKey = 512

// statusViewedChunk bounds the IDs per query of StatusViewed (SQLite's
// host-parameter limit).
const statusViewedChunk = 500

// errStatusKey reports an empty or oversized status ID or sender.
var errStatusKey = errors.New("store: invalid status key")

func checkStatusKey(what, v string) error {
	if v == "" || len(v) > maxStatusKey {
		return fmt.Errorf("%w: %s of %d bytes", errStatusKey, what, len(v))
	}
	return nil
}

// MarkStatusViewed records that status id was viewed at at. The first
// recorded view is kept (a later view changes nothing).
func (s *Store) MarkStatusViewed(id string, at time.Time) error {
	if err := checkStatusKey("status id", id); err != nil {
		return err
	}
	return s.write(func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO status_views (status_id, viewed_at) VALUES (?, ?)
  ON CONFLICT(status_id) DO NOTHING`, id, at.Unix())
		return err
	})
}

// StatusViewed returns the IDs among ids recorded as viewed (a set; nil
// when none). Empty IDs are ignored.
func (s *Store) StatusViewed(ids []string) (map[string]bool, error) {
	var out map[string]bool
	for len(ids) > 0 {
		n := min(len(ids), statusViewedChunk)
		chunk := ids[:n]
		ids = ids[n:]
		args := make([]any, 0, len(chunk))
		for _, id := range chunk {
			if id != "" {
				args = append(args, id)
			}
		}
		if len(args) == 0 {
			continue
		}
		q := `SELECT status_id FROM status_views WHERE status_id IN (?` + strings.Repeat(",?", len(args)-1) + `)`
		rows, err := s.db.Query(q, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				_ = rows.Close()
				return nil, err
			}
			if out == nil {
				out = map[string]bool{}
			}
			out[id] = true
		}
		err = rows.Err()
		_ = rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// SetStatusSender records raw, the sender JID status id arrived with (as
// received: LID or phone number, without device), at at. A later record
// replaces it.
func (s *Store) SetStatusSender(id, raw string, at time.Time) error {
	if err := checkStatusKey("status id", id); err != nil {
		return err
	}
	if err := checkStatusKey("status sender", raw); err != nil {
		return err
	}
	return s.write(func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO status_senders (status_id, sender_raw, received_at) VALUES (?, ?, ?)
  ON CONFLICT(status_id) DO UPDATE SET sender_raw = excluded.sender_raw, received_at = excluded.received_at`,
			id, raw, at.Unix())
		return err
	})
}

// StatusSender returns the raw sender recorded for status id ("" with a
// nil error when none is).
func (s *Store) StatusSender(id string) (string, error) {
	if id == "" {
		return "", nil
	}
	var raw string
	err := s.db.QueryRow(`SELECT sender_raw FROM status_senders WHERE status_id = ?`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return raw, err
}

// PruneStatusMeta deletes the views and senders recorded before cutoff
// (the status window has passed for them: a view or arrival is never
// earlier than the update itself) and returns how many rows it removed.
func (s *Store) PruneStatusMeta(cutoff time.Time) (int64, error) {
	var n int64
	err := s.write(func(tx *sql.Tx) error {
		n = 0
		for _, q := range []string{
			`DELETE FROM status_views WHERE viewed_at < ?`,
			`DELETE FROM status_senders WHERE received_at < ?`,
		} {
			res, err := tx.Exec(q, cutoff.Unix())
			if err != nil {
				return err
			}
			k, err := res.RowsAffected()
			if err != nil {
				return err
			}
			n += k
		}
		return nil
	})
	return n, err
}
