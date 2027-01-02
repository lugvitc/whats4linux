package store

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// PendingDeletes lists local deletions awaiting sync to linked devices.
func (s *Store) PendingDeletes() ([]model.Message, error) {
	rows, err := s.db.Query(`SELECT chat_jid, message_id, sender_jid, from_me, ts FROM pending_delete_for_me ORDER BY seq`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Message
	for rows.Next() {
		var m model.Message
		var fromMe int
		var ts int64
		if err := rows.Scan(&m.ChatID, &m.ID, &m.SenderID, &fromMe, &ts); err != nil {
			return nil, err
		}
		m.FromMe, m.At = fromMe != 0, time.Unix(ts, 0)
		out = append(out, m)
	}
	return out, rows.Err()
}

// ClearPendingDelete marks one linked-device deletion as sent.
func (s *Store) ClearPendingDelete(chatID, id string) error {
	return s.write(func(tx *sql.Tx) error {
		_, err := tx.Exec(`DELETE FROM pending_delete_for_me WHERE chat_jid = ? AND message_id = ?`, chatID, id)
		return err
	})
}

// DeletedMedia is the media of a message DeleteMessagesFull removed, so
// the caller can delete the cached download.
type DeletedMedia struct {
	MessageID  string
	Mimetype   string
	FileName   string
	FileSHA256 []byte // nil when unknown
	// Shared: another stored message still has media with the same
	// FileSHA256 (a forwarded copy), so a content-addressed download must
	// be kept.
	Shared bool
}

// DeleteResult is what DeleteMessagesFull removed.
type DeleteResult struct {
	Removed []string       // deleted message IDs, in input order
	Media   []DeletedMedia // media rows of the deleted messages
	// UnreadDropped is how much the chat's unread count went down: deleted
	// messages among the newest unread_count incoming ones.
	UnreadDropped int
}

// DeleteMessages is DeleteMessagesFull returning only the removed IDs.
func (s *Store) DeleteMessages(chatJID string, ids []string) ([]string, error) {
	res, err := s.DeleteMessagesFull(chatJID, ids)
	return res.Removed, err
}

// DeleteMessagesFull deletes the listed messages of a chat ("delete for
// me"):
//   - their child rows (entities, media, reactions, receipts, polls,
//     votes, link previews, pins) cascade;
//   - when the chat's preview message (chats.last_message_id) was among
//     them, the preview moves to the newest remaining message by (ts, seq,
//     id), or to none; last_activity is kept, so the chat keeps its place;
//   - the unread count drops by the deleted messages that were unread (the
//     newest unread_count incoming messages, notices and unsupported
//     messages excluded — the ones that ever count as unread);
//   - their image_index rows go (unless another chat still stores a
//     message with the same ID), and cached image files no index row
//     references any more are removed after the commit.
//
// Unknown IDs are ignored; empty or blank input deletes nothing. Any
// number of IDs is accepted (bound in chunks of 500); the database changes
// happen in one transaction.
func (s *Store) DeleteMessagesFull(chatJID string, ids []string) (DeleteResult, error) {
	return s.deleteMessagesFull(chatJID, ids, false)
}

// DeleteMessagesForMe also records the remote deletes in the same transaction.
func (s *Store) DeleteMessagesForMe(chatJID string, ids []string) (DeleteResult, error) {
	return s.deleteMessagesFull(chatJID, ids, true)
}

func (s *Store) deleteMessagesFull(chatJID string, ids []string, sync bool) (DeleteResult, error) {
	if chatJID == "" {
		return DeleteResult{}, errors.New("store: empty chat JID")
	}
	uniq := make([]string, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if id != "" && !seen[id] {
			seen[id] = true
			uniq = append(uniq, id)
		}
	}
	if len(uniq) == 0 {
		return DeleteResult{}, nil
	}
	var res DeleteResult
	var images []string // image files that may have lost their last reference
	err := s.write(func(tx *sql.Tx) error {
		res, images = DeleteResult{}, nil
		unread, err := unreadSet(tx, chatJID)
		if err != nil {
			return err
		}
		media, err := mediaOf(tx, chatJID, uniq)
		if err != nil {
			return err
		}
		gone := map[string]bool{}
		if err := inChunks(uniq, func(args []any, marks string) error {
			if sync {
				for _, id := range args {
					_, err := tx.Exec(`INSERT OR IGNORE INTO pending_delete_for_me (chat_jid, message_id, sender_jid, from_me, ts)
						SELECT chat_jid, id, sender_jid, from_me, ts FROM messages WHERE chat_jid = ? AND id = ?`, chatJID, id)
					if err != nil {
						return err
					}
				}
			}
			return deleteChunk(tx, chatJID, args, marks, gone)
		}); err != nil {
			return err
		}
		for _, id := range uniq {
			if gone[id] {
				res.Removed = append(res.Removed, id)
				if unread[id] {
					res.UnreadDropped++
				}
			}
		}
		if len(res.Removed) == 0 {
			return nil
		}
		if res.Media, err = sharedMedia(tx, media, gone); err != nil {
			return err
		}
		if images, err = dropImages(tx, res.Removed); err != nil {
			return err
		}
		if res.UnreadDropped > 0 {
			if _, err := tx.Exec(`UPDATE chats SET unread_count = MAX(0, unread_count - ?) WHERE jid = ?`,
				res.UnreadDropped, chatJID); err != nil {
				return err
			}
		}
		return repointPreview(tx, chatJID, gone)
	})
	if err != nil {
		return DeleteResult{}, err
	}
	s.removeUnreferencedImages(images)
	// Truncate the WAL so the deleted rows do not remain recoverable in
	// data.db-wal (secure_delete only zeroes pages as they are reused).
	s.checkpointWAL()
	return res, nil
}

// unreadSet returns the IDs of chatJID's unread messages: its newest
// unread_count incoming messages that can count as unread.
func unreadSet(tx *sql.Tx, chatJID string) (map[string]bool, error) {
	var n int
	err := tx.QueryRow(`SELECT COALESCE(unread_count, 0) FROM chats WHERE jid = ?`, chatJID).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && n <= 0) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(`SELECT id FROM messages WHERE chat_jid = ? AND from_me = 0 AND kind NOT IN (?, ?, ?, ?)
		ORDER BY ts DESC, COALESCE(seq, 0) DESC, id DESC LIMIT ?`,
		chatJID, int(model.KindUnsupported), int(model.KindPinNotice), int(model.KindGroupNotice), int(model.KindCall), n)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		out[id] = true
	}
	return out, errors.Join(rows.Err(), rows.Close())
}

// mediaOf reads the media rows of ids in chatJID (before they cascade).
func mediaOf(tx *sql.Tx, chatJID string, ids []string) ([]DeletedMedia, error) {
	var out []DeletedMedia
	err := inChunks(ids, func(args []any, marks string) error {
		rows, err := tx.Query(`SELECT message_id, COALESCE(mimetype, ''), COALESCE(file_name, ''), file_sha256
			FROM message_media WHERE chat_jid = ? AND message_id IN (`+marks+`)`, append([]any{chatJID}, args...)...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var d DeletedMedia
			if err := rows.Scan(&d.MessageID, &d.Mimetype, &d.FileName, &d.FileSHA256); err != nil {
				rows.Close()
				return err
			}
			out = append(out, d)
		}
		return errors.Join(rows.Err(), rows.Close())
	})
	return out, err
}

// sharedMedia keeps the media of deleted messages (gone) and marks those
// whose file hash another stored message still uses.
func sharedMedia(tx *sql.Tx, media []DeletedMedia, gone map[string]bool) ([]DeletedMedia, error) {
	var out []DeletedMedia
	for _, d := range media {
		if !gone[d.MessageID] {
			continue
		}
		if len(d.FileSHA256) > 0 {
			var one int
			err := tx.QueryRow(`SELECT 1 FROM message_media WHERE file_sha256 = ? LIMIT 1`, d.FileSHA256).Scan(&one)
			switch {
			case err == nil:
				d.Shared = true
			case !errors.Is(err, sql.ErrNoRows):
				return nil, err
			}
		}
		out = append(out, d)
	}
	return out, nil
}

// dropImages deletes the image_index rows of the removed message IDs that
// no other chat's message still uses, and returns the file names those
// rows referenced (candidates for removal).
func dropImages(tx *sql.Tx, removed []string) ([]string, error) {
	var names []string
	err := inChunks(removed, func(args []any, marks string) error {
		rows, err := tx.Query(`DELETE FROM image_index WHERE message_id IN (`+marks+`)
			AND NOT EXISTS (SELECT 1 FROM messages m WHERE m.id = image_index.message_id)
			RETURNING sha256, COALESCE(mime, '')`, args...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var sum, mime string
			if err := rows.Scan(&sum, &mime); err != nil {
				rows.Close()
				return err
			}
			if safeName(sum) == nil {
				names = append(names, sum+mimeExt(mime))
			}
		}
		return errors.Join(rows.Err(), rows.Close())
	})
	return names, err
}

// removeUnreferencedImages deletes the cached image files among names that
// no image_index row references any more. Failures are logged (the files
// are then left for eviction).
func (s *Store) removeUnreferencedImages(names []string) {
	if len(names) == 0 {
		return
	}
	dir, err := s.cacheSubdir("images")
	if err != nil {
		return
	}
	s.fileMu.Lock()
	defer s.fileMu.Unlock()
	refs, _, err := s.imageRefs()
	if err != nil {
		log.Printf("store: image cache clean-up: %v", err)
		return
	}
	for _, name := range names {
		if refs[name] > 0 {
			continue
		}
		if err := os.Remove(filepath.Join(dir, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			log.Printf("store: image cache clean-up: %v", err)
		}
	}
}

// deleteChunk deletes one chunk of message IDs and records the deleted
// ones in gone.
func deleteChunk(tx *sql.Tx, chatJID string, args []any, marks string, gone map[string]bool) error {
	// Deleted for me: the star goes too (WhatsApp unstars it).
	if _, err := tx.Exec(`DELETE FROM starred_messages WHERE chat_jid = ? AND message_id IN (`+marks+`)`,
		append([]any{chatJID}, args...)...); err != nil {
		return fmt.Errorf("store: delete stars: %w", err)
	}
	rows, err := tx.Query(`DELETE FROM messages WHERE chat_jid = ? AND id IN (`+marks+`) RETURNING id`,
		append([]any{chatJID}, args...)...)
	if err != nil {
		return fmt.Errorf("store: delete messages: %w", err)
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		gone[id] = true
	}
	return errors.Join(rows.Err(), rows.Close())
}

// repointPreview moves chatJID's preview to its newest remaining message
// when the current preview was deleted (gone).
func repointPreview(tx *sql.Tx, chatJID string, gone map[string]bool) error {
	var last sql.NullString
	err := tx.QueryRow(`SELECT last_message_id FROM chats WHERE jid = ?`, chatJID).Scan(&last)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && (!last.Valid || !gone[last.String])) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = tx.Exec(`UPDATE chats SET last_message_id = (SELECT id FROM messages WHERE chat_jid = ?1 AND kind <> ?2
		ORDER BY ts DESC, COALESCE(seq, 0) DESC, id DESC LIMIT 1) WHERE jid = ?1`, chatJID, int(model.KindGroupNotice))
	return err
}

// SaveMessageIfAbsent stores m (with its entities) only when no message
// with its chat and ID is stored, in one transaction, and reports whether
// it inserted it with its new arrival sequence. Used for system rows that
// must be written exactly once (pin notices). Validation as SaveMessage.
func (s *Store) SaveMessageIfAbsent(m model.Message) (seq int64, inserted bool, err error) {
	if err := validKey(m.ChatID, m.ID); err != nil {
		return 0, false, err
	}
	if err := checkEntities(m.Text, m.Entities); err != nil {
		return 0, false, err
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
	err = s.write(func(tx *sql.Tx) error {
		err := tx.QueryRow(`INSERT INTO messages
			(chat_jid, id, sender_jid, ts, from_me, kind, text, reply_to_id, reply_to_sender,
			 edited, forwarded, deleted, status, reply_to_kind, reply_to_text, seq, view_once, reply_selection)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?, ?, `+nextMessageSeq+`, ?, NULLIF(?, ''))
			ON CONFLICT (chat_jid, id) DO NOTHING RETURNING seq`,
			m.ChatID, m.ID, m.SenderID, m.At.Unix(), boolInt(m.FromMe), int(m.Kind), m.Text, replyID, replySender,
			boolInt(m.Edited), forwardedValue(m), int(m.Status), replyKind, replyText, boolInt(m.ViewOnce), m.ReplySelection).Scan(&seq)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		inserted = true
		return replaceEntities(tx, m.ChatID, m.ID, m.Text, m.Entities)
	})
	if err != nil {
		return 0, false, err
	}
	return seq, inserted, nil
}
