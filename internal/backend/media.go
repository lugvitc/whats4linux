package backend

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	neturl "net/url"
	"os"
	"strings"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	mtypes "github.com/lugvitc/whats4linux/internal/types"
	"github.com/lugvitc/whats4linux/internal/wa"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
)

const (
	avatarWorkers    = 4
	avatarQueueSize  = 512
	maxAvatarBytes   = 10 << 20
	avatarTimeout    = 30 * time.Second
	thumbnailExt     = ".jpg"
	defaultImageMIME = "image/jpeg"
)

// MediaFile is a downloaded media file in the cache.
type MediaFile struct {
	Path          string
	Mime          string
	Width, Height int
}

// LinkPreview is a message's link preview card. ThumbnailPath is "" until
// the poster is available locally (see LinkPreviewImagePath).
type LinkPreview struct {
	URL, Title, Description string
	ThumbnailPath           string
}

// AvatarPath returns the cached avatar file of jid, or "" (draw initials).
// It only reads the local cache (a little disk I/O): a missing avatar is
// queued for a background fetch (4 workers, deduplicated) and announced
// with EventPictureUpdate. JIDs found to have no avatar are not asked
// again this session (until their picture changes); channels are the
// exception: nothing announces a channel's new picture, so one without a
// picture is asked again, but not before 10 minutes have passed (rows ask
// on every bind). Fetches that failed for lack of a connection are retried
// after the next Connected, other failures not before 10 minutes have
// passed.
// Performs disk I/O (a cache lookup; never network); never call it on the
// GTK main thread.
func (b *Backend) AvatarPath(ctx context.Context, jid string) (string, error) {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return "", opErr
	}
	defer done()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	path, _, err := b.st().Avatar(jid)
	if err == nil {
		return path, nil
	}
	if !errors.Is(err, store.ErrNotFound) {
		return "", err
	}
	b.avatarMu.Lock()
	skip := b.avatarSkip(jid)
	b.avatarMu.Unlock()
	if !skip {
		b.queueAvatar(jid)
	}
	return "", nil
}

// queueAvatar schedules one background fetch of jid's avatar unless one is
// already queued or running. A full queue drops the request; the next
// AvatarPath call asks again.
func (b *Backend) queueAvatar(jid string) {
	if jid == "" {
		return
	}
	b.avatarMu.Lock()
	if b.avatarFetching[jid] {
		b.avatarMu.Unlock()
		return
	}
	b.avatarFetching[jid] = true
	b.avatarMu.Unlock()
	b.avatarOnce.Do(b.startAvatarWorkers)
	select {
	case b.avatarQueue <- jid:
	default:
		b.avatarMu.Lock()
		delete(b.avatarFetching, jid)
		b.avatarMu.Unlock()
	}
}

// startAvatarWorkers starts the fetch pool unless the backend is closing.
// The workers live until Close (tracked by avatarWG, not tasks, so waiting
// for one-shot background work does not wait for them).
func (b *Backend) startAvatarWorkers() {
	b.taskMu.Lock()
	defer b.taskMu.Unlock()
	if b.closing {
		return
	}
	for range avatarWorkers {
		b.avatarWG.Add(1)
		go b.avatarWorker()
	}
}

func (b *Backend) avatarWorker() {
	defer b.avatarWG.Done()
	for {
		select {
		case <-b.ctx.Done():
			return
		case jid := <-b.avatarQueue:
			b.fetchAvatarNow(jid)
		}
	}
}

// fetchAvatarNow runs one fetch and records its outcome. A request queued
// for a session that ended (Logout) is dropped.
func (b *Backend) fetchAvatarNow(jid string) {
	b.sessGate.RLock()
	defer b.sessGate.RUnlock()
	b.avatarMu.Lock()
	queued := b.avatarFetching[jid]
	b.avatarMu.Unlock()
	if !queued {
		return
	}
	fetch := b.fetchAvatar
	if fetch == nil {
		fetch = b.RefreshAvatar
	}
	path, err := fetch(b.ctx, jid)
	b.avatarMu.Lock()
	delete(b.avatarFetching, jid)
	switch {
	case err != nil && b.offline(err):
		b.avatarRetry[jid] = true
	case err != nil:
		b.avatarFailed[jid] = b.now()
	case path == "" && isChannelChat(jid):
		// A channel without a picture is not written off for the session:
		// its metadata may gain one later and nothing announces that. It
		// is asked again after avatarBackoff, not on the next bind: every
		// ask is a metadata query to the server.
		b.avatarFailed[jid] = b.now()
	case path == "":
		b.avatarNone[jid] = true
	}
	b.avatarMu.Unlock()
	if err != nil {
		b.log.Debugf("avatar %s: %v", jid, err)
		return
	}
	if path != "" {
		b.publish(model.Event{Type: model.EventPictureUpdate, JID: jid})
	}
}

// offline reports an error caused by not being logged in or connected.
func (b *Backend) offline(err error) bool {
	if errors.Is(err, ErrNotReady) || errors.Is(err, whatsmeow.ErrNotConnected) || errors.Is(err, whatsmeow.ErrNotLoggedIn) {
		return true
	}
	c := b.client()
	return c == nil || !c.IsConnected()
}

// avatarBackoff is how long a JID whose fetch failed while online, or a
// channel found without a picture, is not fetched again (offline failures
// are retried after Connected instead).
const avatarBackoff = 10 * time.Minute

// avatarSkip reports whether jid must not be fetched now: it has no avatar
// this session, or failed while online (a channel: had no picture) less
// than avatarBackoff ago. The caller holds avatarMu.
func (b *Backend) avatarSkip(jid string) bool {
	if b.avatarNone[jid] {
		return true
	}
	if at, ok := b.avatarFailed[jid]; ok {
		if b.now().Sub(at) < avatarBackoff {
			return true
		}
		delete(b.avatarFailed, jid)
	}
	return false
}

// requeueAvatars retries the fetches that failed while offline.
func (b *Backend) requeueAvatars() {
	b.avatarMu.Lock()
	retry := make([]string, 0, len(b.avatarRetry))
	for jid := range b.avatarRetry {
		retry = append(retry, jid)
	}
	clear(b.avatarRetry)
	b.avatarMu.Unlock()
	for _, jid := range retry {
		b.queueAvatar(jid)
	}
}

// refreshAvatar handles a picture change of jid: removed drops the cached
// file (EventPictureUpdate), otherwise a fresh fetch is queued.
func (b *Backend) refreshAvatar(jid string, removed bool) {
	if jid == "" {
		return
	}
	b.avatarMu.Lock()
	delete(b.avatarNone, jid)
	delete(b.avatarFailed, jid)
	b.avatarMu.Unlock()
	if !removed {
		b.queueAvatar(jid)
		return
	}
	if err := b.st().DeleteAvatar(jid); err != nil {
		b.log.Warnf("delete avatar %s: %v", jid, err)
	}
	b.publish(model.Event{Type: model.EventPictureUpdate, JID: jid})
}

// RefreshAvatar downloads and caches jid's current avatar and returns its
// path ("" when the user has none, which also drops the cache).
// Performs network and disk I/O; never call it on the GTK main thread.
func (b *Backend) RefreshAvatar(ctx context.Context, jidStr string) (string, error) {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return "", opErr
	}
	defer done()
	client, err := b.loggedIn()
	if err != nil {
		return "", err
	}
	jid, err := parseJID(jidStr)
	if err != nil || jid.IsEmpty() {
		return "", fmt.Errorf("backend: invalid JID %q", jidStr)
	}
	if jid.Server == types.NewsletterServer {
		return b.refreshChannelAvatar(ctx, client, jidStr, jid)
	}
	pic, err := client.GetProfilePictureInfo(ctx, jid, &whatsmeow.GetProfilePictureParams{})
	if (err != nil || pic == nil) && jid.Server == types.GroupServer {
		// Community parent groups need IsCommunity.
		pic, err = client.GetProfilePictureInfo(ctx, jid, &whatsmeow.GetProfilePictureParams{IsCommunity: true})
	}
	if err != nil || pic == nil {
		if errors.Is(err, whatsmeow.ErrProfilePictureNotSet) || errors.Is(err, whatsmeow.ErrProfilePictureUnauthorized) || pic == nil && err == nil {
			_ = b.st().DeleteAvatar(jidStr)
			return "", nil
		}
		return "", err
	}
	return b.saveAvatarURL(ctx, jidStr, pic.URL)
}

// refreshChannelAvatar fetches a channel's picture from its newsletter
// metadata: whatsmeow's profile picture query has no newsletter support.
// No picture drops the cached one, like a user without a picture.
func (b *Backend) refreshChannelAvatar(ctx context.Context, client waClient, jidStr string, jid types.JID) (string, error) {
	info, err := client.GetNewsletterInfo(ctx, jid)
	if err != nil {
		return "", err
	}
	pic := newsletterPicture(info)
	if pic == nil {
		_ = b.st().DeleteAvatar(jidStr)
		return "", nil
	}
	data, mime, err := fetchPicture(ctx, client, pic)
	if err != nil {
		return "", err
	}
	return b.st().SaveAvatar(jidStr, data, mime)
}

// saveAvatarURL downloads url and caches it as jid's avatar.
func (b *Backend) saveAvatarURL(ctx context.Context, jid, url string) (string, error) {
	data, mime, err := fetchURL(ctx, url, maxAvatarBytes)
	if err != nil {
		return "", err
	}
	return b.st().SaveAvatar(jid, data, mime)
}

// newsletterPicture is a channel's picture: its profile picture, else the
// preview thumbnail; nil when neither can be downloaded.
func newsletterPicture(info *types.NewsletterMetadata) *types.ProfilePictureInfo {
	if info == nil {
		return nil
	}
	if p := info.ThreadMeta.Picture; pictureDownloadable(p) {
		return p
	}
	if p := &info.ThreadMeta.Preview; pictureDownloadable(p) {
		return p
	}
	return nil
}

// pictureDownloadable reports whether p names a picture fetchPicture can
// download: by URL or by direct path.
func pictureDownloadable(p *types.ProfilePictureInfo) bool {
	return p != nil && (p.URL != "" || strings.HasPrefix(p.DirectPath, "/"))
}

// fetchPicture downloads the picture pic names (pictureDownloadable): over
// HTTP(S) when it has a URL, else by its direct path from the client's
// media hosts. The second way is for channels: a URL comes with the
// profile picture query, which channels do not have, while newsletter
// metadata carries the picture's direct path (whatsmeow's path-only
// download exists for it; not verified here against a live account). At
// most maxAvatarBytes are accepted, within avatarTimeout.
func fetchPicture(ctx context.Context, client waClient, pic *types.ProfilePictureInfo) ([]byte, string, error) {
	if pic.URL != "" {
		return fetchURL(ctx, pic.URL, maxAvatarBytes)
	}
	// Errors never include the path: like a CDN URL it carries access tokens.
	if client == nil || !strings.HasPrefix(pic.DirectPath, "/") {
		return nil, "", errors.New("backend: picture without a download URL or path")
	}
	ctx, cancel := context.WithTimeout(ctx, avatarTimeout)
	defer cancel()
	// Unencrypted media: no keys or hashes (whatsmeow's
	// DownloadMediaWithOnlyPath).
	data, err := client.DownloadMediaWithPath(ctx, pic.DirectPath, nil, nil, nil, "", "", true)
	if err != nil {
		return nil, "", fmt.Errorf("backend: download: %w", withoutURL(err))
	}
	if len(data) == 0 {
		return nil, "", errors.New("backend: download: empty picture")
	}
	if int64(len(data)) > maxAvatarBytes {
		return nil, "", fmt.Errorf("backend: download larger than %d bytes", maxAvatarBytes)
	}
	return data, sniffImageMime("", data), nil
}

// withoutURL returns the cause of an HTTP client error without the request
// URL it names (CDN URLs carry access tokens); other errors unchanged.
func withoutURL(err error) error {
	var ue *neturl.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

// fetchURL downloads at most limit bytes over HTTP(S).
func fetchURL(ctx context.Context, url string, limit int64) ([]byte, string, error) {
	// Errors never include the URL: CDN URLs carry access tokens.
	if !strings.HasPrefix(url, "https://") && !strings.HasPrefix(url, "http://") {
		return nil, "", errors.New("backend: refusing a non-HTTP download URL")
	}
	ctx, cancel := context.WithTimeout(ctx, avatarTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, "", errors.New("backend: invalid download URL")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("backend: download: %w", withoutURL(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("backend: download: status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, "", err
	}
	if int64(len(data)) > limit {
		return nil, "", fmt.Errorf("backend: download larger than %d bytes", limit)
	}
	return data, sniffImageMime(resp.Header.Get("Content-Type"), data), nil
}

// sniffImageMime trusts an image Content-Type, otherwise sniffs PNG, GIF
// and WebP signatures and defaults to JPEG.
func sniffImageMime(header string, data []byte) string {
	if isImageMime(header) {
		return strings.TrimSpace(strings.SplitN(header, ";", 2)[0])
	}
	switch {
	case len(data) >= 4 && string(data[:4]) == "\x89PNG":
		return "image/png"
	case len(data) >= 3 && string(data[:3]) == "GIF":
		return "image/gif"
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return "image/webp"
	}
	return defaultImageMIME
}

// SelfAvatarPath returns our own cached avatar ("" when none); see AvatarPath.
// Performs disk I/O; never call it on the GTK main thread.
func (b *Backend) SelfAvatarPath(ctx context.Context) (string, error) {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return "", opErr
	}
	defer done()
	own := b.ownJID()
	if own == "" {
		return "", ErrNotReady
	}
	return b.AvatarPath(ctx, own)
}

func waMedia(m *store.Media, fileName string) *wa.Media {
	return wa.NewMedia(m.DirectPath, m.MediaKey, m.FileSHA256, m.FileEncSHA256, m.URL, m.Mimetype,
		m.Width, m.Height, mtypes.MediaType(m.Type), fileName)
}

func isImageMedia(m *store.Media) bool {
	t := mtypes.MediaType(m.Type)
	return t == mtypes.MediaTypeImage || t == mtypes.MediaTypeSticker
}

// CachedImagePath returns the cached file of an image or sticker message,
// or "" when it has not been downloaded (local only).
// Performs disk I/O; never call it on the GTK main thread.
func (b *Backend) CachedImagePath(messageID string) string {
	done, opErr := b.op0()
	if opErr != nil {
		return ""
	}
	defer done()
	img, err := b.st().Image(messageID)
	if err != nil || !isImageMime(img.Mime) {
		return ""
	}
	return img.Path
}

// DownloadMedia returns the message's media as a cache file, downloading
// and decrypting it when needed (network). Images and stickers go to the
// store's size-capped image cache, other media to <cache>/media.
// Performs network and disk I/O; never call it on the GTK main thread.
func (b *Backend) DownloadMedia(ctx context.Context, chatID, messageID string) (MediaFile, error) {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return MediaFile{}, opErr
	}
	defer done()
	m, media, err := b.st().MessageWithMedia(chatID, messageID)
	if err != nil {
		return MediaFile{}, err
	}
	if media == nil || m.Deleted {
		return MediaFile{}, fmt.Errorf("backend: message %s has no media", messageID)
	}
	mime := media.Mimetype
	if isImageMedia(media) {
		if img, err := b.st().Image(messageID); err == nil {
			return MediaFile{Path: img.Path, Mime: img.Mime, Width: img.Width, Height: img.Height}, nil
		}
		if mime == "" {
			mime = defaultImageMIME
		}
	}
	client, err := b.loggedIn()
	if err != nil {
		return MediaFile{}, err
	}
	data, err := client.Download(ctx, waMedia(media, m.FileName))
	if err != nil {
		return MediaFile{}, fmt.Errorf("backend: download media: %w", err)
	}
	out := MediaFile{Mime: mime, Width: media.Width, Height: media.Height}
	if isImageMedia(media) && isImageMime(mime) {
		out.Path, err = b.st().SaveImage(messageID, data, mime, media.Width, media.Height)
	} else {
		out.Path, err = writeCacheFile(b.paths.media, data, mediaExtension(mime))
	}
	if err != nil {
		return MediaFile{}, fmt.Errorf("backend: cache media: %w", err)
	}
	return out, nil
}

// ThumbnailPath returns a JPEG preview file for an image or video message:
// the thumbnail embedded in the message, or one generated from the cached
// image. "" when none is available (local only, no download).
// Performs disk I/O; never call it on the GTK main thread.
func (b *Backend) ThumbnailPath(chatID, messageID string) (string, error) {
	done, opErr := b.op0()
	if opErr != nil {
		return "", opErr
	}
	defer done()
	thumb, err := b.st().Thumbnail(chatID, messageID)
	if err != nil {
		return "", err
	}
	if isUnavailableThumbnail(thumb) {
		return "", nil
	}
	if len(thumb) == 0 {
		img, err := b.st().Image(messageID)
		if err != nil {
			return "", nil //nolint:nilerr // not downloaded yet
		}
		data, err := os.ReadFile(img.Path)
		if err != nil {
			return "", nil //nolint:nilerr // evicted meanwhile
		}
		thumb = generateThumbnail(data, img.Mime)
		if len(thumb) == 0 {
			thumb = thumbnailUnavailable
		}
		if err := b.st().CacheThumbnail(chatID, messageID, thumb); err != nil {
			b.log.Warnf("cache thumbnail %s: %v", messageID, err)
		}
		if isUnavailableThumbnail(thumb) {
			return "", nil
		}
	}
	return writeCacheFile(b.paths.thumbs, thumb, thumbnailExt)
}

// LinkPreview returns a message's link preview, or store.ErrNotFound.
// Performs disk I/O; never call it on the GTK main thread.
func (b *Backend) LinkPreview(chatID, messageID string) (LinkPreview, error) {
	done, opErr := b.op0()
	if opErr != nil {
		return LinkPreview{}, opErr
	}
	defer done()
	lp, err := b.st().LinkPreview(chatID, messageID)
	if err != nil {
		return LinkPreview{}, err
	}
	out := LinkPreview{URL: lp.URL, Title: lp.Title, Description: lp.Description}
	if len(lp.Thumbnail) > 0 {
		if p, err := writeCacheFile(b.paths.thumbs, lp.Thumbnail, thumbnailExt); err == nil {
			out.ThumbnailPath = p
		}
	}
	return out, nil
}

// LinkPreviewImagePath returns the preview poster file, downloading it on
// first use (WhatsApp often ships only an encrypted reference). "" when
// there is nothing to fetch.
// Performs network and disk I/O; never call it on the GTK main thread.
func (b *Backend) LinkPreviewImagePath(ctx context.Context, chatID, messageID string) (string, error) {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return "", opErr
	}
	defer done()
	lp, err := b.st().LinkPreview(chatID, messageID)
	if err != nil {
		return "", err
	}
	if len(lp.Thumbnail) == 0 || hasLargerPoster(lp) {
		if lp.DirectPath == "" || len(lp.MediaKey) == 0 {
			return "", nil
		}
		client, err := b.loggedIn()
		if err != nil {
			return "", err
		}
		data, err := client.DownloadMediaWithPath(ctx, lp.DirectPath, lp.FileEncSHA256, lp.FileSHA256, lp.MediaKey,
			whatsmeow.MediaLinkThumbnail, "thumbnail-link", true)
		if err != nil || len(data) == 0 {
			return "", err
		}
		if err := b.st().CacheLinkPreviewThumbnail(chatID, messageID, data); err != nil {
			b.log.Warnf("cache link preview %s: %v", messageID, err)
		}
		lp.Thumbnail = data
	}
	return writeCacheFile(b.paths.thumbs, lp.Thumbnail, thumbnailExt)
}

// SaveImageTo copies a message's image (downloading it if needed) to
// destPath, chosen by the UI's save dialog.
// Performs network and disk I/O; never call it on the GTK main thread.
func (b *Backend) SaveImageTo(ctx context.Context, chatID, messageID, destPath string) error {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return opErr
	}
	defer done()
	if strings.TrimSpace(destPath) == "" {
		return errors.New("backend: empty destination path")
	}
	f, err := b.DownloadMedia(ctx, chatID, messageID)
	if err != nil {
		return err
	}
	if !isImageMime(f.Mime) {
		return fmt.Errorf("backend: message %s is not an image", messageID)
	}
	data, err := os.ReadFile(f.Path)
	if err != nil {
		return err
	}
	return os.WriteFile(destPath, data, 0o644)
}

// SuggestedFileName is a filesystem-safe default name for saving a
// message's file: its stored file name, else the message ID plus an
// extension for mime.
func (b *Backend) SuggestedFileName(chatID, messageID, mime string) string {
	done, opErr := b.op0()
	if opErr != nil {
		return ""
	}
	defer done()
	stored := ""
	if m, err := b.st().Message(chatID, messageID); err == nil {
		stored = m.FileName
	}
	return safeDownloadName(messageID, mime, stored)
}
