package store

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Call is a call_history row. EndedAt is zero while the call is ongoing.
type Call struct {
	ID        string
	PeerJID   string
	ChatJID   string
	Direction string // e.g. "incoming", "outgoing"
	State     string
	Reason    string
	StartedAt time.Time
	EndedAt   time.Time
}

// CallStarted records a call; a call ID seen before is reset (empty reason,
// not ended), as the old INSERT OR REPLACE did.
func (s *Store) CallStarted(id, peerJID, chatJID, direction, state string, startedAt time.Time) error {
	if id == "" {
		return errors.New("store: empty call ID")
	}
	return s.write(func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO call_history
			(call_id, peer_jid, chat_jid, direction, state, reason, started_at, ended_at)
			VALUES (?, ?, ?, ?, ?, '', ?, 0) ON CONFLICT (call_id) DO UPDATE SET
			peer_jid = excluded.peer_jid, chat_jid = excluded.chat_jid,
			direction = excluded.direction, state = excluded.state, reason = '',
			started_at = excluded.started_at, ended_at = 0`,
			id, peerJID, chatJID, direction, state, startedAt.Unix())
		return err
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
		COALESCE(reason, ''), started_at, COALESCE(ended_at, 0) FROM call_history
		WHERE ?1 = '' OR chat_jid = ?1 ORDER BY started_at DESC, call_id DESC LIMIT ?2`, chatJID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Call
	for rows.Next() {
		var c Call
		var start, end int64
		if err := rows.Scan(&c.ID, &c.PeerJID, &c.ChatJID, &c.Direction, &c.State, &c.Reason, &start, &end); err != nil {
			return nil, err
		}
		c.StartedAt = time.Unix(start, 0)
		if end != 0 {
			c.EndedAt = time.Unix(end, 0)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
