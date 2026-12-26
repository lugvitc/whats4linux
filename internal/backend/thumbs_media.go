package backend

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/lugvitc/whats4linux/internal/store"
)

// MediaThumbnail returns the thumbnail file of a message's media
// (thumbCachePath). An existing file is returned (its mtime bumped);
// otherwise it is written from the preview stored with the message;
// otherwise, for a cached image or sticker, one is generated
// (generateThumbnail, its size caps apply) and stored with CacheThumbnail —
// the "unavailable" marker when that fails, so it is not retried. "" when
// there is none. model.ErrNotFound for unknown messages or messages without
// media. Disk I/O only (no network); never call it on the GTK main thread.
func (b *Backend) MediaThumbnail(ctx context.Context, chatID, messageID string) (string, error) {
	ctx, done, err := b.op(ctx)
	if err != nil {
		return "", err
	}
	defer done()
	_, row, err := b.mediaRow(chatID, messageID)
	if err != nil {
		return "", err
	}
	path := b.thumbCachePath(chatID, messageID)
	if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
		touchFile(path, b.now())
		b.maybeEvictMedia() // after the touch: the file handed out is spared
		return path, nil
	}
	b.maybeEvictMedia()
	thumb := row.Thumbnail
	if isUnavailableThumbnail(thumb) {
		return "", nil
	}
	if len(thumb) == 0 {
		if thumb = b.generateMediaThumbnail(chatID, messageID, &row); len(thumb) == 0 {
			return "", nil
		}
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := writeFileAtomic(path, thumb); err != nil {
		return "", err
	}
	return path, nil
}

// generateMediaThumbnail makes a preview from a cached image or sticker and
// stores it (or the unavailable marker) on the media row. nil when there is
// nothing to generate from or generation failed.
func (b *Backend) generateMediaThumbnail(chatID, messageID string, row *store.Media) []byte {
	if !isImageMedia(row) {
		return nil
	}
	img, err := b.st().Image(messageID)
	if err != nil || !imageMatches(img, row.FileSHA256) {
		return nil // not downloaded (yet), or another message's image
	}
	var thumb []byte
	if info, err := os.Stat(img.Path); err == nil && info.Size() <= thumbnailMaxSourceBytes {
		if data, err := os.ReadFile(img.Path); err == nil {
			thumb = generateThumbnail(data, img.Mime)
		}
	}
	if len(thumb) == 0 {
		thumb = thumbnailUnavailable
	}
	if err := b.st().CacheThumbnail(chatID, messageID, thumb); err != nil {
		b.log.Warnf("cache thumbnail %s: %v", messageID, err)
	}
	if isUnavailableThumbnail(thumb) {
		return nil
	}
	return thumb
}

// keepPreview keeps the preview made for an upload as the thumbnail of the
// sent message: the one on the wire is tiny, and the bubble would turn
// blurry once the message is sent. Failures are logged only.
func (b *Backend) keepPreview(chatID, id string, preview []byte) {
	if err := writeFileAtomic(b.thumbCachePath(chatID, id), preview); err != nil {
		b.log.Warnf("cache sent preview: %v", err)
	}
	if err := b.st().CacheThumbnail(chatID, id, preview); err != nil {
		b.log.Warnf("store sent preview: %v", err)
	}
}

// writeFileAtomic writes data to path (directory 0700, file 0600) through a
// temp file in the same directory and a rename, which replaces whatever is
// at path (a symlink included) without following it.
func writeFileAtomic(path string, data []byte) (err error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("backend: cache dir: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return fmt.Errorf("backend: cache file: %w", err)
	}
	defer func() {
		if err != nil {
			_ = os.Remove(tmp.Name())
		}
	}()
	_, werr := tmp.Write(data)
	if err = errors.Join(werr, tmp.Close()); err != nil {
		return fmt.Errorf("backend: cache file: %w", err)
	}
	if err = os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("backend: cache file: %w", err)
	}
	return nil
}
