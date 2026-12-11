package store

import (
	"database/sql"
	"errors"
	"fmt"
)

// LinkPreview is the preview card of a URL in a text message. Thumbnail is
// the poster bytes (embedded or downloaded later); DirectPath and the keys
// let the backend download the poster when only a reference was shipped.
type LinkPreview struct {
	URL, Title, Description string
	Thumbnail               []byte
	DirectPath              string
	MediaKey                []byte
	FileSHA256              []byte
	FileEncSHA256           []byte
}

// SaveLinkPreview inserts or replaces the preview of message (chatJID, id).
// A nil Thumbnail keeps a poster already stored. ErrMessageNotFound if the
// message is not stored.
func (s *Store) SaveLinkPreview(chatJID, id string, lp LinkPreview) error {
	if err := validKey(chatJID, id); err != nil {
		return err
	}
	return s.write(func(tx *sql.Tx) error {
		if err := requireMessage(tx, chatJID, id); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO link_previews (chat_jid, message_id, url, title, description,
			thumbnail, direct_path, media_key, file_sha256, file_enc_sha256)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT (chat_jid, message_id) DO UPDATE SET
			url = excluded.url, title = excluded.title, description = excluded.description,
			thumbnail = COALESCE(excluded.thumbnail, link_previews.thumbnail),
			direct_path = excluded.direct_path, media_key = excluded.media_key,
			file_sha256 = excluded.file_sha256, file_enc_sha256 = excluded.file_enc_sha256`,
			chatJID, id, nullString(lp.URL), nullString(lp.Title), nullString(lp.Description),
			nullBytes(lp.Thumbnail), nullString(lp.DirectPath), nullBytes(lp.MediaKey),
			nullBytes(lp.FileSHA256), nullBytes(lp.FileEncSHA256))
		return err
	})
}

// LinkPreview returns the preview of message (chatJID, id), or ErrNotFound.
func (s *Store) LinkPreview(chatJID, id string) (LinkPreview, error) {
	var lp LinkPreview
	err := s.db.QueryRow(`SELECT COALESCE(url, ''), COALESCE(title, ''), COALESCE(description, ''),
		thumbnail, COALESCE(direct_path, ''), media_key, file_sha256, file_enc_sha256
		FROM link_previews WHERE chat_jid = ? AND message_id = ?`, chatJID, id).
		Scan(&lp.URL, &lp.Title, &lp.Description, &lp.Thumbnail, &lp.DirectPath,
			&lp.MediaKey, &lp.FileSHA256, &lp.FileEncSHA256)
	if errors.Is(err, sql.ErrNoRows) {
		return LinkPreview{}, ErrNotFound
	}
	if err != nil {
		return LinkPreview{}, err
	}
	return lp, nil
}

// CacheLinkPreviewThumbnail stores a downloaded poster so it is fetched only
// once. ErrMessageNotFound if the message is missing, ErrNotFound if it has
// no preview.
func (s *Store) CacheLinkPreviewThumbnail(chatJID, id string, data []byte) error {
	if err := validKey(chatJID, id); err != nil {
		return err
	}
	return s.write(func(tx *sql.Tx) error {
		if err := requireMessage(tx, chatJID, id); err != nil {
			return err
		}
		res, err := tx.Exec(`UPDATE link_previews SET thumbnail = ? WHERE chat_jid = ? AND message_id = ?`,
			nullBytes(data), chatJID, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return fmt.Errorf("store: link preview of %s/%s: %w", chatJID, id, ErrNotFound)
		}
		return nil
	})
}
