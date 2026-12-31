package store

import (
	"errors"
	"strings"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
)

// GalleryMessages pages a chat's non-deleted, non-Hidden messages whose
// kind is in kinds, or (links) that carry a URL entity, strictly before `before` (nil
// = newest), ordered newest→oldest, with entities. The order and cursor
// semantics are those of Messages (At, then Seq, then ID); limit is
// clamped to 1..200 like Messages. No kinds and no links is an empty page.
func (s *Store) GalleryMessages(chatJID string, kinds []model.MessageKind, links bool, limit int, before *model.Cursor) ([]model.Message, error) {
	if len(kinds) == 0 && !links {
		return nil, nil
	}
	limit = max(minPage, min(limit, maxPage))
	var filter []string
	args := []any{chatJID}
	if len(kinds) > 0 {
		filter = append(filter, `m.kind IN (`+placeholders(len(kinds))+`)`)
		for _, k := range kinds {
			args = append(args, int(k))
		}
	}
	if links {
		filter = append(filter, `EXISTS (SELECT 1 FROM message_entities e
			WHERE e.chat_jid = m.chat_jid AND e.message_id = m.id AND e.type = ?)`)
		args = append(args, int(textfmt.URL))
	}
	q := `SELECT ` + messageCols + ` ` + messageFrom + `
		WHERE m.chat_jid = ? AND m.deleted = 0 AND ` + visibleRow("m") + ` AND (` + strings.Join(filter, ` OR `) + `)`
	if before != nil {
		clause, cargs, err := s.galleryBefore(chatJID, before)
		if err != nil {
			return nil, err
		}
		q += clause
		args = append(args, cargs...)
	}
	q += ` ORDER BY m.ts DESC, COALESCE(m.seq, 0) DESC, m.id DESC LIMIT ?`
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
	if err := s.loadEntities(chatJID, out); err != nil {
		return nil, err
	}
	return out, nil
}

// galleryBefore is the "strictly before" condition of a cursor, as in
// Messages: with the cursor's sequence (or the one stored for its ID) the
// order is (ts, seq, id); otherwise (ts, id).
func (s *Store) galleryBefore(chatJID string, before *model.Cursor) (string, []any, error) {
	ts, seq := before.At.Unix(), before.Seq
	known := seq > 0
	if !known && before.ID != "" {
		got, err := s.MessageSeq(chatJID, before.ID)
		switch {
		case err == nil:
			seq, known = got, true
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

// GlobalGalleryMessages pages non-deleted, visible messages across all chats
// whose kind is in kinds, or (links) that carry a URL entity, strictly before
// `before` (nil = newest), ordered newest→oldest, with entities.
func (s *Store) GlobalGalleryMessages(kinds []model.MessageKind, links bool, limit int, before *model.Cursor) ([]model.Message, error) {
	if len(kinds) == 0 && !links {
		return nil, nil
	}
	limit = max(minPage, min(limit, maxPage))
	var filter []string
	var args []any
	if len(kinds) > 0 {
		filter = append(filter, `m.kind IN (`+placeholders(len(kinds))+`)`)
		for _, k := range kinds {
			args = append(args, int(k))
		}
	}
	if links {
		filter = append(filter, `EXISTS (SELECT 1 FROM message_entities e
			WHERE e.chat_jid = m.chat_jid AND e.message_id = m.id AND e.type = ?)`)
		args = append(args, int(textfmt.URL))
	}
	q := `SELECT ` + messageCols + ` ` + messageFrom + `
		WHERE m.deleted = 0 AND ` + visibleRow("m") + ` AND (` + strings.Join(filter, ` OR `) + `)`
	if before != nil {
		ts, seq := before.At.Unix(), before.Seq
		if seq > 0 {
			q += ` AND (m.ts < ? OR (m.ts = ? AND (COALESCE(m.seq, 0) < ? OR (COALESCE(m.seq, 0) = ? AND m.id < ?))))`
			args = append(args, ts, ts, seq, seq, before.ID)
		} else {
			q += ` AND (m.ts < ? OR (m.ts = ? AND m.id < ?))`
			args = append(args, ts, ts, before.ID)
		}
	}
	q += ` ORDER BY m.ts DESC, COALESCE(m.seq, 0) DESC, m.id DESC LIMIT ?`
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
	byChat := make(map[string][]int)
	for i := range out {
		byChat[out[i].ChatID] = append(byChat[out[i].ChatID], i)
	}
	for chatID, idxs := range byChat {
		sub := make([]model.Message, len(idxs))
		for j, idx := range idxs {
			sub[j] = out[idx]
		}
		if err := s.loadEntities(chatID, sub); err != nil {
			return nil, err
		}
		for j, idx := range idxs {
			out[idx].Entities = sub[j].Entities
		}
	}
	return out, nil
}
