package store

import (
	"database/sql"
	"errors"
)

type chatRow struct {
	name         sql.NullString
	pinnedAt     sql.NullInt64
	archived     bool
	archiveAt    int64
	unarchivedAt int64
	mutedUntil   int64
	unread       int64
	lastID       sql.NullString
	lastActivity int64
	markedUnread int64
	ephTimer     int64 // disappearing timer, seconds
	ephSince     int64 // when it was set, Unix seconds
}

// readChat loads the mergeable fields of a chat row; ok is false if missing.
func readChat(tx *sql.Tx, jid string) (r chatRow, ok bool, err error) {
	err = tx.QueryRow(`SELECT name, pinned_at, archived, archive_at, unarchived_at, muted_until, unread_count,
		last_message_id, last_activity, COALESCE(marked_unread, 0), ephemeral_timer, ephemeral_since
		FROM chats WHERE jid = ?`, jid).
		Scan(&r.name, &r.pinnedAt, &r.archived, &r.archiveAt, &r.unarchivedAt, &r.mutedUntil, &r.unread, &r.lastID, &r.lastActivity, &r.markedUnread,
			&r.ephTimer, &r.ephSince)
	if errors.Is(err, sql.ErrNoRows) {
		return r, false, nil
	}
	return r, err == nil, err
}

// mergeRows combines a LID chat row into its PN row (spec rules): sum
// unread, newest activity (and its preview), keep pin/mute/archive if either
// has it (latest pin, longest mute, forever wins; the latest archiving,
// unless a message after it took either out; marked unread if either
// is), prefer the PN name when non-empty, and keep the newer
// disappearing-timer setting (the PN row's on a tie). Kind and community fields stay those of the PN row.
func mergeRows(from, to chatRow) chatRow {
	out := to
	if !to.name.Valid || to.name.String == "" {
		out.name = from.name
	}
	if from.pinnedAt.Valid && (!to.pinnedAt.Valid || from.pinnedAt.Int64 > to.pinnedAt.Int64) {
		out.pinnedAt = from.pinnedAt
	}
	out.archiveAt = max(from.archiveAt, to.archiveAt)
	out.unarchivedAt = max(from.unarchivedAt, to.unarchivedAt)
	if out.unarchivedAt <= out.archiveAt {
		out.unarchivedAt = 0
	}
	out.archived = out.archiveAt > 0 && out.unarchivedAt == 0
	out.markedUnread = max(from.markedUnread, to.markedUnread)
	switch {
	case from.mutedUntil == mutedForever || to.mutedUntil == mutedForever:
		out.mutedUntil = mutedForever
	default:
		out.mutedUntil = max(from.mutedUntil, to.mutedUntil)
	}
	if from.ephSince > to.ephSince {
		out.ephTimer, out.ephSince = from.ephTimer, from.ephSince
	}
	out.unread = from.unread + to.unread
	if from.lastActivity > to.lastActivity {
		out.lastID, out.lastActivity = from.lastID, from.lastActivity
	}
	return out
}

// MergeChat merges chat fromJID (a LID chat) into toJID (its phone-number
// chat) in one write transaction: messages move with their child rows (a
// message whose ID already exists in toJID is dropped together with its
// children, keeping the toJID copy), fromJID as sender and as receipt
// recipient is rewritten to toJID in the merged chat (a toJID receipt for
// the same message wins, filling its unset times from the fromJID row), and the chat rows are combined (see mergeRows;
// the toJID row is created from the fromJID row if missing).
func (s *Store) MergeChat(fromJID, toJID string) error {
	if fromJID == "" || toJID == "" {
		return errors.New("store: empty chat JID")
	}
	if fromJID == toJID {
		return nil
	}
	return s.write(func(tx *sql.Tx) error {
		// message_entities has no ON UPDATE CASCADE (spec DDL), so its rows
		// are moved by hand; defer FK checks to commit for that window.
		stmts := []struct {
			q    string
			args []any
		}{
			{`PRAGMA defer_foreign_keys = ON`, nil},
			{`DELETE FROM messages WHERE chat_jid = ?1
				AND id IN (SELECT id FROM messages WHERE chat_jid = ?2)`, []any{fromJID, toJID}},
			{`UPDATE messages SET chat_jid = ?2 WHERE chat_jid = ?1`, []any{fromJID, toJID}},
			{`UPDATE message_entities SET chat_jid = ?2 WHERE chat_jid = ?1`, []any{fromJID, toJID}},
			// Stars move with their messages; a star the toJID chat
			// already has for the same message wins.
			{`DELETE FROM starred_messages WHERE chat_jid = ?1
				AND message_id IN (SELECT message_id FROM starred_messages WHERE chat_jid = ?2)`, []any{fromJID, toJID}},
			{`UPDATE starred_messages SET chat_jid = ?2 WHERE chat_jid = ?1`, []any{fromJID, toJID}},
			{`UPDATE messages SET sender_jid = ?2 WHERE chat_jid = ?2 AND sender_jid = ?1`, []any{fromJID, toJID}},
			{`UPDATE messages SET reply_to_sender = ?2 WHERE chat_jid = ?2 AND reply_to_sender = ?1`, []any{fromJID, toJID}},
			// The LID peer as receipt recipient: a PN row for the same
			// message wins the primary key conflict, after taking the
			// times it lacks from the LID row.
			{mergeReceiptTimesSQL(` AND chat_jid = ?2`), []any{fromJID, toJID}},
			{`DELETE FROM message_receipts WHERE chat_jid = ?2 AND recipient_jid = ?1
				AND EXISTS (SELECT 1 FROM message_receipts p WHERE p.chat_jid = ?2
				AND p.message_id = message_receipts.message_id AND p.recipient_jid = ?2)`, []any{fromJID, toJID}},
			{`UPDATE message_receipts SET recipient_jid = ?2 WHERE chat_jid = ?2 AND recipient_jid = ?1`, []any{fromJID, toJID}},
			{`DELETE FROM pending_delete_for_me WHERE chat_jid = ?1
				AND message_id IN (SELECT message_id FROM pending_delete_for_me WHERE chat_jid = ?2)`, []any{fromJID, toJID}},
			{`UPDATE pending_delete_for_me SET chat_jid = ?2 WHERE chat_jid = ?1`, []any{fromJID, toJID}},
			{`UPDATE pending_delete_for_me SET sender_jid = ?2 WHERE chat_jid = ?2 AND sender_jid = ?1`, []any{fromJID, toJID}},
		}
		for _, st := range stmts {
			if _, err := tx.Exec(st.q, st.args...); err != nil {
				return err
			}
		}
		if err := mergeChatRows(tx, fromJID, toJID); err != nil {
			return err
		}
		_, err := tx.Exec(unarchiveChatSQL, toJID) // now with the messages of both
		return err
	})
}

func mergeChatRows(tx *sql.Tx, fromJID, toJID string) error {
	from, ok, err := readChat(tx, fromJID)
	if err != nil || !ok {
		return err
	}
	to, ok, err := readChat(tx, toJID)
	if err != nil {
		return err
	}
	if !ok {
		_, err := tx.Exec(`UPDATE chats SET jid = ? WHERE jid = ?`, toJID, fromJID)
		return err
	}
	m := mergeRows(from, to)
	if _, err := tx.Exec(`UPDATE chats SET name = ?, pinned_at = ?, archived = ?, archive_at = ?, unarchived_at = ?, muted_until = ?,
		unread_count = ?, last_message_id = ?, last_activity = ?, marked_unread = ?, ephemeral_timer = ?,
		ephemeral_since = ? WHERE jid = ?`,
		m.name, m.pinnedAt, m.archived, m.archiveAt, m.unarchivedAt, m.mutedUntil, m.unread, m.lastID, m.lastActivity, m.markedUnread,
		m.ephTimer, m.ephSince, toJID); err != nil {
		return err
	}
	_, err = tx.Exec(`DELETE FROM chats WHERE jid = ?`, fromJID)
	return err
}
