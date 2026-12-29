package backend

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"sync/atomic"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	mtypes "github.com/lugvitc/whats4linux/internal/types"
	"go.mau.fi/whatsmeow"
)

const (
	maxMediaDownloads   = 3                      // network fetches at once per session
	progressMinInterval = 250 * time.Millisecond // EventMediaProgress rate limit per download
)

// Size limits (variables so tests can lower them).
var (
	maxMediaBytes     int64 = 2 << 30  // largest download written (WhatsApp's document limit)
	maxImageReadBytes int64 = 64 << 20 // image downloads up to this are read back into the image cache
)

var (
	errMediaTooLarge = errors.New("backend: media file too large")
	errNoMediaRef    = errors.New("backend: media has no download reference")
)

// tooLargeError is a download stopped at its byte limit; it matches
// errMediaTooLarge. A limit below maxMediaBytes is a forward's cap
// (forwardDownloadLimit), not the media's: see finishDownload.
type tooLargeError struct{ limit int64 }

func (e *tooLargeError) Error() string {
	return fmt.Sprintf("%v (limit %d bytes)", errMediaTooLarge, e.limit)
}

func (e *tooLargeError) Is(target error) bool { return target == errMediaTooLarge }

// fileDownloader is implemented by waAdapter through the embedded
// *whatsmeow.Client (whatsmeow download-to-file.go, DownloadMediaWithPathToFile):
// it streams the encrypted file into file with Write (io.Copy of the HTTP
// body, downloadMediaToFile), then validates, decrypts in place with
// ReadAt/WriteAt (cbcutil.DecryptFile) and truncates. When the client lacks
// it, the download falls back to waClient.Download (all bytes in memory, no
// intermediate progress).
type fileDownloader interface {
	DownloadMediaWithPathToFile(ctx context.Context, directPath string, encFileHash, fileHash, mediaKey []byte,
		mediaType whatsmeow.MediaType, mmsType string, allowNoHash bool, file whatsmeow.File) error
}

// download is one in-flight fetch shared by every waiter. waiters and
// progress are guarded by the owning mediaState's mu; media and err are
// written once before done is closed. limit is the most bytes written: the
// creator's, raised (under the mediaState's mu) by a waiter that accepts
// more, never lowered, so a forward joining the bubble's download keeps
// the bubble's limit (the forward checks the size afterwards).
type download struct {
	done     chan struct{}
	waiters  int
	limit    atomic.Int64
	cancel   context.CancelFunc
	base     model.Media // the media as published with Downloading
	progress int
	media    model.Media // valid after done
	err      error
}

// progressFile is the whatsmeow.File a download writes: the *os.File of a
// <cache>/media/.part-* temp file (0600). It counts the bytes passed to
// Write — the network phase; decryption rewrites the file with WriteAt —
// and calls report with a percentage (1..99) at most every
// progressMinInterval while total is known. Writes past the limit (shared
// when set: the download's, which a joining waiter may raise; else limit)
// fail with a *tooLargeError (errMediaTooLarge). That first error sticks:
// every later Write, WriteAt and Truncate returns it whatever the limit is
// by then, because whatsmeow tries the next media host without seeking
// back, so a raised limit would let that host append after the partial
// copy and fail the HMAC check (MediaFailed). The download instead ends
// too large at its cap, and a waiter that raised the limit fetches afresh
// (joinDownload). It deliberately has no ReadFrom/WriteTo, so io.Copy
// goes through Write. Not safe for concurrent use (whatsmeow uses it from
// one goroutine).
type progressFile struct {
	f       *os.File
	pos     int64 // offset of the next Write/Read
	limit   int64
	shared  *atomic.Int64  // the download's limit; overrides limit when set
	capped  *tooLargeError // the first limit error; returned by every later write
	total   int64          // expected size; <= 0 = unknown (no progress)
	last    time.Time
	lastPct int
	now     func() time.Time
	report  func(pct int)
}

func (p *progressFile) Read(b []byte) (int, error) {
	n, err := p.f.Read(b)
	p.pos += int64(n)
	return n, err
}

// max is the current byte limit.
func (p *progressFile) max() int64 {
	if p.shared != nil {
		return p.shared.Load()
	}
	return p.limit
}

// check returns the sticky limit error, or records and returns a new one
// when end (the offset a write or truncate reaches) is past the limit or
// off is negative.
func (p *progressFile) check(off, end int64) error {
	if p.capped != nil {
		return p.capped
	}
	if lim := p.max(); off < 0 || end > lim {
		p.capped = &tooLargeError{limit: lim}
		return p.capped
	}
	return nil
}

func (p *progressFile) Write(b []byte) (int, error) {
	if err := p.check(p.pos, p.pos+int64(len(b))); err != nil {
		return 0, err
	}
	n, err := p.f.Write(b)
	p.pos += int64(n)
	p.maybeReport()
	return n, err
}

func (p *progressFile) Seek(off int64, whence int) (int64, error) {
	n, err := p.f.Seek(off, whence)
	if err == nil {
		p.pos = n
	}
	return n, err
}

func (p *progressFile) ReadAt(b []byte, off int64) (int, error) { return p.f.ReadAt(b, off) }

func (p *progressFile) WriteAt(b []byte, off int64) (int, error) {
	if err := p.check(off, off+int64(len(b))); err != nil {
		return 0, err
	}
	return p.f.WriteAt(b, off)
}

func (p *progressFile) Truncate(size int64) error {
	if err := p.check(0, size); err != nil {
		return err
	}
	return p.f.Truncate(size)
}

func (p *progressFile) Stat() (os.FileInfo, error) { return p.f.Stat() }

func (p *progressFile) maybeReport() {
	if p.total <= 0 || p.report == nil {
		return
	}
	pct := int(min(max(p.pos*100/p.total, 1), 99))
	if pct == p.lastPct {
		return
	}
	now := p.now()
	if !p.last.IsZero() && now.Sub(p.last) < progressMinInterval {
		return
	}
	p.last, p.lastPct = now, pct
	p.report(pct)
}

var (
	_ whatsmeow.File = (*progressFile)(nil)
	_ fileDownloader = waAdapter{} // the production client streams to files
)

// joinCreatedHook, when set (tests only), runs after joinDownload created a
// download and before it starts it.
var joinCreatedHook func(k mediaKey)

// classifyDownloadErr maps a download outcome to the state to publish: nil
// → MediaReady; HTTP 403/404/410, whatsmeow.ErrNoURLPresent or a missing
// media key/direct path → MediaExpired (the server no longer has it);
// context.Canceled → MediaRemote (nobody wants it any more); anything else
// → MediaFailed (a retry is allowed). Pure.
func classifyDownloadErr(err error) model.MediaState {
	switch {
	case err == nil:
		return model.MediaReady
	case errors.Is(err, context.Canceled):
		return model.MediaRemote
	case errors.Is(err, whatsmeow.ErrMediaDownloadFailedWith403),
		errors.Is(err, whatsmeow.ErrMediaDownloadFailedWith404),
		errors.Is(err, whatsmeow.ErrMediaDownloadFailedWith410),
		errors.Is(err, whatsmeow.ErrNoURLPresent),
		errors.Is(err, errNoMediaRef):
		return model.MediaExpired
	}
	return model.MediaFailed
}

// joinDownload waits for the shared download of k, starting it when none
// is in flight (publishing Downloading 0 first), writing at most limit
// bytes (maxMediaBytes; a forward passes forwardDownloadLimit). Joining a
// download with a lower limit raises it. Every caller is a waiter;
// when the last waiter's ctx ends the download is cancelled (it publishes
// MediaRemote and removes its temp file) and a later call starts afresh.
// A download that stopped at a lower limit before this caller raised it
// is fetched once more. Blocks until the download ends or ctx is done.
func (b *Backend) joinDownload(ctx context.Context, ms *mediaState, k mediaKey, row store.Media, fileName string, limit int64) (model.Media, error) {
	md, err := b.joinDownloadOnce(ctx, ms, k, row, fileName, limit)
	if tl := (*tooLargeError)(nil); errors.As(err, &tl) && tl.limit < limit {
		return b.joinDownloadOnce(ctx, ms, k, row, fileName, limit)
	}
	return md, err
}

// joinDownloadOnce is one wait of joinDownload.
func (b *Backend) joinDownloadOnce(ctx context.Context, ms *mediaState, k mediaKey, row store.Media, fileName string, limit int64) (model.Media, error) {
	ms.mu.Lock()
	d := ms.inflight[k]
	if d == nil {
		dctx, cancel := context.WithCancel(context.Background())
		base := baseMedia(row.Summary(), fileName)
		base.State, base.Progress = model.MediaDownloading, 0
		// The creator is a waiter from the start: a caller joining and
		// leaving before the creator waits must not cancel the download.
		d = &download{done: make(chan struct{}), cancel: cancel, base: base, waiters: 1}
		d.limit.Store(limit)
		ms.inflight[k] = d
		delete(ms.failed, k)
		ms.mu.Unlock()
		b.publishMedia(k, base)
		if joinCreatedHook != nil {
			joinCreatedHook(k)
		}
		if !b.startBackground(func() { b.runDownload(dctx, ms, k, d, row, fileName) }) {
			b.finishDownload(ms, k, d, model.Media{}, ErrClosed)
		}
	} else {
		d.waiters++
		if limit > d.limit.Load() {
			d.limit.Store(limit)
		}
		ms.mu.Unlock()
	}
	select {
	case <-d.done:
		return d.media, d.err
	case <-ctx.Done():
	}
	ms.mu.Lock()
	d.waiters--
	if d.waiters == 0 {
		d.cancel()
		if ms.inflight[k] == d {
			delete(ms.inflight, k) // a new request starts a new download
		}
	}
	ms.mu.Unlock()
	return model.Media{}, ctx.Err()
}

// runDownload performs d as a background task registered as an operation
// of the session (op), so Logout cancels it and waits for it. It always
// ends d (finishDownload).
func (b *Backend) runDownload(dctx context.Context, ms *mediaState, k mediaKey, d *download, row store.Media, fileName string) {
	octx, done, err := b.op(dctx)
	if err != nil {
		b.finishDownload(ms, k, d, model.Media{}, err)
		return
	}
	defer done()
	md, err := b.fetchToCache(octx, ms, k, d, row, fileName)
	b.finishDownload(ms, k, d, md, err)
}

// fetchToCache downloads row into a .part-* temp file (at most
// maxMediaDownloads at once per session), then moves it into the cache:
// images and stickers up to maxImageReadBytes into the store's image cache,
// everything else to mediaPathFor. The temp file is removed on every
// failure. Network and disk I/O.
func (b *Backend) fetchToCache(ctx context.Context, ms *mediaState, k mediaKey, d *download, row store.Media, fileName string) (model.Media, error) {
	sum := row.Summary()
	if !sum.CanDownload {
		return model.Media{}, errNoMediaRef
	}
	select {
	case ms.sem <- struct{}{}:
	case <-ctx.Done():
		return model.Media{}, ctx.Err()
	}
	defer func() { <-ms.sem }()
	client, err := b.loggedIn()
	if err != nil {
		return model.Media{}, err
	}
	if err := os.MkdirAll(b.paths.media, 0o700); err != nil {
		return model.Media{}, fmt.Errorf("backend: media dir: %w", err)
	}
	f, err := os.CreateTemp(b.paths.media, ".part-*")
	if err != nil {
		return model.Media{}, fmt.Errorf("backend: media temp file: %w", err)
	}
	tmp := f.Name()
	placed := false
	defer func() {
		if !placed {
			_ = os.Remove(tmp)
		}
	}()
	pf := &progressFile{f: f, shared: &d.limit, total: sum.FileLength, now: b.now, report: func(pct int) {
		ms.mu.Lock()
		d.progress = pct
		ms.mu.Unlock()
		md := d.base
		md.Progress = pct
		b.publishMedia(k, md)
	}}
	err = b.downloadInto(ctx, client, row, fileName, pf)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return model.Media{}, err
	}
	if err := ctx.Err(); err != nil {
		return model.Media{}, err
	}
	mime := rowMime(row)
	tinfo, err := os.Stat(tmp)
	if err != nil {
		return model.Media{}, err
	}
	if isImageMedia(&row) && isImageMime(mime) && tinfo.Size() <= maxImageReadBytes {
		if path, ok := b.saveDownloadedImage(k, tmp, mime, row); ok {
			info, err := os.Stat(path)
			if err != nil {
				return model.Media{}, err
			}
			return b.readyMedia(ms, d.base, row.Type, path, info), nil
		}
	}
	dest := b.mediaPathFor(k.chatID, k.messageID, row.FileSHA256, mime, d.base.FileName)
	if err := os.Rename(tmp, dest); err != nil {
		return model.Media{}, fmt.Errorf("backend: cache media: %w", err)
	}
	placed = true
	info, err := os.Lstat(dest)
	if err != nil {
		return model.Media{}, err
	}
	return b.readyMedia(ms, d.base, row.Type, dest, info), nil
}

// downloadInto streams the media into pf (fileDownloader) or, for clients
// without it, downloads the bytes and writes them at once.
func (b *Backend) downloadInto(ctx context.Context, client waClient, row store.Media, fileName string, pf *progressFile) error {
	fd, ok := client.(fileDownloader)
	if !ok {
		data, err := client.Download(ctx, waMedia(&row, fileName))
		if err != nil {
			return err
		}
		pf.total = 0 // one write: no intermediate progress to report
		_, err = pf.Write(data)
		return err
	}
	mt := mtypes.GeneralMediaMap[mtypes.MediaType(row.Type)]
	if mt == "" {
		return fmt.Errorf("backend: media type %d: %w", row.Type, whatsmeow.ErrUnknownMediaType)
	}
	encSHA, key := row.FileEncSHA256, row.MediaKey
	if len(encSHA) == 0 {
		// As whatsmeow.DownloadToFile: no ciphertext hash means unencrypted media.
		encSHA, key = nil, nil
	}
	return fd.DownloadMediaWithPathToFile(ctx, row.DirectPath, encSHA, row.FileSHA256, key, mt, "", false, pf)
}

// saveDownloadedImage reads the downloaded image back into the store's
// image cache; ok is false when that fails (the file then goes to the media
// directory like any other download).
func (b *Backend) saveDownloadedImage(k mediaKey, tmp, mime string, row store.Media) (string, bool) {
	data, err := os.ReadFile(tmp)
	if err != nil || len(data) == 0 {
		return "", false
	}
	path, err := b.st().SaveImage(k.messageID, data, mime, row.Width, row.Height)
	if err != nil {
		b.log.Warnf("cache image %s: %v", k.messageID, err)
		return "", false
	}
	return path, true
}

// finishDownload records the outcome of d, wakes its waiters and publishes
// the final state first: Ready always (then maybeEvictMedia); Remote,
// Failed or Expired only while no newer download of k has started. A
// download stopped at a limit below maxMediaBytes (a forward's cap) is
// model.ErrTooLarge for its waiters and leaves the media Remote, not
// failed: viewing it downloads with the full limit.
func (b *Backend) finishDownload(ms *mediaState, k mediaKey, d *download, md model.Media, err error) {
	state := classifyDownloadErr(err)
	if tl := (*tooLargeError)(nil); errors.As(err, &tl) && tl.limit < maxMediaBytes {
		state = model.MediaRemote
		err = fmt.Errorf("backend: media of %s: %w: %w", k.messageID, model.ErrTooLarge, err)
	}
	switch state {
	case model.MediaExpired:
		err = fmt.Errorf("backend: media of %s: %w: %w", k.messageID, model.ErrExpired, err)
	case model.MediaFailed:
		err = fmt.Errorf("backend: download media of %s: %w", k.messageID, err)
	}
	ms.mu.Lock()
	switch state {
	case model.MediaFailed:
		ms.failed[k] = true
	case model.MediaExpired:
		ms.expired[k] = true
	}
	if ms.inflight[k] == d {
		delete(ms.inflight, k)
	}
	newer := ms.inflight[k] != nil
	d.media, d.err = md, err
	ms.mu.Unlock()
	// The final state is published before the waiters wake, so a caller
	// that got the result has also had the event queued.
	switch {
	case state == model.MediaReady:
		b.publishMedia(k, md)
	case !newer:
		out := d.base
		out.State, out.Progress = state, 0
		b.publishMedia(k, out)
	}
	close(d.done)
	switch state {
	case model.MediaReady:
		b.maybeEvictMedia()
	case model.MediaFailed:
		b.log.Warnf("media download %s: %v", k.messageID, err)
	case model.MediaExpired:
		b.log.Infof("media download %s: expired: %v", k.messageID, err)
	}
}

// publishMedia announces a media state change (EventMediaProgress) with a
// private copy of md.
func (b *Backend) publishMedia(k mediaKey, md model.Media) {
	cp := md
	b.publish(model.Event{Type: model.EventMediaProgress, ChatID: k.chatID, MessageIDs: []string{k.messageID}, Media: &cp})
}

// rowMime is the row's mime type, defaulting images to JPEG and stickers
// to WebP.
func rowMime(row store.Media) string {
	return summaryMime(row.Summary())
}

func summaryMime(s store.MediaSummary) string {
	if s.Mimetype != "" {
		return s.Mimetype
	}
	switch mtypes.MediaType(s.Type) {
	case mtypes.MediaTypeImage:
		return defaultImageMIME
	case mtypes.MediaTypeSticker:
		return "image/webp"
	}
	return ""
}

// baseMedia is the Media of a summary before its download state is known:
// MediaRemote, or MediaExpired without a download reference. fileName is
// the message's file name, used when the row has none. Pure.
func baseMedia(s store.MediaSummary, fileName string) model.Media {
	md := model.Media{
		AlbumID: s.AlbumID, Mime: summaryMime(s), Width: max(s.Width, 0), Height: max(s.Height, 0), Size: s.FileLength,
		Duration: time.Duration(s.Seconds) * time.Second, FileName: s.FileName,
		GIF: s.GifPlayback, Voice: s.PTT, VideoNote: s.PTV, State: model.MediaRemote,
		HasPreview: mtypes.MediaType(s.Type) == mtypes.MediaTypeDocument && s.HasThumb,
	}
	if md.FileName == "" {
		md.FileName = fileName
	}
	if !s.CanDownload {
		md.State = model.MediaExpired
	}
	return md
}

// readyMedia is base as MediaReady at path: Size from the file, and for
// audio and video the duration (and video size) from the probe cache when
// the row did not say. Disk I/O (a probe on a cache miss).
func (b *Backend) readyMedia(ms *mediaState, base model.Media, typ int, path string, info fs.FileInfo) model.Media {
	md := base
	md.State, md.LocalPath, md.Progress, md.Size = model.MediaReady, path, 0, info.Size()
	t := mtypes.MediaType(typ)
	if t != mtypes.MediaTypeAudio && t != mtypes.MediaTypeVideo {
		return md
	}
	video := t == mtypes.MediaTypeVideo
	if md.Duration > 0 && (!video || md.Width > 0 && md.Height > 0) {
		return md
	}
	pi := ms.probeFile(path, info, md.Mime, video)
	if md.Duration == 0 {
		md.Duration = pi.duration
	}
	if video && (md.Width == 0 || md.Height == 0) && pi.w > 0 && pi.h > 0 {
		md.Width, md.Height = pi.w, pi.h
	}
	return md
}

// probeFile returns the probe results of a cached file, probing it on a
// cache miss (bounded reads, see probeDuration). Disk I/O.
func (ms *mediaState) probeFile(path string, info fs.FileInfo, mime string, video bool) probeInfo {
	key := probeKey{path, info.Size(), info.ModTime().UnixNano()}
	if pi, ok := ms.probes.get(key); ok {
		return pi
	}
	var pi probeInfo
	f, err := os.Open(path)
	if err == nil {
		pi.duration, _ = probeDuration(f, info.Size(), mime)
		if video {
			pi.w, pi.h, _ = probeVideoSize(f, info.Size())
		}
		_ = f.Close()
	}
	ms.probes.put(key, pi)
	return pi
}
