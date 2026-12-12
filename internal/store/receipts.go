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
