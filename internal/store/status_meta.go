package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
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
			`DELETE FROM status_styles WHERE posted_at < ?`,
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

func (s *Store) SaveStatusStyle(id string, style model.StatusStyle, at time.Time) error {
	if err := checkStatusKey("status id", id); err != nil {
		return err
	}
	return s.write(func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT OR REPLACE INTO status_styles (status_id,background,font,posted_at) VALUES (?,?,?,?)`, id, style.Background, style.Font, at.Unix())
		return err
	})
}

// LoadStatusStyles populates just the current batch, also used for a single live event.
func (s *Store) LoadStatusStyles(msgs []model.Message) error {
	for len(msgs) > 0 {
		n := min(len(msgs), statusViewedChunk)
		batch := msgs[:n]
		msgs = msgs[n:]
		positions := make(map[string]int)
		var ids []any
		for i, m := range batch {
			if m.Kind == model.KindText {
				positions[m.ID] = i
				ids = append(ids, m.ID)
			}
		}
		if len(ids) == 0 {
			continue
		}
		rows, err := s.db.Query(`SELECT status_id,background,font FROM status_styles WHERE status_id IN (?`+strings.Repeat(",?", len(ids)-1)+")", ids...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var style model.StatusStyle
			var id string
			if err := rows.Scan(&id, &style.Background, &style.Font); err != nil {
				rows.Close()
				return err
			}
			batch[positions[id]].StatusStyle = &style
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
	}
	return nil
}

func (s *Store) SetStatusHidden(jid string, hidden bool) error {
	if err := checkStatusKey("sender", jid); err != nil {
		return err
	}
	return s.write(func(tx *sql.Tx) error {
		query := "DELETE FROM status_hidden WHERE jid=?"
		if hidden {
			query = "INSERT OR IGNORE INTO status_hidden(jid) VALUES (?)"
		}
		_, err := tx.Exec(query, jid)
		return err
	})
}

func (s *Store) HiddenStatusSenders() (map[string]bool, error) {
	rows, err := s.db.Query("SELECT jid FROM status_hidden")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids[id] = true
	}
	return ids, rows.Err()
}
