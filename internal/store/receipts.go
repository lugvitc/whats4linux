package store

import (
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// ErrInvalidReceipt reports a receipt that cannot be stored: a status other
// than Delivered, Read or Played, a time before 1970-01-01T00:00:01Z, or an
// empty recipient.
var ErrInvalidReceipt = errors.New("store: invalid receipt")

// Receipt is one recipient's delivery times of a message (a
// message_receipts row). Times have second precision.
type Receipt struct {
	RecipientJID                  string
	DeliveredAt, ReadAt, PlayedAt time.Time // zero = not yet / unknown
}

// Latest returns the newest of the receipt's three times (zero if none).
func (r Receipt) Latest() time.Time {
	out := r.DeliveredAt
	for _, t := range []time.Time{r.ReadAt, r.PlayedAt} {
		if t.After(out) {
			out = t
		}
	}
	return out
}

// receiptColumn maps a receipt status to its time column (a constant, so
// it is safe to splice into SQL).
func receiptColumn(st model.MessageStatus) (string, bool) {
	switch st {
	case model.StatusDelivered:
		return "delivered_at", true
	case model.StatusRead:
		return "read_at", true
	case model.StatusPlayed:
		return "played_at", true
	}
	return "", false
}

// UpsertReceipts records that recipientJID reached status st (Delivered,
// Read or Played) at time at for each message ids names in chatJID, in one
// write transaction. Only the column of st is written, and only when it is
// still unset: a recorded time is never moved or cleared (a duplicate or
// late receipt keeps the first time). Other columns are left alone, so a
// read receipt does not invent a delivery time. Messages that are not
// stored are skipped. It returns the IDs whose row changed, in input order
// without duplicates. ErrInvalidReceipt for a bad status, time or
// recipient.
func (s *Store) UpsertReceipts(chatJID string, ids []string, recipientJID string, st model.MessageStatus, at time.Time) ([]string, error) {
	col, ok := receiptColumn(st)
	switch {
	case chatJID == "":
		return nil, errors.New("store: empty chat JID")
	case !ok:
		return nil, fmt.Errorf("%w: status %d", ErrInvalidReceipt, st)
	case recipientJID == "":
		return nil, fmt.Errorf("%w: empty recipient", ErrInvalidReceipt)
	case at.Unix() <= 0:
		return nil, fmt.Errorf("%w: time %v", ErrInvalidReceipt, at)
	}
	if len(ids) == 0 {
		return nil, nil
	}
	q := `INSERT INTO message_receipts (chat_jid, message_id, recipient_jid, ` + col + `)
		VALUES (?, ?, ?, ?)
		ON CONFLICT (chat_jid, message_id, recipient_jid) DO UPDATE SET ` + col + ` = excluded.` + col + `
		WHERE message_receipts.` + col + ` IS NULL`
	var changed []string
	err := s.write(func(tx *sql.Tx) error {
		changed = nil
		seen := map[string]bool{}
		for _, id := range ids {
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			ok, err := exists(tx, chatJID, id)
			if err != nil {
				return err
			}
			if !ok {
				continue
			}
			res, err := tx.Exec(q, chatJID, id, recipientJID, at.Unix())
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n > 0 {
				changed = append(changed, id)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return changed, nil
}

// Receipts returns the receipts of message (chatJID, id), newest first (by
// Receipt.Latest), then by recipient. A message without receipts (or not
// stored) has none.
func (s *Store) Receipts(chatJID, id string) ([]Receipt, error) {
	rows, err := s.db.Query(`SELECT recipient_jid, delivered_at, read_at, played_at
		FROM message_receipts WHERE chat_jid = ? AND message_id = ?
		ORDER BY MAX(COALESCE(delivered_at, 0), COALESCE(read_at, 0), COALESCE(played_at, 0)) DESC,
		  recipient_jid ASC`, chatJID, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Receipt
	for rows.Next() {
		var r Receipt
		var d, rd, p sql.NullInt64
		if err := rows.Scan(&r.RecipientJID, &d, &rd, &p); err != nil {
			return nil, err
		}
		r.DeliveredAt, r.ReadAt, r.PlayedAt = unixOrZero(d), unixOrZero(rd), unixOrZero(p)
		out = append(out, r)
	}
	return out, rows.Err()
}

// unixOrZero converts a nullable Unix-seconds column to a time (zero for
// NULL).
func unixOrZero(v sql.NullInt64) time.Time {
	if !v.Valid {
		return time.Time{}
	}
	return time.Unix(v.Int64, 0)
}

// mergeReceiptTimesSQL fills, for every receipt of recipient ?2 that also
// has a row for recipient ?1 on the same message, the times ?2 lacks from
// the ?1 row (a known time is kept: the ?2 row wins). extra narrows the
// rows (e.g. ` AND chat_jid = ?2`). RewriteSender and MergeChat run it
// before dropping the ?1 rows that conflict.
func mergeReceiptTimesSQL(extra string) string {
	other := func(col string) string {
		return `(SELECT l.` + col + ` FROM message_receipts l WHERE l.chat_jid = message_receipts.chat_jid
			AND l.message_id = message_receipts.message_id AND l.recipient_jid = ?1)`
	}
	return `UPDATE message_receipts SET
		delivered_at = COALESCE(delivered_at, ` + other("delivered_at") + `),
		read_at = COALESCE(read_at, ` + other("read_at") + `),
		played_at = COALESCE(played_at, ` + other("played_at") + `)
		WHERE recipient_jid = ?2` + extra + ` AND EXISTS (SELECT 1 FROM message_receipts l
			WHERE l.chat_jid = message_receipts.chat_jid AND l.message_id = message_receipts.message_id
			AND l.recipient_jid = ?1)`
}

// ReceiptCount is how many recipients of a message reached each status:
// Delivered counts every recipient with any receipt (a read or played
// receipt proves delivery), Read counts Read and Played, Played only
// Played.
type ReceiptCount struct{ Delivered, Read, Played int }

// CountReceipts counts rs at each status (see ReceiptCount); among (nil =
// everyone) restricts the count to those recipient JIDs. Rows without any
// time (expected-recipient snapshots) count nowhere.
func CountReceipts(rs []Receipt, among map[string]bool) ReceiptCount {
	var c ReceiptCount
	for _, r := range rs {
		if among == nil || among[r.RecipientJID] {
			c = c.add(r)
		}
	}
	return c
}

// add adds r to c.
func (c ReceiptCount) add(r Receipt) ReceiptCount {
	switch {
	case !r.PlayedAt.IsZero():
		c.Played++
		c.Read++
		c.Delivered++
	case !r.ReadAt.IsZero():
		c.Read++
		c.Delivered++
	case !r.DeliveredAt.IsZero():
		c.Delivered++
	}
	return c
}

// ReceiptCounts counts, for each message of ids in chatJID, the recipients
// at each status (see ReceiptCount). among (nil = everyone) restricts the
// count to those recipient JIDs (the group's current members, so a member
// who left does not count). Messages without counted receipts are absent
// from the map.
func (s *Store) ReceiptCounts(chatJID string, ids []string, among map[string]bool) (map[string]ReceiptCount, error) {
	out := map[string]ReceiptCount{}
	for start := 0; start < len(ids); start += statusChunk {
		chunk := ids[start:min(start+statusChunk, len(ids))]
		args := make([]any, 0, len(chunk)+1)
		args = append(args, chatJID)
		for _, id := range chunk {
			args = append(args, id)
		}
		if err := s.countChunk(out, args, len(chunk), among); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *Store) countChunk(out map[string]ReceiptCount, args []any, n int, among map[string]bool) error {
	rows, err := s.db.Query(`SELECT message_id, recipient_jid, delivered_at, read_at, played_at
		FROM message_receipts WHERE chat_jid = ? AND message_id IN (`+placeholders(n)+`)`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var r Receipt
		var d, rd, p sql.NullInt64
		if err := rows.Scan(&id, &r.RecipientJID, &d, &rd, &p); err != nil {
			return err
		}
		if among != nil && !among[r.RecipientJID] {
			continue
		}
		r.DeliveredAt, r.ReadAt, r.PlayedAt = unixOrZero(d), unixOrZero(rd), unixOrZero(p)
		if c := out[id].add(r); c != (ReceiptCount{}) {
			out[id] = c
		}
	}
	return rows.Err()
}

// OwnMessagesBelow returns up to limit IDs of our own messages in chatJID
// that were sent (status Sent or later, so neither pending nor failed) but
// are still below st, newest first. limit <= 0 returns none.
func (s *Store) OwnMessagesBelow(chatJID string, st model.MessageStatus, limit int) ([]string, error) {
	if limit <= 0 {
		return nil, nil
	}
	rows, err := s.db.Query(`SELECT id FROM messages
		WHERE chat_jid = ? AND from_me = 1 AND deleted = 0 AND status >= ? AND status < ? AND status != ?
		ORDER BY ts DESC, seq DESC, id DESC LIMIT ?`,
		chatJID, int(model.StatusSent), int(st), int(model.StatusFailed), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// MessageReceipt is one recipient's receipt of one message, for
// ImportReceipts.
type MessageReceipt struct {
	MessageID string
	Receipt
}

// ImportReceipts merges receipts from history sync into chatJID in one
// write transaction: each known time fills its column only when that is
// still unset (the first recorded time is kept, as UpsertReceipts).
// Receipts of messages that are not stored, with an empty message ID or
// recipient, or without any time after 1970-01-01T00:00:01Z are skipped.
// It returns how many rows changed.
func (s *Store) ImportReceipts(chatJID string, rs []MessageReceipt) (int, error) {
	if chatJID == "" {
		return 0, errors.New("store: empty chat JID")
	}
	if len(rs) == 0 {
		return 0, nil
	}
	unix := func(t time.Time) any {
		if t.Unix() <= 0 {
			return nil
		}
		return t.Unix()
	}
	const q = `INSERT INTO message_receipts (chat_jid, message_id, recipient_jid, delivered_at, read_at, played_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (chat_jid, message_id, recipient_jid) DO UPDATE SET
		  delivered_at = COALESCE(delivered_at, excluded.delivered_at),
		  read_at = COALESCE(read_at, excluded.read_at),
		  played_at = COALESCE(played_at, excluded.played_at)
		WHERE (message_receipts.delivered_at IS NULL AND excluded.delivered_at IS NOT NULL)
		   OR (message_receipts.read_at IS NULL AND excluded.read_at IS NOT NULL)
		   OR (message_receipts.played_at IS NULL AND excluded.played_at IS NOT NULL)`
	var n int
	err := s.write(func(tx *sql.Tx) error {
		n = 0
		known := map[string]bool{}
		for _, r := range rs {
			d, rd, p := unix(r.DeliveredAt), unix(r.ReadAt), unix(r.PlayedAt)
			if r.MessageID == "" || r.RecipientJID == "" || (d == nil && rd == nil && p == nil) {
				continue
			}
			ok, seen := known[r.MessageID]
			if !seen {
				var err error
				if ok, err = exists(tx, chatJID, r.MessageID); err != nil {
					return err
				}
				known[r.MessageID] = ok
			}
			if !ok {
				continue
			}
			res, err := tx.Exec(q, chatJID, r.MessageID, r.RecipientJID, d, rd, p)
			if err != nil {
				return err
			}
			if c, _ := res.RowsAffected(); c > 0 {
				n++
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return n, nil
}

// ReceiptsOf returns the receipts of each message of ids in chatJID, rows
// without any time (snapshot rows) included, each message's rows ordered
// by recipient. Messages without rows are absent from the map.
func (s *Store) ReceiptsOf(chatJID string, ids []string) (map[string][]Receipt, error) {
	out := map[string][]Receipt{}
	for start := 0; start < len(ids); start += statusChunk {
		chunk := ids[start:min(start+statusChunk, len(ids))]
		args := make([]any, 0, len(chunk)+1)
		args = append(args, chatJID)
		for _, id := range chunk {
			args = append(args, id)
		}
		if err := s.receiptsChunk(out, args, len(chunk)); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *Store) receiptsChunk(out map[string][]Receipt, args []any, n int) error {
	rows, err := s.db.Query(`SELECT message_id, recipient_jid, delivered_at, read_at, played_at
		FROM message_receipts WHERE chat_jid = ? AND message_id IN (`+placeholders(n)+`)
		ORDER BY message_id, recipient_jid`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var r Receipt
		var d, rd, p sql.NullInt64
		if err := rows.Scan(&id, &r.RecipientJID, &d, &rd, &p); err != nil {
			return err
		}
		r.DeliveredAt, r.ReadAt, r.PlayedAt = unixOrZero(d), unixOrZero(rd), unixOrZero(p)
		out[id] = append(out[id], r)
	}
	return rows.Err()
}

// SnapshotRecipients records who is expected to receive message (chatJID,
// id): one row per recipient JID with no times, in one write transaction.
// Existing rows are kept as they are (a receipt that arrived first keeps
// its times). Empty JIDs are skipped. It reports false, writing nothing,
// when the message is not stored (yet).
func (s *Store) SnapshotRecipients(chatJID, id string, recipients []string) (bool, error) {
	if chatJID == "" || id == "" {
		return false, errors.New("store: empty chat JID or message ID")
	}
	var stored bool
	err := s.write(func(tx *sql.Tx) error {
		ok, err := exists(tx, chatJID, id)
		if err != nil || !ok {
			stored = false
			return err
		}
		stored = true
		for _, r := range recipients {
			if r == "" {
				continue
			}
			if _, err := tx.Exec(`INSERT INTO message_receipts (chat_jid, message_id, recipient_jid)
				VALUES (?, ?, ?) ON CONFLICT (chat_jid, message_id, recipient_jid) DO NOTHING`, chatJID, id, r); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return false, err
	}
	return stored, nil
}
