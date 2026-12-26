package backend

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"os"
	"strings"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	mtypes "github.com/lugvitc/whats4linux/internal/types"
	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/types/events"
)

var _ model.StickerLibrary = (*Backend)(nil)

// Synced stickers can exist without any corresponding chat message.
type stickerMetadata interface {
	GetIsLottie() bool
	GetMimetype() string
	GetDirectPath() string
	GetFileEncSHA256() []byte
	GetMediaKey() []byte
	GetFileLength() uint64
}

func stickerReference(sha []byte, m stickerMetadata) store.Media {
	row := store.Media{FileSHA256: sha}
	if m.GetDirectPath() != "" && len(m.GetFileEncSHA256()) == sha256.Size && len(m.GetMediaKey()) == 32 && m.GetFileLength() <= maxAnimStickerBytes {
		row.DirectPath = m.GetDirectPath()
		row.MediaKey = m.GetMediaKey()
		row.FileEncSHA256 = m.GetFileEncSHA256()
		row.FileLength = int64(m.GetFileLength())
	}
	return row
}

func webpSticker(m stickerMetadata) bool {
	return !m.GetIsLottie() && (m.GetMimetype() == "" || mimeBase(m.GetMimetype()) == "image/webp")
}

func stickerTime(t int64) int64 {
	if t > 1e12 {
		return t / 1000
	}
	return max(0, t)
}

func (b *Backend) importStickers(data *waHistorySync.HistorySync) {
	var changes []store.StickerUpdate
	add := func(m *waHistorySync.StickerMetadata, favorite bool) {
		if !webpSticker(m) || len(m.GetFileSHA256()) != sha256.Size {
			return
		}
		u := store.StickerUpdate{Media: stickerReference(m.GetFileSHA256(), m), LastSent: stickerTime(m.GetLastStickerSentTS())}
		if favorite {
			u.Favorite = &favorite
		} else if u.LastSent == 0 {
			// Untimed entries still belong in Recent, after dated ones.
			u.LastSent = 1
		}
		changes = append(changes, u)
	}
	for _, m := range data.GetRecentStickers() {
		add(m, false)
	}
	for _, m := range data.GetFavoriteStickers() {
		add(m, true)
	}
	if len(changes) > 0 {
		if err := b.st().UpdateStickers(changes); err != nil {
			b.log.Warnf("import stickers: %v", err)
		}
	}
}

func stickerIndexHash(s string) []byte {
	if len(s) == 64 {
		if sha, err := hex.DecodeString(s); err == nil {
			return sha
		}
	}
	if len(s) != 43 && len(s) != 44 {
		return nil
	}
	for _, encoding := range []*base64.Encoding{base64.RawStdEncoding, base64.RawURLEncoding} {
		if sha, err := encoding.DecodeString(strings.TrimSuffix(s, "=")); err == nil && len(sha) == sha256.Size {
			return sha
		}
	}
	return nil
}

func (b *Backend) stickerAction(ev *events.AppState) {
	if len(ev.Index) < 2 || ev.SyncActionValue == nil {
		return
	}
	var change store.StickerUpdate
	switch ev.Index[0] {
	case appstate.IndexFavoriteSticker:
		m := ev.GetStickerAction()
		if m == nil || !webpSticker(m) {
			return
		}
		sha := stickerIndexHash(ev.Index[1])
		if sha == nil {
			sha = stickerIndexHash(m.GetImageHash())
		}
		if sha == nil {
			return
		}
		change.Media = stickerReference(sha, m)
		fav := m.IsFavorite == nil || m.GetIsFavorite()
		change.Favorite = &fav
	case appstate.IndexRemoveRecentSticker:
		sha := stickerIndexHash(ev.Index[1])
		if sha == nil {
			return
		}
		change.Media.FileSHA256 = sha
		change.RemovedAt = stickerTime(ev.GetRemoveRecentStickerAction().GetLastStickerSentTS())
		if change.RemovedAt == 0 {
			change.RemovedAt = stickerTime(ev.GetTimestamp())
		}
	default:
		return
	}
	if err := b.st().UpdateStickers([]store.StickerUpdate{change}); err != nil {
		b.log.Warnf("update sticker: %v", err)
	}
}

func (b *Backend) Stickers(ctx context.Context) ([]model.Sticker, error) {
	ctx, done, err := b.op(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	return b.st().Stickers(ctx)
}

func (b *Backend) SetStickerFavorite(ctx context.Context, id string, favorite bool) error {
	ctx, done, err := b.op(ctx)
	if err != nil {
		return err
	}
	defer done()
	sha, err := hex.DecodeString(id)
	if err != nil || len(sha) != sha256.Size {
		return model.ErrInvalid
	}
	src, err := b.st().StickerSources(ctx, sha)
	if err != nil {
		return err
	}
	if len(src) == 0 {
		return model.ErrNotFound
	}
	return b.st().SetStickerFavorite(sha, favorite, src[0].Media)
}

// StickerPath resolves one visible tile. Prefer an existing upload or
// image cache entry. Older chat references can expire even when the
// phone has supplied a fresh download reference for the same sticker.
func (b *Backend) StickerPath(ctx context.Context, id string) (string, error) {
	ctx, done, err := b.op(ctx)
	if err != nil {
		return "", err
	}
	defer done()
	sha, err := hex.DecodeString(id)
	if err != nil || len(sha) != sha256.Size {
		return "", model.ErrInvalid
	}
	sources, err := b.st().StickerSources(ctx, sha)
	if err != nil {
		return "", err
	}
	if len(sources) == 0 {
		return "", model.ErrNotFound
	}
	path, ok := b.mediaCachePath(sha, "image/webp", "")
	if !ok {
		return "", model.ErrInvalid
	}
	if verifiedCacheFile(path, sha) {
		touchFile(path, b.now())
		return checkedSticker(ctx, path)
	}
	for _, src := range sources {
		if src.MessageID != "" {
			if img, err := b.st().Image(src.MessageID); err == nil && verifiedCacheFile(img.Path, sha) {
				return checkedSticker(ctx, img.Path)
			}
		}
	}
	ms := b.mediaFor()
	select {
	case ms.sem <- struct{}{}:
		defer func() { <-ms.sem }()
	case <-ctx.Done():
		return "", ctx.Err()
	}
	client, err := b.loggedIn()
	if err != nil {
		return "", err
	}
	if err = os.MkdirAll(b.paths.media, 0700); err != nil {
		return "", err
	}
	var tried string
	for _, src := range sources {
		m := src.Media
		m.FileSHA256 = sha
		if m.DirectPath == "" || m.DirectPath == tried || m.FileLength > maxAnimStickerBytes || !m.Plain() && (len(m.MediaKey) != 32 || len(m.FileEncSHA256) != 32) {
			continue
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}
		// Remember expired references for this session, without blocking a
		// new download URL for the same sticker after a later sync.
		key := mediaKey{messageID: messageKeyHash(id, m.DirectPath)}
		ms.mu.Lock()
		expired := ms.expired[key]
		ms.mu.Unlock()
		if expired {
			continue
		}
		m.Type, m.Mimetype = int(mtypes.MediaTypeSticker), "image/webp"
		err = b.cacheSticker(ctx, client, m, path)
		if err == nil {
			b.maybeEvictMedia()
			return checkedSticker(ctx, path)
		}
		if classifyDownloadErr(err) != model.MediaExpired {
			return "", err
		}
		ms.mu.Lock()
		ms.expired[key] = true
		ms.mu.Unlock()
		// At most two distinct downloads per tile.
		if tried != "" {
			break
		}
		tried = m.DirectPath
	}
	return "", model.ErrExpired
}

// A historic sticker can exceed the current WebP upload limits. Avoid
// offering a send button for a file that the uploader would reject.
func checkedSticker(ctx context.Context, path string) (string, error) {
	if info, err := os.Lstat(path); err != nil || info.Size() > maxAnimStickerBytes {
		return "", model.ErrInvalid
	}
	p, err := prepareUploadContext(ctx, model.Attachment{Kind: model.KindSticker, Path: path, Mime: "image/webp"})
	if err != nil {
		return "", err
	}
	p.close()
	return path, nil
}

func (b *Backend) cacheSticker(ctx context.Context, client waClient, m store.Media, dest string) error {
	f, err := os.CreateTemp(b.paths.media, ".part-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	// The ciphertext is padded and authenticated before it is decrypted
	// in place. Verify the plaintext against the requested content ID.
	err = b.downloadInto(ctx, client, m, "", &progressFile{f: f, limit: maxAnimStickerBytes + 64})
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !verifiedCacheFile(f.Name(), m.FileSHA256) {
		return model.ErrInvalid
	}
	return os.Rename(f.Name(), dest)
}
