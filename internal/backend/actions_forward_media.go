package backend

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"time"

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

// needsReupload reports whether a forward of m (with media md, nil = none)
// at now must upload the media again: its key (media_key_timestamp, else
// the message's time) is at least forwardReuploadAge old.
func needsReupload(m model.Message, md *store.Media, now time.Time) bool {
	if md == nil {
		return false
	}
	at := m.At
	if md.MediaKeyTimestamp > 0 {
		at = time.Unix(md.MediaKeyTimestamp, 0)
	}
	return now.Sub(at) >= forwardReuploadAge
}

// reuploadMedia returns md with a fresh server reference: the plaintext
// (from the local cache when its hash matches, else downloaded and
// decrypted) uploaded again, stamped with now. A download the CDN refuses
// (403, 404, 410: the media expired) is model.ErrExpired. Network and
// disk I/O.
func (b *Backend) reuploadMedia(ctx context.Context, client waClient, m model.Message, md store.Media, now time.Time) (store.Media, error) {
	waType := mtypes.GeneralMediaMap[mtypes.MediaType(md.Type)]
	if waType == "" {
		return store.Media{}, fmt.Errorf("%w: forward media of type %d", model.ErrNotAllowed, md.Type)
	}
	data := b.cachedMediaBytes(m.ChatID, m.ID, md, m.FileName)
	if data == nil {
		var err error
		if data, err = client.Download(ctx, waMedia(&md, m.FileName)); err != nil {
			if mediaExpired(err) {
				return store.Media{}, fmt.Errorf("%w: media of %s/%s is no longer on the server: %w", model.ErrExpired, m.ChatID, m.ID, err)
			}
			return store.Media{}, fmt.Errorf("backend: forward: download media: %w", markOffline(err))
		}
	}
	up, err := client.Upload(ctx, data, waType)
	if err != nil {
		return store.Media{}, fmt.Errorf("backend: forward: upload media: %w", markOffline(err))
	}
	md.URL, md.DirectPath, md.MediaKey = up.URL, up.DirectPath, up.MediaKey
	md.FileEncSHA256, md.FileSHA256, md.FileLength = up.FileEncSHA256, up.FileSHA256, fileLength(up.FileLength)
	md.MediaKeyTimestamp = now.Unix()
	return md, nil
}

// mediaExpired reports whether a download failed because the CDN no
// longer has the media.
func mediaExpired(err error) bool {
	return errors.Is(err, whatsmeow.ErrMediaDownloadFailedWith403) ||
		errors.Is(err, whatsmeow.ErrMediaDownloadFailedWith404) ||
		errors.Is(err, whatsmeow.ErrMediaDownloadFailedWith410)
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

// cachedMediaBytes is the cached plaintext of a message's media, nil when
// it is not cached, not a regular file of 1..maxUploadBytes bytes, or not
// the content the row's plaintext hash names.
func (b *Backend) cachedMediaBytes(chatID, messageID string, row store.Media, fileName string) []byte {
	path := b.cachedMediaFile(chatID, messageID, row, fileName)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > maxUploadBytes {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	if len(row.FileSHA256) == sha256.Size {
		if sum := sha256.Sum256(data); !bytes.Equal(sum[:], row.FileSHA256) {
			return nil
		}
	}
	return data
}
