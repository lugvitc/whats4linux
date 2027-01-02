package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/model"
)

const (
	minPage = 1
	maxPage = 200
	// statusChunk bounds the number of IDs bound per SetStatus statement.
	statusChunk = 500
)

// messageCols is the column list scanned by scanMessage. FileName comes from
// the media row when there is one.
const messageCols = `m.chat_jid, m.id, m.sender_jid, m.ts, m.from_me, m.kind, m.text,
	COALESCE(m.reply_to_id, ''), COALESCE(m.reply_to_sender, ''),
	m.edited, m.forwarded, m.deleted, m.status, COALESCE(mm.file_name, ''),
	m.reply_to_kind, m.reply_to_text, COALESCE(m.reply_selection, ''), COALESCE(m.seq, 0), m.view_once,
	EXISTS (SELECT 1 FROM starred_messages s WHERE s.chat_jid = m.chat_jid AND s.message_id = m.id)`

const messageFrom = `FROM messages m
	LEFT JOIN message_media mm ON mm.chat_jid = m.chat_jid AND mm.message_id = m.id`

func validKey(chatJID, id string) error {
	if chatJID == "" || id == "" {
		return fmt.Errorf("store: empty chat JID or message ID (%q, %q)", chatJID, id)
	}
	return nil
}

// ErrInvalidEntity reports an entity whose Offset or Offset+Length falls
// inside a multi-byte UTF-8 sequence of the text.
var ErrInvalidEntity = errors.New("store: entity not on UTF-8 rune boundaries")

// checkEntities rejects in-range entities that split a UTF-8 sequence.
// Out-of-range entities are left for validEntities to drop.
func checkEntities(text string, ents []model.Entity) error {
	for i, e := range validEntities(text, ents) {
		end := e.Offset + e.Length
		if !runeStart(text, e.Offset) || !runeStart(text, end) {
			return fmt.Errorf("%w: entity %d [%d,%d)", ErrInvalidEntity, i, e.Offset, end)
		}
	}
	return nil
}

// runeStart reports whether byte offset i of s (0 <= i <= len(s)) begins a
// rune or is the end of s.
func runeStart(s string, i int) bool {
	return i == len(s) || utf8.RuneStart(s[i])
}

// validEntities drops entities that do not lie inside text. Order is kept.
func validEntities(text string, ents []model.Entity) []model.Entity {
	var out []model.Entity
	for _, e := range ents {
		if e.Offset < 0 || e.Length <= 0 || e.Offset > len(text)-e.Length {
			continue
		}
		out = append(out, e)
	}
	return out
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// statusAdvancesSQL mirrors view.StatusAdvances for the bound new status:
// Failed and Unconfirmed replace Pending; receipts settle Unconfirmed.
const statusAdvancesSQL = `(CASE WHEN ?1 IN (%[1]d,%[4]d) THEN %[2]s = %[3]d WHEN %[2]s = %[4]d THEN ?1 BETWEEN %[5]d AND %[6]d ELSE ?1 > %[2]s END)`

func statusAdvances(col string) string {
	return fmt.Sprintf(statusAdvancesSQL, model.StatusFailed, col, model.StatusPending, model.StatusUnconfirmed, model.StatusSent, model.StatusPlayed)
}

const markInterruptedSQL = "UPDATE messages SET status=? WHERE " + pendingSendWhere

// MarkInterruptedSends gives messages left pending by a previous process an
// honest state before any new send can start.
func (s *Store) MarkInterruptedSends() error {
	return s.write(func(tx *sql.Tx) error {
		_, err := tx.Exec(markInterruptedSQL, model.StatusUnconfirmed)
		return err
	})
}

func replaceEntities(tx *sql.Tx, chatJID, id, text string, ents []model.Entity) error {
	if _, err := tx.Exec(`DELETE FROM message_entities WHERE chat_jid = ? AND message_id = ?`, chatJID, id); err != nil {
		return err
	}
	for i, e := range validEntities(text, ents) {
		var data any
		if e.Data != "" {
			data = e.Data
		}
		if _, err := tx.Exec(`INSERT INTO message_entities
			(chat_jid, message_id, idx, type, offset, length, data) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			chatJID, id, i, int(e.Type), e.Offset, e.Length, data); err != nil {
			return err
		}
	}
	return nil
}

// SaveMessage inserts or replaces message m (keyed by chat and ID) and its
// entities. Re-saving never downgrades the delivery status, and a message
// already marked deleted stays deleted (its text and entities are not
// restored). Entities outside the text are dropped; an entity that splits a
// UTF-8 sequence fails the save with ErrInvalidEntity.
//
// A re-save overwrites text, entities and the edited flag with m's: the
// backend must not re-save an already stored message from history sync, or
// an edit received earlier is undone (use EditMessage for edits).
//
// The reply snippet (m.ReplyToKind/ReplyToText, see
// model.Message.HasReplySnippet) is stored with ReplyToText cut to
// model.MaxReplyText bytes on a rune boundary; a re-save without a snippet
// keeps the stored one, and a re-save that is no longer a reply clears it.
func (s *Store) SaveMessage(m model.Message) error {
	_, err := s.SaveMessageSeq(m)
	return err
}

// SaveMessageSeq is SaveMessage returning the message's arrival sequence
// (model.Message.Seq): a new one for a first insert, the stored one for a
// re-save (m.Seq is ignored; the sequence never changes).
func (s *Store) SaveMessageSeq(m model.Message) (int64, error) {
	return s.saveMessageSeq(m, nil)
}

// SaveMessageSeqWithMedia stores a message and its download details together.
func (s *Store) SaveMessageSeqWithMedia(m model.Message, media Media) (int64, error) {
	return s.saveMessageSeq(m, &media)
}

// Read inside the write transaction. A conflict that keeps the old sequence
// never consumes a new one, and a rollback also rolls back the counter.
const nextMessageSeq = "(SELECT value + 1 FROM message_sequence WHERE id = 1)"

var saveMessageSQL = `INSERT INTO messages
	(chat_jid, id, sender_jid, ts, from_me, kind, text, reply_to_id, reply_to_sender,
	 edited, forwarded, deleted, status, reply_to_kind, reply_to_text, seq, view_once, reply_selection)
	VALUES (?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12, ?13, ?1, ?14, ?15, ` + nextMessageSeq + `, ?16, NULLIF(?17, ''))
	ON CONFLICT (chat_jid, id) DO UPDATE SET
	  sender_jid = excluded.sender_jid, ts = excluded.ts, from_me = excluded.from_me,
	  kind = excluded.kind, text = excluded.text, reply_to_id = excluded.reply_to_id,
	  reply_to_sender = excluded.reply_to_sender, edited = excluded.edited,
	  forwarded = excluded.forwarded, deleted = excluded.deleted, view_once = excluded.view_once,
	  reply_selection = CASE WHEN excluded.reply_to_id IS NULL THEN NULL
	    WHEN messages.reply_to_id = excluded.reply_to_id THEN COALESCE(excluded.reply_selection, messages.reply_selection)
	    ELSE excluded.reply_selection END,
	  reply_to_kind = CASE WHEN excluded.reply_to_id IS NULL THEN NULL
	    ELSE COALESCE(excluded.reply_to_kind, messages.reply_to_kind) END,
	  reply_to_text = CASE WHEN excluded.reply_to_id IS NULL THEN NULL
	    WHEN excluded.reply_to_kind IS NULL THEN messages.reply_to_text
	    ELSE excluded.reply_to_text END,
	  status = CASE WHEN ` + statusAdvances("messages.status") + ` THEN ?1 ELSE messages.status END,
	  seq = COALESCE(messages.seq, excluded.seq)
	WHERE messages.deleted = 0 RETURNING seq`

func (s *Store) saveMessageSeq(m model.Message, media *Media) (int64, error) {
	if err := validKey(m.ChatID, m.ID); err != nil {
		return 0, err
	}
	text, ents := m.Text, m.Entities
	if m.Deleted {
		text, ents = "", nil
	}
	if err := checkEntities(text, ents); err != nil {
		return 0, err
	}
	var replyID, replySender, replyKind, replyText any
	if m.ReplyToID != "" {
		replyID = m.ReplyToID
	}
	if m.ReplyToSender != "" {
		replySender = m.ReplyToSender
	}
	if m.HasReplySnippet() {
		replyKind, replyText = int(m.ReplyToKind), cutUTF8(m.ReplyToText, model.MaxReplyText)
	}
	var seq int64
	err := s.write(func(tx *sql.Tx) error {
		err := tx.Stmt(s.saveMessage).QueryRow(int(m.Status), m.ChatID, m.ID, m.SenderID, m.At.Unix(), boolInt(m.FromMe),
			int(m.Kind), text, replyID, replySender, boolInt(m.Edited), forwardedValue(m), boolInt(m.Deleted),
			replyKind, replyText, boolInt(m.ViewOnce), m.ReplySelection).Scan(&seq)
		if errors.Is(err, sql.ErrNoRows) {
			// A revoked message is excluded by the UPSERT's WHERE clause.
			return tx.QueryRow(`SELECT COALESCE(seq, 0) FROM messages WHERE chat_jid = ? AND id = ?`, m.ChatID, m.ID).Scan(&seq)
		}
		if err != nil {
			return err
		}
		if err := replaceEntities(tx, m.ChatID, m.ID, text, ents); err != nil {
			return err
		}
		if m.Kind == model.KindEvent && !m.Deleted && m.Event != nil {
			ev := *m.Event
			ev.ChatID, ev.ID, ev.HostJID = m.ChatID, m.ID, m.SenderID
			return saveEventTx(tx, ev)
		}
		if media != nil {
			return saveMediaTx(tx, m.ChatID, m.ID, *media)
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return seq, nil
}

// MessageSeq returns the arrival sequence of a stored message (0 when it
// has none), or ErrNotFound.
func (s *Store) MessageSeq(chatJID, id string) (int64, error) {
	var seq sql.NullInt64
	err := s.db.QueryRow(`SELECT seq FROM messages WHERE chat_jid = ? AND id = ?`, chatJID, id).Scan(&seq)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return seq.Int64, err
}

// exists reports whether message (chatJID, id) is stored.
func exists(tx *sql.Tx, chatJID, id string) (bool, error) {
	var one int
	err := tx.QueryRow(`SELECT 1 FROM messages WHERE chat_jid = ? AND id = ?`, chatJID, id).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// EditMessage replaces the text and entities of a message and marks it
// edited; an edited message keeps no business card (an edit never brings
// actions, and the old ones no longer match the text). Edits of a deleted
// message are ignored. ErrNotFound if missing, ErrInvalidEntity if an
// entity splits a UTF-8 sequence.
func (s *Store) EditMessage(chatJID, id, text string, ents []model.Entity) error {
	if err := validKey(chatJID, id); err != nil {
		return err
	}
	if err := checkEntities(text, ents); err != nil {
		return err
	}
	return s.write(func(tx *sql.Tx) error {
		_, err := editMessageTx(tx, chatJID, id, text, ents)
		return err
	})
}

func editMessageTx(tx *sql.Tx, chatJID, id, text string, ents []model.Entity) (bool, error) {
	res, err := tx.Exec(`UPDATE messages SET text = ?, edited = 1
			WHERE chat_jid = ? AND id = ? AND deleted = 0`, text, chatJID, id)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		ok, err := exists(tx, chatJID, id)
		if err != nil {
			return false, err
		}
		if !ok {
			return false, ErrNotFound
		}
		return false, nil
	}
	if err := dropCard(tx, chatJID, id); err != nil {
		return false, err
	}
	return true, replaceEntities(tx, chatJID, id, text, ents)
}

// MarkDeleted marks a message revoked: deleted=1, empty text, no entities,
// no business card and no star (WhatsApp unstars revoked messages; no
// app-state mutation is needed, every device drops the star itself).
// ErrNotFound if missing.
func (s *Store) MarkDeleted(chatJID, id string) error {
	if err := validKey(chatJID, id); err != nil {
		return err
	}
	if err := s.write(func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE messages SET deleted = 1, text = '' WHERE chat_jid = ? AND id = ?`, chatJID, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		if _, err := tx.Exec(`DELETE FROM message_entities WHERE chat_jid = ? AND message_id = ?`, chatJID, id); err != nil {
			return err
		}
		if err := dropCard(tx, chatJID, id); err != nil {
			return err
		}
		_, err = tx.Exec(`DELETE FROM starred_messages WHERE chat_jid = ? AND message_id = ?`, chatJID, id)
		return err
	}); err != nil {
		return err
	}
	// Flush the revoked row's old page images out of the WAL.
	s.checkpointWAL()
	return nil
}

// SetStatus advances the status of the listed messages. It never downgrades,
// and applies the same pending/unconfirmed rules as view.StatusAdvances.
// Unknown IDs are ignored.
func (s *Store) SetStatus(chatJID string, ids []string, st model.MessageStatus) error {
	_, err := s.AdvanceStatus(chatJID, ids, st)
	return err
}

func advanceStatusSQL(n int) string {
	return `UPDATE messages SET status = ?1 WHERE chat_jid = ?2 AND id IN (` +
		placeholders(n) + `) AND ` + statusAdvances("status") + ` RETURNING id`
}

// AdvanceStatus is SetStatus that also returns the IDs whose status
// actually changed (in no particular order), so callers only announce real
// progress.
func (s *Store) AdvanceStatus(chatJID string, ids []string, st model.MessageStatus) ([]string, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var changed []string
	err := s.write(func(tx *sql.Tx) error {
		changed = changed[:0]
		for start := 0; start < len(ids); start += statusChunk {
			chunk := ids[start:min(start+statusChunk, len(ids))]
			var rows *sql.Rows
			var err error
			if len(chunk) == 1 {
				rows, err = tx.Stmt(s.advanceOne).Query(int(st), chatJID, chunk[0])
			} else {
				args := make([]any, 0, len(chunk)+2)
				args = append(args, int(st), chatJID)
				for _, id := range chunk {
					args = append(args, id)
				}
				rows, err = tx.Query(advanceStatusSQL(len(chunk)), args...)
			}
			if err != nil {
				return err
			}
			for rows.Next() {
				var id string
				if err := rows.Scan(&id); err != nil {
					rows.Close()
					return err
				}
				changed = append(changed, id)
			}
			if err := errors.Join(rows.Err(), rows.Close()); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return changed, nil
}

// forwardedValue is the messages.forwarded value of m: its forwarding
// score, 1 for a forward with no known score, 0 when not forwarded.
func forwardedValue(m model.Message) int {
	switch {
	case m.ForwardingScore > 0:
		return m.ForwardingScore
	case m.Forwarded:
		return 1
	}
	return 0
}

func placeholders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

type rowScanner interface{ Scan(dest ...any) error }

func scanMessage(r rowScanner) (model.Message, error) {
	var m model.Message
	var ts int64
	var fromMe, edited, forwarded, deleted, viewOnce, starred int
	var replyKind sql.NullInt64
	var replyText sql.NullString
	err := r.Scan(&m.ChatID, &m.ID, &m.SenderID, &ts, &fromMe, &m.Kind, &m.Text,
		&m.ReplyToID, &m.ReplyToSender, &edited, &forwarded, &deleted, &m.Status, &m.FileName,
		&replyKind, &replyText, &m.ReplySelection, &m.Seq, &viewOnce, &starred)
	m.ForwardingScore = max(forwarded, 0)
	m.ViewOnce, m.Starred = viewOnce != 0, starred != 0
	if m.ReplyToID != "" && replyKind.Valid {
		m.ReplyToKind, m.ReplyToText = model.MessageKind(replyKind.Int64), replyText.String
	}
	m.At = time.Unix(ts, 0)
	m.FromMe, m.Edited, m.Forwarded, m.Deleted = fromMe != 0, edited != 0, forwarded != 0, deleted != 0
	if m.Deleted {
		// One representation of a revoked message everywhere above the store.
		m.Kind, m.Text, m.FileName = model.KindDeleted, "", ""
	}
	return m, err
}

// Message returns one message with its entities, or ErrNotFound.
func (s *Store) Message(chatJID, id string) (model.Message, error) {
	row := s.db.QueryRow(`SELECT `+messageCols+` `+messageFrom+` WHERE m.chat_jid = ? AND m.id = ?`, chatJID, id)
	m, err := scanMessage(row)
	if errors.Is(err, sql.ErrNoRows) {
		return model.Message{}, ErrNotFound
	}
	if err != nil {
		return model.Message{}, err
	}
	msgs := []model.Message{m}
	if err := s.loadEntities(chatJID, msgs); err != nil {
		return model.Message{}, err
	}
	return msgs[0], nil
}

// HasMessage reports whether a message is stored (deleted ones included).
func (s *Store) HasMessage(chatJID, id string) (bool, error) {
	var one int
	err := s.db.QueryRow(`SELECT 1 FROM messages WHERE chat_jid = ? AND id = ?`, chatJID, id).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// Messages returns up to limit messages of a chat strictly before cursor
// (newest page when before is nil), ordered oldest to newest: by time, then
// arrival sequence (Seq), then ID. Hidden rows are left out by the query,
// so pages stay full and cursors work as before. limit is clamped to
// 1..200. Cursor times are compared at second precision. A cursor without Seq takes the
// sequence of its message (by ID; a row without a sequence counts as 0 and
// sorts first in its second); when the message is not stored, messages at
// the cursor's second are compared by ID.
func (s *Store) Messages(chatJID string, limit int, before *model.Cursor) ([]model.Message, error) {
	limit = max(minPage, min(limit, maxPage))
	q := `SELECT ` + messageCols + ` ` + messageFrom + ` WHERE m.chat_jid = ? AND ` + visibleRow("m")
	args := []any{chatJID}
	if before != nil {
		clause, cargs, err := s.beforeClause(chatJID, *before)
		if err != nil {
			return nil, err
		}
		q += clause
		args = append(args, cargs...)
	}
	q += ` ORDER BY m.ts DESC, m.seq DESC, m.id DESC LIMIT ?`
	args = append(args, limit)

	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Message
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	if err := s.loadEntities(chatJID, out); err != nil {
		return nil, err
	}
	return out, nil
}

// beforeClause is the " AND ..." condition (on alias m) of the rows of
// chatJID strictly before cursor, with its arguments; see Messages for the
// cursor semantics.
func (s *Store) beforeClause(chatJID string, before model.Cursor) (string, []any, error) {
	ts, seq := before.At.Unix(), before.Seq
	known := seq > 0
	if !known && before.ID != "" {
		got, err := s.MessageSeq(chatJID, before.ID)
		switch {
		case err == nil:
			seq, known = got, true // 0 = a row without one: it sorts first in its second
		case !errors.Is(err, ErrNotFound):
			return "", nil, err
		}
	}
	if known {
		return ` AND (m.ts < ? OR (m.ts = ? AND (COALESCE(m.seq, 0) < ? OR (COALESCE(m.seq, 0) = ? AND m.id < ?))))`,
			[]any{ts, ts, seq, seq, before.ID}, nil
	}
	return ` AND (m.ts < ? OR (m.ts = ? AND m.id < ?))`, []any{ts, ts, before.ID}, nil
}

// OldestBefore returns the ID of chatJID's oldest stored message strictly
// before cursor, Hidden rows included (Messages leaves them out), or
// ErrNotFound when there is none. It anchors requests for older history
// when the rows left before a short page are all hidden.
func (s *Store) OldestBefore(chatJID string, before model.Cursor) (string, error) {
	clause, args, err := s.beforeClause(chatJID, before)
	if err != nil {
		return "", err
	}
	var id string
	err = s.db.QueryRow(`SELECT m.id FROM messages m WHERE m.chat_jid = ?`+clause+`
		ORDER BY m.ts ASC, m.seq ASC, m.id ASC LIMIT 1`, append([]any{chatJID}, args...)...).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return id, err
}

// loadEntities fills Entities of msgs (all from chatJID) in one query.
func (s *Store) loadEntities(chatJID string, msgs []model.Message) error {
	if len(msgs) == 0 {
		return nil
	}
	pos := make(map[string]int, len(msgs))
	args := make([]any, 0, len(msgs)+1)
	args = append(args, chatJID)
	for i, m := range msgs {
		pos[m.ID] = i
		args = append(args, m.ID)
	}
	rows, err := s.db.Query(`SELECT message_id, type, offset, length, COALESCE(data, '')
		FROM message_entities WHERE chat_jid = ? AND message_id IN (`+placeholders(len(msgs))+`)
		ORDER BY message_id, idx`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var e model.Entity
		if err := rows.Scan(&id, &e.Type, &e.Offset, &e.Length, &e.Data); err != nil {
			return err
		}
		i := pos[id]
		msgs[i].Entities = append(msgs[i].Entities, e)
	}
	return rows.Err()
}

// RetimeMessage moves a stored message to time at (an own message gets the
// server's timestamp once the send is acknowledged) and keeps its chat's
// preview consistent: a chat whose preview is this message takes the newest
// message (by time, then arrival sequence, then ID) as its preview and activity; otherwise the
// message becomes the preview only if it is now the newest. ErrNotFound if
// the message is missing.
func (s *Store) RetimeMessage(chatJID, id string, at time.Time) error {
	if err := validKey(chatJID, id); err != nil {
		return err
	}
	return s.write(func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE messages SET ts = ? WHERE chat_jid = ? AND id = ?`, at.Unix(), chatJID, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		var last sql.NullString
		var activity int64
		err = tx.QueryRow(`SELECT last_message_id, last_activity FROM chats WHERE jid = ?`, chatJID).Scan(&last, &activity)
		if errors.Is(err, sql.ErrNoRows) {
			return nil // a message without a chat row: nothing to keep in step
		}
		if err != nil {
			return err
		}
		switch {
		case last.Valid && last.String == id:
			_, err = tx.Exec(`UPDATE chats SET (last_message_id, last_activity) =
				(SELECT id, ts FROM messages WHERE chat_jid = ?1 ORDER BY ts DESC, seq DESC, id DESC LIMIT 1)
				WHERE jid = ?1`, chatJID)
		case at.Unix() >= activity:
			_, err = tx.Exec(`UPDATE chats SET last_message_id = ?, last_activity = ? WHERE jid = ?`, id, at.Unix(), chatJID)
		}
		return err
	})
}

// cutUTF8 returns the longest prefix of s of at most n bytes that does not
// split a UTF-8 sequence. Invalid bytes (such as stray continuation bytes)
// count as single one-byte runes, so they are kept up to the limit.
func cutUTF8(s string, n int) string {
	if len(s) <= n {
		return s
	}
	end := 0
	for end < len(s) {
		_, size := utf8.DecodeRuneInString(s[end:])
		if end+size > n {
			break
		}
		end += size
	}
	return s[:end]
}

// BeginRetry claims one failed or unconfirmed outgoing row. Only the caller
// winning this conditional write may send.
func (s *Store) BeginRetry(chatID, id string) (bool, error) {
	var claimed bool
	err := s.write(func(tx *sql.Tx) error {
		res, err := tx.Exec("UPDATE messages SET status=? WHERE chat_jid=? AND id=? AND from_me=1 AND deleted=0 AND status IN (?,?)", model.StatusPending, chatID, id, model.StatusFailed, model.StatusUnconfirmed)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		claimed = n == 1
		return err
	})
	return claimed, err
}
