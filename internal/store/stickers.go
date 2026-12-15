package store

import (
	"context"
	"database/sql"

	"github.com/lugvitc/whats4linux/internal/model"
)

// StickerUpdate is one history or app-state change. Nil favorite leaves
// the current value alone. The same hash can appear in both sync lists.
type StickerUpdate struct {
	Media               Media
	Favorite            *bool
	LastSent, RemovedAt int64
}

func (s *Store) UpdateStickers(updates []StickerUpdate) error {
	if len(updates) == 0 {
		return nil
	}
	return s.write(func(tx *sql.Tx) error {
		for _, u := range updates {
			m := u.Media
			_, err := tx.Exec(`INSERT INTO sticker_library(sha,direct_path,media_key,enc_sha,file_length,favorite,sent_at,removed_at)
				VALUES(?,?,?,?,?,COALESCE(?,0),?,?)
				ON CONFLICT(sha) DO UPDATE SET
				 direct_path=COALESCE(excluded.direct_path,direct_path),
				 media_key=COALESCE(excluded.media_key,media_key),
				 enc_sha=COALESCE(excluded.enc_sha,enc_sha),
				 file_length=COALESCE(excluded.file_length,file_length),
				 favorite=COALESCE(?,favorite),sent_at=max(sent_at,excluded.sent_at),
				 removed_at=max(removed_at,excluded.removed_at)`,
				m.FileSHA256, nullString(m.DirectPath), nullBytes(m.MediaKey), nullBytes(m.FileEncSHA256), nullPositive(m.FileLength), u.Favorite, u.LastSent, u.RemovedAt, u.Favorite)
			if err != nil {
				return err
			}
		}
		return nil
	})
}

// The newest copy supplies the sort order. The most recent successful
// outgoing copy determines recency even if someone sent it back later.
const stickerMessages = ` FROM message_media d JOIN messages m ON m.chat_jid=d.chat_jid AND m.id=d.message_id
 LEFT JOIN image_index i ON i.message_id=m.id
 WHERE d.type=5 AND m.kind=? AND m.deleted=0 AND m.view_once=0 AND m.status!=?
 AND length(d.file_sha256)=32 AND d.mimetype='image/webp'`

func (s *Store) Stickers(ctx context.Context) ([]model.Sticker, error) {
	rows, err := s.db.QueryContext(ctx, `WITH usage AS (
	 SELECT d.file_sha256 AS sha,max(m.ts) AS seen,max(CASE WHEN m.from_me=1 AND m.status!=? THEN m.ts ELSE 0 END) AS sent,
	 max(i.message_id IS NOT NULL) AS cached`+stickerMessages+` GROUP BY d.file_sha256
	), library AS (
	 SELECT sha FROM usage UNION SELECT sha FROM sticker_library
	)
	SELECT lower(hex(l.sha)),coalesce(s.local_favorite,s.favorite,0) AS fav,
	 CASE WHEN max(coalesce(u.sent,0),coalesce(s.sent_at,0))>coalesce(s.removed_at,0)
	 THEN max(coalesce(u.sent,0),coalesce(s.sent_at,0)) ELSE 0 END AS recent
	FROM library l LEFT JOIN usage u USING(sha) LEFT JOIN sticker_library s USING(sha)
	WHERE u.sha IS NOT NULL OR (s.direct_path IS NOT NULL AND (fav OR recent>0 OR s.favorite))
	ORDER BY fav DESC,coalesce(u.cached,0) DESC,recent DESC,u.seen DESC,l.sha`, model.StatusPending, model.KindSticker, model.StatusFailed)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var stickers []model.Sticker
	for rows.Next() {
		var st model.Sticker
		if err := rows.Scan(&st.ID, &st.Favorite, &st.LastSent); err != nil {
			return nil, err
		}
		stickers = append(stickers, st)
	}
	return stickers, rows.Err()
}

// StickerSource holds a synced reference or a copy found in a chat.
type StickerSource struct {
	MessageID string
	Media     Media
}

func (s *Store) StickerSources(ctx context.Context, sha []byte) ([]StickerSource, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT m.id,d.direct_path,d.media_key,d.file_enc_sha256,d.file_length`+stickerMessages+`
	 AND d.file_sha256=? ORDER BY (i.message_id IS NOT NULL) DESC,m.ts DESC,m.seq DESC LIMIT 8`, model.KindSticker, model.StatusFailed, sha)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StickerSource
	for rows.Next() {
		var src StickerSource
		var dp sql.NullString
		var length sql.NullInt64
		if err := rows.Scan(&src.MessageID, &dp, &src.Media.MediaKey, &src.Media.FileEncSHA256, &length); err != nil {
			return nil, err
		}
		src.Media.DirectPath, src.Media.FileLength = dp.String, length.Int64
		out = append(out, src)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var synced StickerSource
	m := &synced.Media
	err = s.db.QueryRowContext(ctx, `SELECT direct_path,media_key,enc_sha,coalesce(file_length,0) FROM sticker_library WHERE sha=? AND direct_path IS NOT NULL`, sha).Scan(&m.DirectPath, &m.MediaKey, &m.FileEncSHA256, &m.FileLength)
	if err == nil {
		out = append([]StickerSource{synced}, out...)
	} else if err != sql.ErrNoRows {
		return nil, err
	}
	return out, nil
}

func (s *Store) SetStickerFavorite(sha []byte, favorite bool, m Media) error {
	return s.write(func(tx *sql.Tx) error {
		// Keep a favorite usable if its original chat message is removed.
		if !favorite {
			m = Media{}
		}
		_, err := tx.Exec(`INSERT INTO sticker_library(sha,local_favorite,direct_path,media_key,enc_sha,file_length)
			VALUES(?,?,?,?,?,?) ON CONFLICT(sha) DO UPDATE SET local_favorite=excluded.local_favorite,
			direct_path=coalesce(excluded.direct_path,direct_path),media_key=coalesce(excluded.media_key,media_key),
			enc_sha=coalesce(excluded.enc_sha,enc_sha),file_length=coalesce(excluded.file_length,file_length)`,
			sha, favorite, nullString(m.DirectPath), nullBytes(m.MediaKey), nullBytes(m.FileEncSHA256), nullPositive(m.FileLength))
		return err
	})
}
