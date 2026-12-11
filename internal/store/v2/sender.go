package store

import (
	"database/sql"
	"errors"
)

// RewriteSender replaces lidJID with pnJID as a participant JID in every
// chat, in one write transaction: messages.sender_jid and reply_to_sender,
// reactions.sender_id, pinned_messages.sender_jid, poll_votes.sender_jid and
// call_history.peer_jid / chat_jid. Where both JIDs already have a row for
// the same message (a reaction or a poll vote) the PN row is kept and the
// LID row dropped. Chat rows and message keys are MergeChat's job.
func (s *Store) RewriteSender(lidJID, pnJID string) error {
	if lidJID == "" || pnJID == "" {
		return errors.New("store: empty JID")
	}
	if lidJID == pnJID {
		return nil
	}
	stmts := []string{
		`UPDATE messages SET sender_jid = ?2 WHERE sender_jid = ?1`,
		`UPDATE messages SET reply_to_sender = ?2 WHERE reply_to_sender = ?1`,
		`DELETE FROM reactions WHERE sender_id = ?1 AND EXISTS (SELECT 1 FROM reactions p
			WHERE p.chat_jid = reactions.chat_jid AND p.message_id = reactions.message_id
			AND p.sender_id = ?2)`,
		`UPDATE reactions SET sender_id = ?2 WHERE sender_id = ?1`,
		`UPDATE pinned_messages SET sender_jid = ?2 WHERE sender_jid = ?1`,
		`DELETE FROM poll_votes WHERE sender_jid = ?1 AND EXISTS (SELECT 1 FROM poll_votes p
			WHERE p.chat_jid = poll_votes.chat_jid AND p.poll_message_id = poll_votes.poll_message_id
			AND p.sender_jid = ?2)`,
		`UPDATE poll_votes SET sender_jid = ?2 WHERE sender_jid = ?1`,
		`UPDATE call_history SET peer_jid = ?2 WHERE peer_jid = ?1`,
		`UPDATE call_history SET chat_jid = ?2 WHERE chat_jid = ?1`,
	}
	return s.write(func(tx *sql.Tx) error {
		for _, q := range stmts {
			if _, err := tx.Exec(q, lidJID, pnJID); err != nil {
				return err
			}
		}
		return nil
	})
}
