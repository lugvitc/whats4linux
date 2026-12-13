package backend

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
)

// FetchMedia returns the media of a message, downloading it when needed.
// Order: op(ctx) → the stored message and media row (unknown message,
// deleted message or no media row → model.ErrNotFound) → already cached
// (image_index for images and stickers, else the media path is a regular
// file) → its mtime is bumped and MediaReady returned → expired this
// session (or no download reference) → model.ErrExpired → join or start the
// shared download, which publishes EventMediaProgress Downloading 0, then
// the percentage when the size is known, then Ready, Failed, Expired or
// Remote (cancelled). Concurrent calls for one message share one network
// fetch; cancelling ctx leaves it, and the last caller leaving cancels it.
// Network and disk I/O; never call it on the GTK main thread.
func (b *Backend) FetchMedia(ctx context.Context, chatID, messageID string) (model.Media, error) {
	ctx, done, err := b.op(ctx)
	if err != nil {
		return model.Media{}, err
	}
	defer done()
	msg, row, err := b.mediaRow(chatID, messageID)
	if err != nil {
		return model.Media{}, err
	}
	ms := b.mediaFor()
	k := mediaKey{chatID, messageID}
	md, ok := b.cachedMedia(ms, k, row, msg.FileName)
	if ok {
		touchFile(md.LocalPath, b.now())
	}
	// Evict only after the file handed out was touched (eviction spares
	// files touched within mediaRecentGrace).
	b.maybeEvictMedia()
	if ok {
		return md, nil
	}
	ms.mu.Lock()
	expired := ms.expired[k]
	ms.mu.Unlock()
	if expired || !row.Summary().CanDownload {
		return model.Media{}, fmt.Errorf("backend: media of %s: %w", messageID, model.ErrExpired)
	}
	return b.joinDownload(ctx, ms, k, row, msg.FileName, maxMediaBytes)
}

// SaveMediaAs copies the downloaded file (FetchMedia first) to destPath.
// destPath must be absolute, its parent an existing directory, and destPath
// neither a directory nor a symlink (Lstat; never followed). The copy is
// written to a temp file in the same directory, chmod 0644, fsynced and
// renamed over destPath (replacing a regular file the user confirmed).
// model.ErrInvalid for a bad destination. Network and disk I/O; never call
// it on the GTK main thread. The outcome is logged (success at info,
// failure at warn; a cancelled save not at all) naming only the folder's
// last element, never the path (home folder, user name) or the file name.
func (b *Backend) SaveMediaAs(ctx context.Context, chatID, messageID, destPath string) error {
	err := b.saveMediaAs(ctx, chatID, messageID, destPath)
	switch {
	case err == nil:
		b.log.Infof("saved media %s to folder %s", messageID, filepath.Base(filepath.Dir(filepath.Clean(destPath))))
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
	default:
		b.log.Warnf("save media %s: %s", messageID, redactSavePath(err.Error(), destPath))
	}
	return err
}

// redactSavePath removes a save destination from an error text for the
// log: the destination itself (plain or quoted, as given or cleaned)
// becomes "<destination>", and its folder (temp files live there) its last
// element.
func redactSavePath(msg, destPath string) string {
	clean := filepath.Clean(destPath)
	for _, p := range []string{strconv.Quote(destPath), strconv.Quote(clean), destPath, clean} {
		if len(p) > 1 {
			msg = strings.ReplaceAll(msg, p, "<destination>")
		}
	}
	if dir := filepath.Dir(clean); len(dir) > 1 {
		msg = strings.ReplaceAll(msg, dir, "<"+filepath.Base(dir)+">")
	}
	return msg
}

func (b *Backend) saveMediaAs(ctx context.Context, chatID, messageID, destPath string) error {
	ctx, done, err := b.op(ctx)
	if err != nil {
		return err
	}
	defer done()
	dest, err := checkSaveDest(destPath)
	if err != nil {
		return err
	}
	md, err := b.FetchMedia(ctx, chatID, messageID)
	if err != nil {
		return err
	}
	if filepath.Clean(md.LocalPath) == dest {
		return nil
	}
	return copyFileAtomic(ctx, md.LocalPath, dest)
}

// MediaFileName returns the suggested "Save as" name of a message's media
// (mediaDownloadName: the document name, else the message ID with an
// extension). model.ErrNotFound for unknown messages or messages without
// media. Disk I/O (no network); never call it on the GTK main thread.
func (b *Backend) MediaFileName(ctx context.Context, chatID, messageID string) (string, error) {
	_, done, err := b.op(ctx)
	if err != nil {
		return "", err
	}
	defer done()
	_, row, err := b.mediaRow(chatID, messageID)
	if err != nil {
		return "", err
	}
	return mediaDownloadName(messageID, rowMime(row), row.FileName), nil
}

// mediaRow reads a message and its media row. Unknown messages, deleted
// messages and messages without a media row are model.ErrNotFound.
func (b *Backend) mediaRow(chatID, messageID string) (model.Message, store.Media, error) {
	st := b.st()
	if st == nil {
		return model.Message{}, store.Media{}, ErrNotReady
	}
	msg, row, err := st.MessageWithMedia(chatID, messageID)
	if errors.Is(err, store.ErrNotFound) {
		return model.Message{}, store.Media{}, fmt.Errorf("backend: message %s: %w", messageID, model.ErrNotFound)
	}
	if err != nil {
		return model.Message{}, store.Media{}, err
	}
	if row == nil || msg.Deleted {
		return model.Message{}, store.Media{}, fmt.Errorf("backend: message %s has no media: %w", messageID, model.ErrNotFound)
	}
	return msg, *row, nil
}

// cachedMedia returns the media as MediaReady when its file is cached: the
// image cache for images and stickers, else the media path. Disk I/O.
func (b *Backend) cachedMedia(ms *mediaState, k mediaKey, row store.Media, fileName string) (model.Media, bool) {
	base := baseMedia(row.Summary(), fileName)
	if isImageMedia(&row) {
		if img, err := b.st().Image(k.messageID); err == nil && imageMatches(img, row.FileSHA256) {
			if info, err := os.Stat(img.Path); err == nil {
				return b.readyMedia(ms, base, row.Type, img.Path, info), true
			}
		}
	}
	path := b.mediaPathFor(k.chatID, k.messageID, row.FileSHA256, rowMime(row), base.FileName)
	if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
		return b.readyMedia(ms, base, row.Type, path, info), true
	}
	return model.Media{}, false
}

// imageMatches reports whether an image_index entry (keyed by message ID
// only, so another chat's message with the same ID can own it) holds this
// row's content: its hash must equal the row's plaintext hash when that is
// known.
func imageMatches(img store.Image, fileSHA256 []byte) bool {
	if len(fileSHA256) != sha256.Size {
		return true
	}
	return strings.EqualFold(img.SHA256, hex.EncodeToString(fileSHA256))
}

// checkSaveDest validates a SaveMediaAs destination and returns it cleaned.
func checkSaveDest(destPath string) (string, error) {
	if destPath == "" || !filepath.IsAbs(destPath) || strings.ContainsRune(destPath, 0) {
		return "", fmt.Errorf("backend: save destination %q must be an absolute path: %w", destPath, model.ErrInvalid)
	}
	if !plainPath(destPath) {
		return "", fmt.Errorf("backend: save destination %q is not a plain file path: %w", destPath, model.ErrInvalid)
	}
	dest := filepath.Clean(destPath)
	if info, err := os.Lstat(dest); err == nil && !info.Mode().IsRegular() {
		return "", fmt.Errorf("backend: save destination %s is not a regular file: %w", dest, model.ErrInvalid)
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("backend: save destination %s: %w: %w", dest, model.ErrInvalid, err)
	}
	if info, err := os.Stat(filepath.Dir(dest)); err != nil || !info.IsDir() {
		return "", fmt.Errorf("backend: save directory of %s does not exist: %w", dest, model.ErrInvalid)
	}
	return dest, nil
}

// plainPath rejects paths whose cleaned form names something else than
// written: a trailing separator, "." or ".." as the last element, or ".."
// anywhere ("file/." would otherwise clean to "file").
func plainPath(p string) bool {
	parts := strings.Split(p, "/")
	last := parts[len(parts)-1]
	if last == "" || last == "." {
		return false
	}
	for _, e := range parts {
		if e == ".." {
			return false
		}
	}
	return true
}

// copyFileAtomic copies src to dest through a temp file in dest's directory
// (0644, fsynced, renamed into place; removed on failure). ctx is checked
// between chunks.
func copyFileAtomic(ctx context.Context, src, dest string) (err error) {
	in, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("backend: read media: %w", err)
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(dest), ".w4l-save-*")
	if err != nil {
		return fmt.Errorf("backend: save media: %w", err)
	}
	defer func() {
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}
	}()
	if _, err = io.Copy(tmp, ctxReader{ctx, in}); err != nil {
		return fmt.Errorf("backend: save media: %w", err)
	}
	if err = tmp.Chmod(0o644); err != nil {
		return fmt.Errorf("backend: save media: %w", err)
	}
	if err = tmp.Sync(); err != nil {
		return fmt.Errorf("backend: save media: %w", err)
	}
	if err = tmp.Close(); err != nil {
		return fmt.Errorf("backend: save media: %w", err)
	}
	if err = os.Rename(tmp.Name(), dest); err != nil {
		return fmt.Errorf("backend: save media: %w", err)
	}
	return nil
}

// ctxReader fails reads once ctx is done.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}
