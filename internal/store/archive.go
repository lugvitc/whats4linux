package store

import (
	"database/sql"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// Two things place a chat in the archive, and its row keeps them apart:
//
//   - the user's decision, made here or on the phone: archive_at, when the
//     chat was archived (0: it is not). The latest one from the server wins.
//   - with "Keep chats archived" off, a later incoming message takes the chat
//     out again: unarchived_at, the time of that message (0: none). The
//     server does not tell; every device works it out.
//
// archived is what follows: archive_at is set and unarchived_at is not.
// History, messages, decisions and the setting may arrive in any order, and
// the full sync after every connect repeats the last two. Times are Unix
// seconds, like messages.ts; a message from the second of the archiving
// counts as older.

// unarchiveSQL takes archived chats out that got an incoming message after
// the archiving, in the period in which messages do that (unarchive_period).
const unarchiveSQL = `UPDATE chats SET archived = 0, unarchived_at = first.ts
	FROM (SELECT c.jid, MIN(m.ts) AS ts
		FROM unarchive_period p CROSS JOIN chats c CROSS JOIN messages m
		WHERE c.archived = 1 AND %s
		AND m.chat_jid = c.jid AND m.ts >= MAX(c.archive_at + 1, p.since) AND m.ts < p.until
		AND m.from_me = 0 AND %s AND m.kind NOT IN (%d, %d, %d)
		GROUP BY c.jid) first
	WHERE chats.jid = first.jid`

func unarchiveQuery(chats string) string {
	return fmt.Sprintf(unarchiveSQL, chats, visibleRow("m"),
		int(model.KindPinNotice), int(model.KindGroupNotice), int(model.KindCall))
}

var (
	unarchiveChatSQL = unarchiveQuery("c.jid = ?")
	unarchiveAllSQL  = unarchiveQuery("TRUE")
)

// execMoved runs an update of chats and reports whether it changed any.
func execMoved(tx *sql.Tx, query string, args ...any) (bool, error) {
	res, err := tx.Exec(query, args...)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// SetAutoUnarchive records that incoming messages take chats out of the
// archive from at on, or no longer do, and reports whether chats moved. The
// latest setting from the server wins, whatever its time.
func (s *Store) SetAutoUnarchive(on bool, at time.Time) (moved bool, err error) {
	since, until := at.Unix(), at.Unix()
	if on {
		until = math.MaxInt64
	}
	err = s.write(func(tx *sql.Tx) error {
		// Turning it off ends the period, so messages from before that
		// still count when they arrive later. It never makes it longer:
		// if it had ended already, it was on again without our knowing.
		if _, err := tx.Exec(`INSERT INTO unarchive_period (id, since, until) VALUES (1, ?1, ?2)
			ON CONFLICT (id) DO UPDATE SET since = CASE WHEN ?3 THEN ?1 ELSE since END,
			until = CASE WHEN ?3 THEN ?2 ELSE MIN(until, ?2) END`, since, until, on); err != nil {
			return err
		}
		// Chats that messages took out after the period, before we knew
		// its end, go back.
		back, err := execMoved(tx, `UPDATE chats SET archived = 1, unarchived_at = 0 WHERE unarchived_at >= ?`, max(1, until))
		if err != nil {
			return err
		}
		out, err := execMoved(tx, unarchiveAllSQL)
		moved = back || out
		return err
	})
	return moved && err == nil, err
}

// SeedAutoUnarchive records that messages take chats out of the archive from
// at on, if nothing is known about the setting yet.
func (s *Store) SeedAutoUnarchive(at time.Time) error {
	return s.write(func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO unarchive_period (id, since, until) VALUES (1, ?, ?)
			ON CONFLICT (id) DO NOTHING`, at.Unix(), math.MaxInt64)
		return err
	})
}

// SetArchive records the user's decision to archive a chat, which covers the
// messages up to at, or to unarchive it. The chat row is created if missing.
func (s *Store) SetArchive(jid string, archived bool, at time.Time) error {
	if jid == "" {
		return errors.New("store: empty chat JID")
	}
	var covered int64
	if archived {
		covered = max(1, at.Unix())
	}
	return s.write(func(tx *sql.Tx) error {
		if err := ensureChat(tx, jid, model.ChatDirect); err != nil {
			return err
		}
		// The full sync repeats old decisions: a message after them that
		// took the chat out still does, even if it was deleted since.
		if _, err := tx.Exec(`UPDATE chats SET archive_at = ?1, archived = ?1 > 0 AND unarchived_at <= ?1,
			unarchived_at = CASE WHEN ?1 > 0 AND unarchived_at > ?1 THEN unarchived_at ELSE 0 END
			WHERE jid = ?2`, covered, jid); err != nil {
			return err
		}
		_, err := tx.Exec(unarchiveChatSQL, jid)
		return err
	})
}

// UnarchiveOnMessage takes a chat that got a message out of the archive if
// the message does that, and reports whether it did.
func (s *Store) UnarchiveOnMessage(jid string) (moved bool, err error) {
	// Most chats are not archived: they need no write transaction. A chat
	// archived right after this read is settled by SetArchive.
	var archived bool
	err = s.db.QueryRow(`SELECT archived FROM chats WHERE jid = ?`, jid).Scan(&archived)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil || !archived {
		return false, err
	}
	err = s.write(func(tx *sql.Tx) error {
		moved, err = execMoved(tx, unarchiveChatSQL, jid)
		return err
	})
	return moved && err == nil, err
}
