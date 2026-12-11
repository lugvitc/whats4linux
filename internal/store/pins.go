package store

import (
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// PinnedMessage is an active pin in a chat with the pinned message's text.
type PinnedMessage struct {
	MessageID string
	SenderJID string // who pinned it
	PinnedAt  time.Time
	Expiry    time.Duration // 0 = never expires
	Text      string
}

// ApplyMessagePin pins (pin=true) or unpins message (chatJID, id). A pin
// records senderJID, the pin time at and its lifetime (0 = forever, stored in
// whole seconds rounded up) and replaces an earlier pin of the message; an
// unpin removes the row and is a no-op when there is none. Pinning a message
// that is not stored returns ErrMessageNotFound.
func (s *Store) ApplyMessagePin(chatJID, id, senderJID string, pin bool, at time.Time, expiry time.Duration) error {
	if err := validKey(chatJID, id); err != nil {
		return err
	}
	if !pin {
		return s.write(func(tx *sql.Tx) error {
			_, err := tx.Exec(`DELETE FROM pinned_messages WHERE chat_jid = ? AND message_id = ?`, chatJID, id)
			return err
		})
	}
	if senderJID == "" {
		return errors.New("store: empty pin sender")
	}
	if expiry < 0 {
		return fmt.Errorf("store: negative pin expiry %v", expiry)
	}
	secs := int64((expiry + time.Second - 1) / time.Second)
	return s.write(func(tx *sql.Tx) error {
		if err := requireMessage(tx, chatJID, id); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO pinned_messages (chat_jid, message_id, sender_jid, pinned_at, expiry)
			VALUES (?, ?, ?, ?, ?) ON CONFLICT (chat_jid, message_id) DO UPDATE SET
			sender_jid = excluded.sender_jid, pinned_at = excluded.pinned_at, expiry = excluded.expiry`,
			chatJID, id, senderJID, at.Unix(), secs)
		return err
	})
}

// PinnedMessages returns the unexpired pins of a chat, oldest pin first.
// Expired rows are skipped (not deleted).
func (s *Store) PinnedMessages(chatJID string) ([]PinnedMessage, error) {
	rows, err := s.db.Query(`SELECT p.message_id, p.sender_jid, p.pinned_at, p.expiry, m.text
		FROM pinned_messages p JOIN messages m ON m.chat_jid = p.chat_jid AND m.id = p.message_id
		WHERE p.chat_jid = ? AND (p.expiry <= 0 OR p.pinned_at + p.expiry > ?)
		ORDER BY p.pinned_at, p.message_id`, chatJID, s.now().Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PinnedMessage
	for rows.Next() {
		var p PinnedMessage
		var at, exp int64
		if err := rows.Scan(&p.MessageID, &p.SenderJID, &at, &exp, &p.Text); err != nil {
			return nil, err
		}
		p.PinnedAt, p.Expiry = time.Unix(at, 0), time.Duration(exp)*time.Second
		out = append(out, p)
	}
	return out, rows.Err()
}
