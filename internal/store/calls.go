package store

import (
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// Call is a call_history row. EndedAt is zero while the call is ongoing.
type Call = model.CallRecord

// CallStarted records a call; a call ID seen before is reset (empty reason,
// not ended), as the old INSERT OR REPLACE did. The optional video flag
// marks a video call.
func (s *Store) CallStarted(id, peerJID, chatJID, direction, state string, startedAt time.Time, video ...bool) error {
	if id == "" {
		return errors.New("store: empty call ID")
	}
	v := 0
	if len(video) > 0 && video[0] {
		v = 1
	}
	return s.write(func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO call_history
			(call_id, peer_jid, chat_jid, direction, state, reason, started_at, ended_at, video)
			VALUES (?, ?, ?, ?, ?, '', ?, 0, ?) ON CONFLICT (call_id) DO UPDATE SET
			peer_jid = excluded.peer_jid, chat_jid = excluded.chat_jid,
			direction = excluded.direction, state = excluded.state, reason = '',
			started_at = excluded.started_at, ended_at = 0, video = excluded.video`,
			id, peerJID, chatJID, direction, state, startedAt.Unix(), v)
		return err
	})
}

// SetCallVideo marks a call as a video call (for a mid-call upgrade).
func (s *Store) SetCallVideo(id string, video bool) error {
	if id == "" {
		return errors.New("store: empty call ID")
	}
	v := 0
	if video {
		v = 1
	}
	return s.write(func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE call_history SET video = ? WHERE call_id = ?`, v, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return fmt.Errorf("store: call %s: %w", id, ErrNotFound)
		}
		return nil
	})
}

// CallEnded records the final state, reason and end time of a call.
// ErrNotFound if the call was never started.
func (s *Store) CallEnded(id, state, reason string, endedAt time.Time) error {
	if id == "" {
		return errors.New("store: empty call ID")
	}
	return s.write(func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE call_history SET state = ?, reason = ?, ended_at = ? WHERE call_id = ?`,
			state, reason, endedAt.Unix(), id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return fmt.Errorf("store: call %s: %w", id, ErrNotFound)
		}
		return nil
	})
}

// Calls returns up to limit calls, newest first, of chatJID ("" = all
// chats). limit is clamped to 1..200.
func (s *Store) Calls(chatJID string, limit int) ([]Call, error) {
	limit = max(minPage, min(limit, maxPage))
	rows, err := s.db.Query(`SELECT call_id, peer_jid, chat_jid, direction, state,
		COALESCE(reason, ''), started_at, COALESCE(ended_at, 0), COALESCE(video, 0) FROM call_history
		WHERE ?1 = '' OR chat_jid = ?1 ORDER BY started_at DESC, call_id DESC LIMIT ?2`, chatJID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Call
	for rows.Next() {
		var c Call
		var start, end int64
		var video int
		if err := rows.Scan(&c.ID, &c.PeerJID, &c.ChatJID, &c.Direction, &c.State, &c.Reason, &start, &end, &video); err != nil {
			return nil, err
		}
		c.Video = video != 0
		c.StartedAt = time.Unix(start, 0)
		if end != 0 {
			c.EndedAt = time.Unix(end, 0)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// DeleteCalls leaves pending records intact so CallEnded can still update them.
// An empty selection never implies "clear all".
func (s *Store) DeleteCalls(ids []string, all bool) error {
	return s.write(func(tx *sql.Tx) error {
		if all {
			_, err := tx.Exec("DELETE FROM call_history WHERE ended_at > 0")
			return err
		}
		for _, id := range ids {
			if _, err := tx.Exec("DELETE FROM call_history WHERE ended_at > 0 AND call_id = ?", id); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) CallFavorites() ([]string, error) {
	rows, err := s.db.Query("SELECT jid FROM call_favorites ORDER BY jid")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var jid string
		if err := rows.Scan(&jid); err != nil {
			return nil, err
		}
		ids = append(ids, jid)
	}
	return ids, rows.Err()
}

func (s *Store) SetCallFavorite(jid string, favorite bool) error {
	if jid == "" {
		return errors.New("store: empty favorite JID")
	}
	return s.write(func(tx *sql.Tx) error {
		q := "DELETE FROM call_favorites WHERE jid = ?"
		if favorite {
			q = "INSERT OR IGNORE INTO call_favorites(jid) VALUES (?)"
		}
		_, err := tx.Exec(q, jid)
		return err
	})
}
