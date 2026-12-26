package store

import "database/sql"

// MediaSummary is a message_media row without blobs, for enriching pages of
// messages: everything the UI needs to lay out a media bubble before the
// file is downloaded.
type MediaSummary struct {
	AlbumID       string
	Type          int    // backend media type code (mtypes.MediaType)
	Mimetype      string // "" = unknown
	Width, Height int    // pixels; 0 = unknown
	FileName      string // documents
	GifPlayback   bool
	FileSHA256    []byte // plaintext SHA-256 (names the cached file); nil = unknown
	HasThumb      bool   // a preview blob is stored (not the "unavailable" marker)
	CanDownload   bool   // see Media.CanDownload
	FileLength    int64  // bytes; 0 = unknown (file_length)
	Seconds       int    // audio/video duration; 0 = unknown (seconds)
	PTT           bool   // voice note (ptt)
	PTV           bool   // video note (ptv)
}

// mediaSummaryCols selects a MediaSummary. The thumbnail is only measured
// (length and the one-byte "unavailable" marker), never read.
const mediaSummaryCols = `message_id, type, COALESCE(mimetype, ''), COALESCE(width, 0),
	COALESCE(height, 0), COALESCE(file_name, ''), COALESCE(gif_playback, 0), file_sha256,
	CASE WHEN thumbnail IS NULL OR length(thumbnail) = 0 THEN 0
	     WHEN length(thumbnail) = 1 AND thumbnail = X'00' THEN 0 ELSE 1 END,
	CASE WHEN COALESCE(direct_path, '') != '' AND (length(COALESCE(media_key, X'')) > 0
	       OR (length(COALESCE(file_enc_sha256, X'')) = 0 AND length(COALESCE(file_sha256, X'')) > 0))
	     THEN 1 ELSE 0 END,
	COALESCE(file_length, 0), COALESCE(seconds, 0), COALESCE(ptt, 0), ptv, COALESCE(album_id, '')`

// MediaSummaries returns the media summaries of the listed messages of one
// chat, keyed by message ID; IDs without a media row (or of another chat)
// are absent. It runs one query per 500 IDs and never reads a thumbnail
// blob. Disk I/O; never call it on the GTK main thread.
func (s *Store) MediaSummaries(chatJID string, ids []string) (map[string]MediaSummary, error) {
	out := make(map[string]MediaSummary)
	if chatJID == "" || len(ids) == 0 {
		return out, nil
	}
	err := inChunks(ids, func(args []any, marks string) error {
		rows, err := s.db.Query(`SELECT `+mediaSummaryCols+` FROM message_media
			WHERE chat_jid = ? AND message_id IN (`+marks+`)`, append([]any{chatJID}, args...)...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			id, ms, err := scanMediaSummary(rows)
			if err != nil {
				return err
			}
			out[id] = ms
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func scanMediaSummary(rows *sql.Rows) (string, MediaSummary, error) {
	var (
		id                        string
		ms                        MediaSummary
		gif, thumb, can, ptt, ptv int
	)
	err := rows.Scan(&id, &ms.Type, &ms.Mimetype, &ms.Width, &ms.Height, &ms.FileName, &gif,
		&ms.FileSHA256, &thumb, &can, &ms.FileLength, &ms.Seconds, &ptt, &ptv, &ms.AlbumID)
	ms.GifPlayback, ms.HasThumb, ms.CanDownload, ms.PTT = gif != 0, thumb != 0, can != 0, ptt != 0
	ms.PTV = ptv != 0
	if len(ms.FileSHA256) == 0 {
		ms.FileSHA256 = nil
	}
	return id, ms, err
}

// Summary is the MediaSummary of a full media row (the same rules as
// MediaSummaries apply to the thumbnail and the download reference).
func (m Media) Summary() MediaSummary {
	sha := m.FileSHA256
	if len(sha) == 0 {
		sha = nil
	}
	return MediaSummary{
		AlbumID: m.AlbumID, Type: m.Type, Mimetype: m.Mimetype, Width: m.Width, Height: m.Height, FileName: m.FileName,
		GifPlayback: m.GifPlayback, FileSHA256: sha,
		HasThumb:    len(m.Thumbnail) > 0 && !(len(m.Thumbnail) == 1 && m.Thumbnail[0] == 0),
		CanDownload: m.CanDownload(),
		FileLength:  max(m.FileLength, 0), Seconds: max(m.Seconds, 0), PTT: m.PTT, PTV: m.PTV,
	}
}
