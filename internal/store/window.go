package store

import (
	"errors"

	"github.com/lugvitc/whats4linux/internal/model"
)

// Window radius bounds of MessagesAround (messages on each side).
const (
	DefaultWindowRadius = 25
	MaxWindowRadius     = 50
)

// MessagesAfter returns up to limit messages of a chat strictly after
// cursor, oldest to newest, and whether more follow them. It mirrors
// Messages: same order (time, arrival sequence, ID), same cursor rules
// (a cursor without Seq takes its message's sequence by ID; an unknown
// message compares by ID within its second), Hidden rows left out, limit
// clamped to 1..200.
func (s *Store) MessagesAfter(chatJID string, limit int, after model.Cursor) ([]model.Message, bool, error) {
	limit = max(minPage, min(limit, maxPage))
	clause, cargs, err := s.afterClause(chatJID, after)
	if err != nil {
		return nil, false, err
	}
	args := append([]any{chatJID}, cargs...)
	rows, err := s.db.Query(`SELECT `+messageCols+` `+messageFrom+` WHERE m.chat_jid = ? AND `+visibleRow("m")+clause+`
		ORDER BY m.ts ASC, m.seq ASC, m.id ASC LIMIT ?`, append(args, limit+1)...)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	out := []model.Message{}
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, false, err
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	newer := len(out) > limit
	if newer {
		out = out[:limit]
	}
	if err := s.loadEntities(chatJID, out); err != nil {
		return nil, false, err
	}
	return out, newer, nil
}

// afterClause is beforeClause's mirror: the " AND ..." condition of the
// rows of chatJID strictly after cursor, with its arguments.
func (s *Store) afterClause(chatJID string, after model.Cursor) (string, []any, error) {
	ts, seq := after.At.Unix(), after.Seq
	known := seq > 0
	if !known && after.ID != "" {
		got, err := s.MessageSeq(chatJID, after.ID)
		switch {
		case err == nil:
			seq, known = got, true
		case !errors.Is(err, ErrNotFound):
			return "", nil, err
		}
	}
	if known {
		return ` AND (m.ts > ? OR (m.ts = ? AND (COALESCE(m.seq, 0) > ? OR (COALESCE(m.seq, 0) = ? AND m.id > ?))))`,
			[]any{ts, ts, seq, seq, after.ID}, nil
	}
	return ` AND (m.ts > ? OR (m.ts = ? AND m.id > ?))`, []any{ts, ts, after.ID}, nil
}

// MessagesAround returns the stored history around message id of a chat:
// up to radius messages before it, the message, and up to radius after,
// oldest to newest (Hidden rows left out). radius <= 0 is
// DefaultWindowRadius; more than MaxWindowRadius is MaxWindowRadius.
// hasNewer reports stored messages after the window. hasOlder is always
// true: either stored messages precede the window, or the window starts
// the local history and the phone may still hold older messages; as with
// the newest page, only an empty older page ends the history. A missing
// or Hidden target is ErrNotFound; a revoked one is shown as deleted.
func (s *Store) MessagesAround(chatJID, id string, radius int) (msgs []model.Message, hasOlder, hasNewer bool, err error) {
	if radius <= 0 {
		radius = DefaultWindowRadius
	}
	radius = min(radius, MaxWindowRadius)
	target, err := s.Message(chatJID, id)
	if err != nil {
		return nil, false, false, err
	}
	if Hidden(target) {
		return nil, false, false, ErrNotFound
	}
	at := model.CursorOf(target)
	older, err := s.Messages(chatJID, radius, &at)
	if err != nil {
		return nil, false, false, err
	}
	newer, hasNewer, err := s.MessagesAfter(chatJID, radius, at)
	if err != nil {
		return nil, false, false, err
	}
	msgs = make([]model.Message, 0, len(older)+1+len(newer))
	msgs = append(append(append(msgs, older...), target), newer...)
	return msgs, true, hasNewer, nil
}
