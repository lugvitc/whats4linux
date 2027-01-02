package store

import (
	"database/sql"
	"errors"
)

const rewriteReplySenderSQL = "UPDATE messages SET reply_to_sender = ?2 WHERE reply_to_sender = ?1"

// RewriteSender replaces lidJID with pnJID as a participant JID in every
// chat, in one write transaction: messages.sender_jid and reply_to_sender,
// reactions.sender_id, pinned_messages.sender_jid, poll_votes.sender_jid,
// message_receipts.recipient_jid and call_history.peer_jid / chat_jid. Where
// both JIDs already have a row for the same message (a reaction, a poll vote
// or a receipt) the PN row is kept and the LID row dropped; a kept receipt
// first takes the times it lacks (delivered, read, played) from the LID row. Chat rows and message keys are MergeChat's job.
func (s *Store) RewriteSender(lidJID, pnJID string) error {
	if lidJID == "" || pnJID == "" {
		return errors.New("store: empty JID")
	}
	if lidJID == pnJID {
		return nil
	}
	stmts := []string{
		`UPDATE messages SET sender_jid = ?2 WHERE sender_jid = ?1`,
		rewriteReplySenderSQL,
		`DELETE FROM reactions WHERE sender_id = ?1 AND EXISTS (SELECT 1 FROM reactions p
			WHERE p.chat_jid = reactions.chat_jid AND p.message_id = reactions.message_id
			AND p.sender_id = ?2)`,
		`UPDATE reactions SET sender_id = ?2 WHERE sender_id = ?1`,
		`UPDATE pinned_messages SET sender_jid = ?2 WHERE sender_jid = ?1`,
		`DELETE FROM poll_votes WHERE sender_jid = ?1 AND EXISTS (SELECT 1 FROM poll_votes p
			WHERE p.chat_jid = poll_votes.chat_jid AND p.poll_message_id = poll_votes.poll_message_id
			AND p.sender_jid = ?2)`,
		`UPDATE poll_votes SET sender_jid = ?2 WHERE sender_jid = ?1`,
		mergeReceiptTimesSQL(``),
		`DELETE FROM message_receipts WHERE recipient_jid = ?1 AND EXISTS (SELECT 1 FROM message_receipts p
			WHERE p.chat_jid = message_receipts.chat_jid AND p.message_id = message_receipts.message_id
			AND p.recipient_jid = ?2)`,
		`UPDATE message_receipts SET recipient_jid = ?2 WHERE recipient_jid = ?1`,
		`UPDATE OR REPLACE call_favorites SET jid = ?2 WHERE jid = ?1`,
		`UPDATE call_history SET peer_jid = ?2 WHERE peer_jid = ?1`,
		`UPDATE call_history SET chat_jid = ?2 WHERE chat_jid = ?1`,
		`DELETE FROM calendar_responses WHERE sender_jid = ?2 AND EXISTS (SELECT 1 FROM calendar_responses l
			WHERE l.chat_jid = calendar_responses.chat_jid AND l.event_id = calendar_responses.event_id
			AND l.sender_jid = ?1 AND l.updated_ms > calendar_responses.updated_ms)`,
		`DELETE FROM calendar_responses WHERE sender_jid = ?1 AND EXISTS (SELECT 1 FROM calendar_responses p
			WHERE p.chat_jid = calendar_responses.chat_jid AND p.event_id = calendar_responses.event_id
			AND p.sender_jid = ?2)`,
		`UPDATE calendar_responses SET sender_jid = ?2 WHERE sender_jid = ?1`,
		`UPDATE pending_delete_for_me SET sender_jid = ?2 WHERE sender_jid = ?1`,
		`INSERT OR IGNORE INTO status_hidden (jid) SELECT ?2 WHERE EXISTS (SELECT 1 FROM status_hidden WHERE jid = ?1)`,
		`DELETE FROM status_hidden WHERE jid = ?1`,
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

const lidParticipantsSQL = `SELECT sender_jid FROM messages WHERE ` + lidSenderWhere + `
	UNION SELECT reply_to_sender FROM messages WHERE reply_to_sender IS NOT NULL AND reply_to_sender LIKE '%@lid'
	UNION SELECT sender_id FROM reactions WHERE sender_id LIKE '%@lid'
	UNION SELECT sender_jid FROM pinned_messages WHERE sender_jid LIKE '%@lid'
	UNION SELECT sender_jid FROM poll_votes WHERE sender_jid LIKE '%@lid'
	UNION SELECT recipient_jid FROM message_receipts WHERE recipient_jid LIKE '%@lid'
	UNION SELECT jid FROM call_favorites WHERE jid LIKE '%@lid'
	UNION SELECT peer_jid FROM call_history WHERE peer_jid LIKE '%@lid'
	UNION SELECT chat_jid FROM call_history WHERE chat_jid LIKE '%@lid'
	UNION SELECT sender_jid FROM calendar_responses WHERE sender_jid LIKE '%@lid'
	UNION SELECT sender_jid FROM pending_delete_for_me WHERE sender_jid LIKE '%@lid'
	UNION SELECT jid FROM status_hidden WHERE jid LIKE '%@lid'
	ORDER BY 1`

// LIDParticipants returns distinct LIDs in the participant columns that
// RewriteSender rewrites. The two message lookups use partial indexes.
func (s *Store) LIDParticipants() ([]string, error) {
	rows, err := s.db.Query(lidParticipantsSQL)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var j string
		if err := rows.Scan(&j); err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}
