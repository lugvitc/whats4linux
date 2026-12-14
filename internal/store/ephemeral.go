package store

import (
	"database/sql"
	"errors"
	"strings"

	"github.com/lugvitc/whats4linux/internal/model"
)

// ChatEphemeral returns a chat's disappearing-messages timer in seconds (0
// = off) and when that setting changed (Unix seconds; 0 = unknown). An
// unknown chat reads as 0, 0 with a nil error.
func (s *Store) ChatEphemeral(chatJID string) (timer uint32, since int64, err error) {
	if chatJID == "" {
		return 0, 0, errors.New("store: empty chat JID")
	}
	var t int64
	err = s.db.QueryRow(`SELECT ephemeral_timer, ephemeral_since FROM chats WHERE jid = ?`, chatJID).Scan(&t, &since)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, nil
	}
	if err != nil {
		return 0, 0, err
	}
	return uint32(min(max(t, 0), 1<<32-1)), since, nil
}

// SetChatEphemeral records that chatJID's disappearing timer became timer
// seconds at since (Unix seconds; negative counts as 0). It applies only
// when since is not older than the stored setting, so a late or replayed
// update never overwrites a newer one; an equal since replaces the value.
// The chat row is created if missing (a group for "@g.us" JIDs, otherwise
// direct). changed reports whether the stored timer value changed.
func (s *Store) SetChatEphemeral(chatJID string, timer uint32, since int64) (changed bool, err error) {
	if chatJID == "" {
		return false, errors.New("store: empty chat JID")
	}
	since = max(since, 0)
	kind := model.ChatDirect
	if strings.HasSuffix(chatJID, "@g.us") {
		kind = model.ChatGroup
	}
	err = s.write(func(tx *sql.Tx) error {
		if err := ensureChat(tx, chatJID, kind); err != nil {
			return err
		}
		var old, oldSince int64
		if err := tx.QueryRow(`SELECT ephemeral_timer, ephemeral_since FROM chats WHERE jid = ?`, chatJID).
			Scan(&old, &oldSince); err != nil {
			return err
		}
		if since < oldSince {
			return nil
		}
		changed = old != int64(timer)
		_, err := tx.Exec(`UPDATE chats SET ephemeral_timer = ?, ephemeral_since = ? WHERE jid = ?`, int64(timer), since, chatJID)
		return err
	})
	return changed && err == nil, err
}

// FillChatEphemeral records timer (seconds) for chatJID only when no
// setting is recorded yet (timer and setting time both 0): an untimed
// value from an older snapshot (history sync without a setting time) must
// never overwrite one seen live, even an untimed one. A zero timer fills
// nothing. The chat row is created if missing, like SetChatEphemeral.
// changed reports whether the timer was stored.
func (s *Store) FillChatEphemeral(chatJID string, timer uint32) (changed bool, err error) {
	if chatJID == "" {
		return false, errors.New("store: empty chat JID")
	}
	if timer == 0 {
		return false, nil
	}
	kind := model.ChatDirect
	if strings.HasSuffix(chatJID, "@g.us") {
		kind = model.ChatGroup
	}
	err = s.write(func(tx *sql.Tx) error {
		if err := ensureChat(tx, chatJID, kind); err != nil {
			return err
		}
		res, err := tx.Exec(`UPDATE chats SET ephemeral_timer = ? WHERE jid = ? AND ephemeral_timer = 0 AND ephemeral_since = 0`,
			int64(timer), chatJID)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		changed = n > 0
		return err
	})
	return changed && err == nil, err
}
