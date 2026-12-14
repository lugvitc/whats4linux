package store

import (
	"github.com/lugvitc/whats4linux/internal/model"
)

// Batch reads for M3's enrichers (quotes, link previews): one query per
// idChunk IDs, never one per message. Duplicate and empty IDs are ignored;
// IDs that are not stored (or belong to another chat) are absent from the
// result. Disk I/O; never call them on the GTK main thread.

// uniqueIDs returns ids without "" and duplicates, in first-seen order.
func uniqueIDs(ids []string) []string {
	seen := make(map[string]bool, len(ids))
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// MessagesByID returns the listed messages of chatJID with their entities,
// keyed by ID (revoked ones as KindDeleted, like Message).
func (s *Store) MessagesByID(chatJID string, ids []string) (map[string]model.Message, error) {
	out := make(map[string]model.Message)
	ids = uniqueIDs(ids)
	if chatJID == "" || len(ids) == 0 {
		return out, nil
	}
	err := inChunks(ids, func(args []any, marks string) error {
		rows, err := s.db.Query(`SELECT `+messageCols+` `+messageFrom+`
			WHERE m.chat_jid = ? AND m.id IN (`+marks+`)`, append([]any{chatJID}, args...)...)
		if err != nil {
			return err
		}
		var part []model.Message
		for rows.Next() {
			m, err := scanMessage(rows)
			if err != nil {
				rows.Close()
				return err
			}
			part = append(part, m)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		if err := s.loadEntities(chatJID, part); err != nil {
			return err
		}
		for _, m := range part {
			out[m.ID] = m
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// LinkPreviewsFor returns the link previews of the listed messages of
// chatJID, keyed by message ID (with the stored poster bytes, if any).
func (s *Store) LinkPreviewsFor(chatJID string, ids []string) (map[string]LinkPreview, error) {
	out := make(map[string]LinkPreview)
	ids = uniqueIDs(ids)
	if chatJID == "" || len(ids) == 0 {
		return out, nil
	}
	err := inChunks(ids, func(args []any, marks string) error {
		rows, err := s.db.Query(`SELECT message_id, COALESCE(url, ''), COALESCE(title, ''),
			COALESCE(description, ''), thumbnail, COALESCE(direct_path, ''), media_key,
			file_sha256, file_enc_sha256
			FROM link_previews WHERE chat_jid = ? AND message_id IN (`+marks+`)`,
			append([]any{chatJID}, args...)...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			var lp LinkPreview
			if err := rows.Scan(&id, &lp.URL, &lp.Title, &lp.Description, &lp.Thumbnail, &lp.DirectPath,
				&lp.MediaKey, &lp.FileSHA256, &lp.FileEncSHA256); err != nil {
				return err
			}
			out[id] = lp
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ThumbnailsFor returns the stored media preview bytes of the listed
// messages of chatJID, keyed by message ID. Messages without a media row
// or without a stored preview are absent; the "unavailable" marker is
// returned as stored (the caller decides).
func (s *Store) ThumbnailsFor(chatJID string, ids []string) (map[string][]byte, error) {
	out := make(map[string][]byte)
	ids = uniqueIDs(ids)
	if chatJID == "" || len(ids) == 0 {
		return out, nil
	}
	err := inChunks(ids, func(args []any, marks string) error {
		rows, err := s.db.Query(`SELECT message_id, thumbnail FROM message_media
			WHERE chat_jid = ? AND message_id IN (`+marks+`) AND length(thumbnail) > 0`,
			append([]any{chatJID}, args...)...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			var thumb []byte
			if err := rows.Scan(&id, &thumb); err != nil {
				return err
			}
			out[id] = thumb
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
