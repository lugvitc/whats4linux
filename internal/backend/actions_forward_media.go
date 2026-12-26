package backend

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/lugvitc/whats4linux/internal/fileopen"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	mtypes "github.com/lugvitc/whats4linux/internal/types"
	"go.mau.fi/whatsmeow"
)

// forwardReuploadAge is the age of a media key from which a forward
// downloads the media and uploads it again instead of reusing the stored
// server reference. WhatsApp's CDN drops media after about 30 days
// (recipients of an older reference get an undownloadable file, and the
// official clients re-upload such media when forwarding); 14 days leaves
// a wide margin.
const forwardReuploadAge = 14 * 24 * time.Hour

// forwardDownloadLimit caps the bytes a download started for a forward
// writes (what a send accepts; a variable so tests can lower it), so a row
// that understates the size cannot make a forward fetch up to
// maxMediaBytes. The download writes the encrypted file (plaintext, its
// CBC padding of 1..aes.BlockSize bytes and the 10-byte MAC) before it is
// decrypted in place, so the cap leaves room for both; the plaintext size
// is checked after, by uploadCachedFile. A forward that joins a download
// already in flight (the bubble's, up to maxMediaBytes) does not lower its
// limit.
var forwardDownloadLimit int64 = maxUploadBytes + aes.BlockSize + mediaMACLength

// mediaMACLength is the HMAC suffix of an encrypted media file (whatsmeow's
// mediaHMACLength).
const mediaMACLength = 10

// needsReupload reports whether a forward of m (with media md, nil = none)
// at now must upload the media again: its key (media_key_timestamp, else
// the message's time) is at least forwardReuploadAge old, or it comes from
// a channel, where media is not encrypted as chats expect it.
func needsReupload(m model.Message, md *store.Media, now time.Time) bool {
	if md == nil {
		return false
	}
	if md.Plain() {
		return true
	}
	at := m.At
	if md.MediaKeyTimestamp > 0 {
		at = time.Unix(md.MediaKeyTimestamp, 0)
	}
	return now.Sub(at) >= forwardReuploadAge
}

// reuploadMedia returns md with a fresh server reference: its plaintext
// uploaded again, stamped with now. Media declared larger than
// maxUploadBytes (what a send accepts) is refused up front with
// model.ErrTooLarge. The plaintext comes from the media cache when the
// cached file matches the row's 32-byte plaintext hash, else from the
// shared media download (joinDownload: concurrent forwards and the bubble
// share one fetch, streamed to a temp file and left in the cache, so a
// later forward or view finds it), capped at forwardDownloadLimit
// (model.ErrTooLarge past it); non-image media of unknown size
// (FileLength 0) is not downloaded (model.ErrNotAllowed). The file is streamed to the upload
// (readerUploader, with an encryption temp file in the media directory
// that is removed afterwards); a client that cannot stream gets its bytes
// (at most maxUploadBytes). Media the CDN no longer has, or without a
// download reference, is model.ErrExpired; uploaded bytes that do not hash
// to the row's plaintext hash are refused. Network and disk I/O.
func (b *Backend) reuploadMedia(ctx context.Context, client waClient, m model.Message, md store.Media, now time.Time) (store.Media, error) {
	waType := mtypes.GeneralMediaMap[mtypes.MediaType(md.Type)]
	if waType == "" {
		return store.Media{}, fmt.Errorf("%w: forward media of type %d", model.ErrNotAllowed, md.Type)
	}
	if md.FileLength > maxUploadBytes {
		return store.Media{}, fmt.Errorf("%w: forward media of %d bytes (max %d)", model.ErrTooLarge, md.FileLength, maxUploadBytes)
	}
	path, err := b.forwardSource(ctx, m, md)
	if err != nil {
		return store.Media{}, err
	}
	up, err := b.uploadCachedFile(ctx, client, path, waType)
	if err != nil {
		return store.Media{}, fmt.Errorf("backend: forward: upload media: %w", markOffline(err))
	}
	if len(md.FileSHA256) == sha256.Size && !bytes.Equal(up.FileSHA256, md.FileSHA256) {
		return store.Media{}, fmt.Errorf("backend: forward: media of %s/%s does not match its hash", m.ChatID, m.ID)
	}
	md.URL, md.DirectPath, md.MediaKey = up.URL, up.DirectPath, up.MediaKey
	md.FileEncSHA256, md.FileSHA256, md.FileLength = up.FileEncSHA256, up.FileSHA256, fileLength(up.FileLength)
	md.MediaKeyTimestamp = now.Unix()
	return md, nil
}

// forwardSource is a local file holding md's plaintext: the cached file
// when it matches the row's plaintext hash (verifiedCacheFile; a row
// without a 32-byte hash is never served from the cache), else the file
// the shared download of the message leaves in the cache (at most
// forwardDownloadLimit bytes; refused for non-image media of unknown
// size). Network and disk I/O.
func (b *Backend) forwardSource(ctx context.Context, m model.Message, md store.Media) (string, error) {
	if path := b.cachedMediaFile(m.ChatID, m.ID, md, m.FileName); verifiedCacheFile(path, md.FileSHA256) {
		return path, nil
	}
	ms, k := b.mediaFor(), mediaKey{m.ChatID, m.ID}
	ms.mu.Lock()
	expired := ms.expired[k]
	ms.mu.Unlock()
	if expired || !md.Summary().CanDownload {
		return "", fmt.Errorf("%w: media of %s/%s is no longer on the server", model.ErrExpired, m.ChatID, m.ID)
	}
	if md.FileLength <= 0 && !isImageMedia(&md) {
		return "", fmt.Errorf("%w: forward media of %s/%s of unknown size", model.ErrNotAllowed, m.ChatID, m.ID)
	}
	got, err := b.joinDownload(ctx, ms, k, md, m.FileName, forwardDownloadLimit)
	switch {
	case err == nil:
		return got.LocalPath, nil
	case mediaExpired(err):
		return "", fmt.Errorf("%w: media of %s/%s is no longer on the server: %w", model.ErrExpired, m.ChatID, m.ID, err)
	}
	return "", fmt.Errorf("backend: forward: download media: %w", markOffline(err))
}

// mediaExpired reports whether a download failed because the server no
// longer has the media (or it has no download reference): HTTP 403, 404
// or 410, whatsmeow.ErrNoURLPresent, errNoMediaRef, or an error already
// marked model.ErrExpired.
func mediaExpired(err error) bool {
	return err != nil && (classifyDownloadErr(err) == model.MediaExpired || errors.Is(err, model.ErrExpired))
}

// cachedMediaFile is where a message's downloaded media is cached: the
// image cache for images and stickers (when its entry matches the row),
// else the media directory. Disk I/O (the image index).
func (b *Backend) cachedMediaFile(chatID, messageID string, row store.Media, fileName string) string {
	if isImageMedia(&row) {
		if img, err := b.st().Image(messageID); err == nil && imageMatches(img, row.FileSHA256) {
			return img.Path
		}
	}
	return b.mediaPathFor(chatID, messageID, row.FileSHA256, rowMime(row), baseMedia(row.Summary(), fileName).FileName)
}

// verifiedCacheFile reports whether path is a regular file (not a
// symlink) of 1..maxUploadBytes bytes whose content hashes to sum, which
// must be a full SHA-256. The file is streamed, never read into memory.
// Disk I/O.
func verifiedCacheFile(path string, sum []byte) bool {
	if len(sum) != sha256.Size {
		return false
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > maxUploadBytes {
		return false
	}
	f, err := fileopen.NoFollow(path)
	if err != nil {
		return false
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, io.LimitReader(f, maxUploadBytes+1)); err != nil {
		return false
	}
	return bytes.Equal(h.Sum(nil), sum)
}

// uploadCachedFile uploads the cached file at path as mt. The file must be
// a regular file (not a symlink) of 1..maxUploadBytes bytes (larger:
// model.ErrTooLarge). A streaming client (readerUploader) reads it through
// UploadReader with an encryption temp file in <cache>/media (0600,
// removed when done); another client gets its bytes. An upload that
// reports another length than the file's fails. Network and disk I/O.
func (b *Backend) uploadCachedFile(ctx context.Context, client waClient, path string, mt whatsmeow.MediaType) (whatsmeow.UploadResponse, error) {
	f, err := fileopen.NoFollow(path)
	if err != nil {
		return whatsmeow.UploadResponse{}, fmt.Errorf("open cached media: %w", err)
	}
	defer f.Close()
	info, err := f.Stat()
	switch {
	case err != nil:
		return whatsmeow.UploadResponse{}, fmt.Errorf("stat cached media: %w", err)
	case !info.Mode().IsRegular() || info.Size() == 0:
		return whatsmeow.UploadResponse{}, errors.New("cached media is not a regular, non-empty file")
	case info.Size() > maxUploadBytes:
		return whatsmeow.UploadResponse{}, fmt.Errorf("%w: media of %d bytes (max %d)", model.ErrTooLarge, info.Size(), maxUploadBytes)
	}
	var up whatsmeow.UploadResponse
	if ru, ok := client.(readerUploader); ok {
		up, err = b.streamCachedFile(ctx, ru, f, mt)
	} else {
		var data []byte
		if data, err = io.ReadAll(io.LimitReader(f, maxUploadBytes+1)); err == nil {
			up, err = client.Upload(ctx, data, mt)
		}
	}
	if err != nil {
		return whatsmeow.UploadResponse{}, err
	}
	if up.FileLength != uint64(info.Size()) {
		return whatsmeow.UploadResponse{}, fmt.Errorf("cached media changed while uploading it (%d of %d bytes)", up.FileLength, info.Size())
	}
	return up, nil
}

// streamCachedFile uploads f through UploadReader with an encryption temp
// file in <cache>/media, removed afterwards.
func (b *Backend) streamCachedFile(ctx context.Context, ru readerUploader, f *os.File, mt whatsmeow.MediaType) (whatsmeow.UploadResponse, error) {
	if err := os.MkdirAll(b.paths.media, 0o700); err != nil {
		return whatsmeow.UploadResponse{}, fmt.Errorf("media dir: %w", err)
	}
	tmp, err := os.CreateTemp(b.paths.media, ".part-*")
	if err != nil {
		return whatsmeow.UploadResponse{}, fmt.Errorf("temp file: %w", err)
	}
	defer func() { _ = tmp.Close(); _ = os.Remove(tmp.Name()) }()
	return ru.UploadReader(ctx, f, tmp, mt)
}
