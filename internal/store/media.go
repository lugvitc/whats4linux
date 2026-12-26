package store

import (
	"database/sql"
	"errors"
	"fmt"

	"github.com/lugvitc/whats4linux/internal/model"
)

// Media is the downloadable attachment of a message (message_media row).
// Type is the backend's media type code, stored verbatim. Thumbnail is the
// small preview JPEG shipped with the message (or cached later), never
// base64.
type Media struct {
	AlbumID       string
	Type          int
	URL           string
	Mimetype      string
	DirectPath    string
	MediaKey      []byte
	FileSHA256    []byte
	FileEncSHA256 []byte
	Width, Height int
	FileName      string
	GifPlayback   bool
	Thumbnail     []byte
	FileLength    int64 // bytes; 0 = unknown (file_length)
	Seconds       int   // audio/video duration; 0 = unknown (seconds)
	PTT           bool  // voice note (ptt)
	PTV           bool  // video note, a round video message (ptv)
	// MediaKeyTimestamp is when the media key was made (Unix seconds; 0 =
	// unknown): media older than the CDN keeps is re-uploaded to forward.
	MediaKeyTimestamp int64
}

// Plain reports media that is not encrypted: channel posts have neither a
// key nor the hash of an encrypted file. The file's own hash is needed to
// check what the server sends.
func (m Media) Plain() bool {
	return len(m.MediaKey) == 0 && len(m.FileEncSHA256) == 0 && len(m.FileSHA256) > 0
}

// CanDownload reports whether m has all that a download needs
// (mediaSummaryCols has the same rule).
func (m Media) CanDownload() bool {
	return m.DirectPath != "" && (len(m.MediaKey) > 0 || m.Plain())
}

// SaveMedia inserts or replaces the media row of message (chatJID, id). A nil
// Thumbnail keeps the one already stored. ErrMessageNotFound if the message
// is not stored.
func (s *Store) SaveMedia(chatJID, id string, m Media) error {
	if err := validKey(chatJID, id); err != nil {
		return err
	}
	return s.write(func(tx *sql.Tx) error {
		if err := requireMessage(tx, chatJID, id); err != nil {
			return err
		}
		return saveMediaTx(tx, chatJID, id, m)
	})
}

func saveMediaTx(tx *sql.Tx, chatJID, id string, m Media) error {
	_, err := tx.Exec(`INSERT INTO message_media (chat_jid, message_id, type, url, mimetype,
			direct_path, media_key, file_sha256, file_enc_sha256, width, height, file_name,
			gif_playback, thumbnail, file_length, seconds, ptt, media_key_timestamp, ptv, album_id)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (chat_jid, message_id) DO UPDATE SET
			  type = excluded.type, url = excluded.url, mimetype = excluded.mimetype,
			  direct_path = excluded.direct_path, media_key = excluded.media_key,
			  file_sha256 = excluded.file_sha256, file_enc_sha256 = excluded.file_enc_sha256,
			  width = excluded.width, height = excluded.height, file_name = excluded.file_name,
			  gif_playback = excluded.gif_playback, file_length = excluded.file_length,
			  seconds = excluded.seconds, ptt = excluded.ptt, ptv = excluded.ptv,
			  media_key_timestamp = excluded.media_key_timestamp,
			  album_id = COALESCE(excluded.album_id, message_media.album_id),
			  thumbnail = COALESCE(excluded.thumbnail, message_media.thumbnail)`,
		chatJID, id, m.Type, nullString(m.URL), nullString(m.Mimetype), nullString(m.DirectPath),
		nullBytes(m.MediaKey), nullBytes(m.FileSHA256), nullBytes(m.FileEncSHA256),
		m.Width, m.Height, nullString(m.FileName), boolInt(m.GifPlayback), nullBytes(m.Thumbnail),
		nullPositive(m.FileLength), nullPositive(int64(m.Seconds)), boolInt(m.PTT), nullPositive(m.MediaKeyTimestamp), boolInt(m.PTV), nullString(m.AlbumID))
	return err
}

// Media returns the media row of message (chatJID, id), or ErrNotFound.
func (s *Store) Media(chatJID, id string) (Media, error) {
	var m Media
	var gif, ptt, ptv int
	err := s.db.QueryRow(`SELECT type, COALESCE(url, ''), COALESCE(mimetype, ''),
		COALESCE(direct_path, ''), media_key, file_sha256, file_enc_sha256,
		COALESCE(width, 0), COALESCE(height, 0), COALESCE(file_name, ''),
		COALESCE(gif_playback, 0), thumbnail, COALESCE(file_length, 0), COALESCE(seconds, 0),
		COALESCE(ptt, 0), COALESCE(media_key_timestamp, 0), ptv, COALESCE(album_id, '')
		FROM message_media WHERE chat_jid = ? AND message_id = ?`, chatJID, id).
		Scan(&m.Type, &m.URL, &m.Mimetype, &m.DirectPath, &m.MediaKey, &m.FileSHA256,
			&m.FileEncSHA256, &m.Width, &m.Height, &m.FileName, &gif, &m.Thumbnail,
			&m.FileLength, &m.Seconds, &ptt, &m.MediaKeyTimestamp, &ptv, &m.AlbumID)
	if errors.Is(err, sql.ErrNoRows) {
		return Media{}, ErrNotFound
	}
	if err != nil {
		return Media{}, err
	}
	m.GifPlayback, m.PTT, m.PTV = gif != 0, ptt != 0, ptv != 0
	return m, nil
}

// MessageWithMedia returns a message and its media (nil for messages without
// a media row). ErrNotFound if the message is missing.
func (s *Store) MessageWithMedia(chatJID, id string) (model.Message, *Media, error) {
	msg, err := s.Message(chatJID, id)
	if err != nil {
		return model.Message{}, nil, err
	}
	m, err := s.Media(chatJID, id)
	if errors.Is(err, ErrNotFound) {
		return msg, nil, nil
	}
	if err != nil {
		return model.Message{}, nil, err
	}
	return msg, &m, nil
}

// Thumbnail returns the stored preview bytes of a message's media (nil when
// none is stored), or ErrNotFound when the message has no media row.
func (s *Store) Thumbnail(chatJID, id string) ([]byte, error) {
	var thumb []byte
	err := s.db.QueryRow(`SELECT thumbnail FROM message_media WHERE chat_jid = ? AND message_id = ?`,
		chatJID, id).Scan(&thumb)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return thumb, err
}

// CacheThumbnail stores preview bytes on a message's media row (nil clears
// it). ErrMessageNotFound if the message is missing, ErrNotFound if it has
// no media row.
func (s *Store) CacheThumbnail(chatJID, id string, data []byte) error {
	if err := validKey(chatJID, id); err != nil {
		return err
	}
	return s.write(func(tx *sql.Tx) error {
		if err := requireMessage(tx, chatJID, id); err != nil {
			return err
		}
		res, err := tx.Exec(`UPDATE message_media SET thumbnail = ? WHERE chat_jid = ? AND message_id = ?`,
			nullBytes(data), chatJID, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return fmt.Errorf("store: media of %s/%s: %w", chatJID, id, ErrNotFound)
		}
		return nil
	})
}

// nullPositive stores values <= 0 (unknown) as NULL.
func nullPositive(v int64) any {
	if v <= 0 {
		return nil
	}
	return v
}
