package fake

import (
	"bytes"
	"context"
	crand "crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/gif"  // DecodeConfig of sent GIF images
	_ "image/jpeg" // DecodeConfig of sent JPEG images
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/model"
)

var (
	_ model.MediaService        = (*Backend)(nil)
	_ model.AlbumSender         = (*Backend)(nil)
	_ model.AttachmentDescriber = (*Backend)(nil)
)

const (
	maxMediaBytes    = 100 << 20 // images, videos, audio, stickers
	maxDocumentBytes = 2 << 30   // documents
	maxFileNameBytes = 200
)

// downloadSteps are the progress values a fake download reports.
var downloadSteps = []int{0, 40, 80}

// errDownload is the failure of a fixture whose download fails once.
var errDownload = errors.New("fake: download failed")

// mediaLocked returns the message index of a media message. Caller holds b.mu.
func (b *Backend) mediaLocked(chatID, messageID string) (int, error) {
	i, err := b.msgIndexLocked(chatID, messageID)
	if err != nil {
		return 0, err
	}
	if b.msgs[chatID][i].Media == nil {
		return 0, fmt.Errorf("fake: message %q has no media: %w", messageID, model.ErrNotFound)
	}
	return i, nil
}

// FetchMedia "downloads" the media: Remote/Failed/Downloading walk through
// Downloading 0, 40, 80 (from the current progress) to Ready, one step per
// StatusStep, each announced with EventMediaProgress. A Failed fixture
// fails once more first; Expired returns ErrExpired. Concurrent fetches of
// one message share the download. Cancelling ctx restores the old state.
func (b *Backend) FetchMedia(ctx context.Context, chatID, messageID string) (model.Media, error) {
	k := msgKey{chatID, messageID}
	for {
		if err := ctx.Err(); err != nil {
			return model.Media{}, err
		}
		b.mu.Lock()
		i, err := b.mediaLocked(chatID, messageID)
		if err != nil {
			b.mu.Unlock()
			return model.Media{}, err
		}
		md := *b.msgs[chatID][i].Media
		if md.State == model.MediaReady {
			b.mu.Unlock()
			return md, nil
		}
		src := b.x.mediaSrc[k]
		if md.State == model.MediaExpired || src == "" {
			b.mu.Unlock()
			return model.Media{}, fmt.Errorf("fake: media of %q: %w", messageID, model.ErrExpired)
		}
		if wait, ok := b.inflight[k]; ok {
			b.mu.Unlock()
			select {
			case <-wait:
				continue
			case <-ctx.Done():
				return model.Media{}, ctx.Err()
			case <-b.done:
				return model.Media{}, ErrClosed
			}
		}
		ch := make(chan struct{})
		b.inflight[k] = ch
		b.mu.Unlock()
		res, err := b.download(ctx, k, md, src)
		b.mu.Lock()
		delete(b.inflight, k)
		close(ch)
		b.mu.Unlock()
		return res, err
	}
}

// download walks a fetch from start to Ready (or failure).
func (b *Backend) download(ctx context.Context, k msgKey, start model.Media, src string) (model.Media, error) {
	restore := func() {
		b.mu.Lock()
		b.setMediaLocked(k, start)
		b.mu.Unlock()
	}
	for _, p := range downloadSteps {
		if start.State == model.MediaDownloading && p <= start.Progress {
			continue
		}
		md := start
		md.State, md.Progress, md.LocalPath = model.MediaDownloading, p, ""
		b.mu.Lock()
		ok := b.setMediaLocked(k, md)
		b.mu.Unlock()
		if !ok {
			return model.Media{}, errUnknownMessage(k.chat, k.id)
		}
		if err := b.sleep(ctx); err != nil {
			restore()
			return model.Media{}, err
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	md := start
	md.Progress = 0
	if b.x.failOnce[k] {
		delete(b.x.failOnce, k)
		md.State = model.MediaFailed
		b.setMediaLocked(k, md)
		return model.Media{}, errDownload
	}
	md.State, md.LocalPath = model.MediaReady, src
	if !b.setMediaLocked(k, md) {
		return model.Media{}, errUnknownMessage(k.chat, k.id)
	}
	return md, nil
}

// sleep waits one StatusStep; it fails on cancel (ctx.Err) or Close.
func (b *Backend) sleep(ctx context.Context) error {
	t := time.NewTimer(b.opts.StatusStep)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-b.done:
		return ErrClosed
	case <-t.C:
		return nil
	}
}

// setMediaLocked attaches md (a new pointer) to message k and emits
// EventMediaProgress; false when the message is gone. Caller holds b.mu.
func (b *Backend) setMediaLocked(k msgKey, md model.Media) bool {
	i, err := b.msgIndexLocked(k.chat, k.id)
	if err != nil {
		return false
	}
	p := &md
	b.msgs[k.chat][i].Media = p
	b.emitLocked(model.Event{Type: model.EventMediaProgress, ChatID: k.chat, MessageIDs: []string{k.id}, Media: p})
	return true
}

// MediaThumbnail returns the generated thumbnail ("" when none).
func (b *Backend) MediaThumbnail(ctx context.Context, chatID, messageID string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	i, err := b.mediaLocked(chatID, messageID)
	if err != nil {
		return "", err
	}
	return b.msgs[chatID][i].Media.ThumbPath, nil
}

// SaveMediaAs downloads the media if needed and copies it to destPath, an
// absolute path in an existing directory; an existing directory or
// symlink at destPath is refused (ErrInvalid). The copy is written to a
// temp file and renamed into place.
func (b *Backend) SaveMediaAs(ctx context.Context, chatID, messageID, destPath string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if destPath == "" || !filepath.IsAbs(destPath) || strings.ContainsRune(destPath, 0) {
		return fmt.Errorf("fake: save destination %q must be an absolute path: %w", destPath, model.ErrInvalid)
	}
	destPath = filepath.Clean(destPath)
	if fi, err := os.Lstat(destPath); err == nil && !fi.Mode().IsRegular() {
		return fmt.Errorf("fake: save destination %s is not a regular file: %w", destPath, model.ErrInvalid)
	}
	if fi, err := os.Stat(filepath.Dir(destPath)); err != nil || !fi.IsDir() {
		return fmt.Errorf("fake: save destination directory of %s does not exist: %w", destPath, model.ErrInvalid)
	}
	md, err := b.FetchMedia(ctx, chatID, messageID)
	if err != nil {
		return err
	}
	if filepath.Clean(md.LocalPath) == destPath {
		return nil
	}
	data, err := os.ReadFile(md.LocalPath)
	if err != nil {
		return fmt.Errorf("fake: read media: %w", err)
	}
	return writeFileAtomic(filepath.Dir(destPath), filepath.Base(destPath), data, 0o644)
}

// MediaFileName suggests a file name: the document's name, else
// "<IMG|VID|AUD|PTT|STK|DOC>-<yyyymmdd>-WA-<id><ext>", sanitised.
func (b *Backend) MediaFileName(ctx context.Context, chatID, messageID string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	i, err := b.mediaLocked(chatID, messageID)
	if err != nil {
		return "", err
	}
	m := b.msgs[chatID][i]
	ext := extOf(m.Media.Mime)
	name := m.Media.FileName
	if name == "" {
		name = m.FileName
	}
	if name == "" {
		name = fmt.Sprintf("%s-%s-WA-%s", filePrefix(m), m.At.Format("20060102"), m.ID)
	}
	return sanitizeFileName(name, ext), nil
}

func filePrefix(m model.Message) string {
	switch m.Kind {
	case model.KindImage:
		return "IMG"
	case model.KindVideo:
		return "VID"
	case model.KindAudio:
		if m.Media.Voice {
			return "PTT"
		}
		return "AUD"
	case model.KindSticker:
		return "STK"
	}
	return "DOC"
}

var mimeExts = map[string]string{
	"image/png": ".png", "image/jpeg": ".jpg", "image/webp": ".webp", "image/gif": ".gif",
	"video/webm": ".webm", "video/mp4": ".mp4", "audio/wav": ".wav", "audio/wave": ".wav",
	"audio/ogg": ".ogg", "audio/mpeg": ".mp3", "application/pdf": ".pdf",
}

func extOf(mimeType string) string {
	if e, ok := mimeExts[baseMime(mimeType)]; ok {
		return e
	}
	return ".bin"
}

func baseMime(m string) string {
	m, _, _ = strings.Cut(m, ";")
	return strings.ToLower(strings.TrimSpace(m))
}

// sanitizeFileName makes name safe as a single path element: separators,
// control and reserved characters become "_", leading dots and spaces are
// dropped, ext is appended when name has no extension, and the result is
// at most maxFileNameBytes (the extension kept).
func sanitizeFileName(name, ext string) string {
	name = strings.Map(func(r rune) rune {
		switch {
		case r < 0x20 || r == 0x7F || r == utf8.RuneError:
			return '_'
		case strings.ContainsRune(`/\:*?"<>|`, r):
			return '_'
		}
		return r
	}, name)
	name = strings.TrimLeft(strings.TrimSpace(name), ". ")
	if name == "" {
		name = "file"
	}
	e := fileExt(name)
	if e == "" {
		name += ext
		e = ext
	}
	if len(name) <= maxFileNameBytes {
		return name
	}
	base := name[:len(name)-len(e)]
	cut := maxFileNameBytes - len(e)
	for cut > 0 && !utf8.RuneStart(base[cut]) {
		cut--
	}
	return base[:cut] + e
}

// fileExt returns name's extension when it looks like one (a dot and 1..10
// ASCII letters or digits), else "".
func fileExt(name string) string {
	e := filepath.Ext(name)
	if len(e) < 2 || len(e) > 11 {
		return ""
	}
	for i := 1; i < len(e); i++ {
		c := e[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			return ""
		}
	}
	return e
}

// SendMedia validates the attachment (kind, existing regular non-empty
// file within the size limit, MIME agreeing with the kind, Voice only for
// audio, GIF only for video) and sends it with our local file as the ready
// media. The pending message is echoed as EventNewMessage. An upload
// observer in ctx sees uploadSteps, one per StatusStep, and the message ID.
func (b *Backend) SendMedia(ctx context.Context, chatID string, att model.Attachment, opts model.SendOptions) (model.Message, error) {
	s, err := b.uploadMedia(ctx, chatID, att)
	if err != nil {
		return model.Message{}, err
	}
	if !s.begin(b) {
		return model.Message{}, context.Canceled
	}
	return b.sendUploaded(chatID, opts, s, "")
}

// SendAlbum implements model.AlbumSender: every file is uploaded, then the
// ones not cancelled or refused are sent as one album.
func (b *Backend) SendAlbum(ctx context.Context, chatID string, items []model.AlbumItem, opts model.SendOptions) []model.AlbumResult {
	out := make([]model.AlbumResult, len(items))
	ready := make([]*uploadedFile, len(items))
	for i, it := range items {
		if err := ctx.Err(); err != nil {
			out[i].Err = err
			continue
		}
		ready[i], out[i].Err = b.uploadMedia(it.Context, chatID, it.Attachment)
		if o := model.UploadFrom(it.Context); o != nil && out[i].Err != nil && it.Context.Err() == nil {
			o.Fail(out[i].Err)
		}
	}
	n := 0
	for i, s := range ready {
		if s == nil {
			continue
		}
		if !s.begin(b) {
			ready[i], out[i].Err = nil, context.Canceled
			continue
		}
		n++
	}
	album := ""
	if n > 1 {
		album = b.newID("fake-album")
	}
	for i, s := range ready {
		if s != nil {
			out[i].Message, out[i].Err = b.sendUploaded(chatID, opts, s, album)
		}
	}
	return out
}

// uploadSteps are the progress values a fake upload reports.
var uploadSteps = []int{20, 55, 90}

// uploadedFile is a checked attachment whose file we keep, not sent yet.
type uploadedFile struct {
	kind   model.MessageKind
	md     model.Media
	text   string
	ents   []model.Entity
	hook   model.UploadObserver // nil: nobody watches
	id     string               // of the message; "" = assigned when sent
	copied string               // our copy of the file ("" = none)
}

// uploadMedia checks att and "uploads" it.
func (b *Backend) uploadMedia(ctx context.Context, chatID string, att model.Attachment) (*uploadedFile, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	md, err := mediaOf(att)
	if err != nil {
		return nil, err
	}
	s := &uploadedFile{kind: att.Kind, md: md, hook: model.UploadFrom(ctx)}
	if att.Kind != model.KindAudio && att.Kind != model.KindSticker {
		b.mu.Lock()
		s.text, s.ents, err = b.parseChatMarkupLocked(chatID, att.Caption, true)
		b.mu.Unlock()
		if err != nil {
			return nil, fmt.Errorf("%w: %w", model.ErrInvalid, err)
		}
	}
	if s.hook != nil {
		for _, p := range uploadSteps {
			if err := b.sleep(ctx); err != nil {
				return nil, err
			}
			s.hook.Progress(p)
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	// Like the real backend's cache copy: the bubble keeps its file after
	// the UI deletes a pasted image's temp file.
	if dir := b.opts.MediaDir; dir != "" {
		if s.copied, err = copySent(dir, md.LocalPath, sendLimit(att.Kind)); err != nil {
			return nil, fmt.Errorf("fake: keep the sent file: %w", err)
		}
		if md.ThumbPath == md.LocalPath {
			s.md.ThumbPath = s.copied
		}
		s.md.LocalPath = s.copied
		if att.Kind == model.KindVideo {
			s.md.ThumbPath = s.copied + ".png"
			if err := os.WriteFile(s.md.ThumbPath, videoPreview(), 0o600); err != nil {
				s.discard()
				return nil, fmt.Errorf("fake: keep the preview: %w", err)
			}
		}
	}
	return s, nil
}

// videoPreview is the still picture of every video sent here.
func videoPreview() []byte { return genPNG(320, 180, 7, 2, false) }

// begin announces the message ID to the observer; false: cancelled, and
// our copy of the file is gone.
func (s *uploadedFile) begin(b *Backend) bool {
	if s.hook == nil {
		return true
	}
	s.id = b.newID("fake")
	if s.hook.BeginSend(s.id) {
		return true
	}
	s.discard()
	return false
}

func (s *uploadedFile) discard() {
	if s.copied != "" {
		os.Remove(s.copied)
		if s.kind == model.KindVideo {
			os.Remove(s.md.ThumbPath)
		}
	}
}

func (b *Backend) newID(prefix string) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.nextID++
	return fmt.Sprintf("%s-%d", prefix, b.nextID)
}

// sendUploaded sends s as a child of album ("" = none).
func (b *Backend) sendUploaded(chatID string, opts model.SendOptions, s *uploadedFile, album string) (model.Message, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	m, err := b.sendLocked(chatID, opts, true, func(m *model.Message) {
		if s.id != "" {
			m.ID = s.id
		}
		md := s.md
		md.AlbumID = album
		m.Kind, m.Text, m.Entities, m.Media = s.kind, s.text, s.ents, &md
		if s.kind == model.KindDocument {
			m.FileName = md.FileName
		}
	})
	if err != nil {
		s.discard()
	}
	return m, err
}

// DescribeAttachment implements model.AttachmentDescriber.
func (b *Backend) DescribeAttachment(ctx context.Context, att model.Attachment) (model.Media, error) {
	if err := ctx.Err(); err != nil {
		return model.Media{}, err
	}
	md, err := mediaOf(att)
	md.ThumbPath = ""
	return md, err
}

// AttachmentPreview implements model.AttachmentDescriber.
func (b *Backend) AttachmentPreview(ctx context.Context, att model.Attachment) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if _, err := mediaOf(att); err != nil {
		return nil, err
	}
	switch att.Kind {
	case model.KindVideo:
		return videoPreview(), nil
	case model.KindImage:
		return os.ReadFile(att.Path) // small enough here
	}
	return nil, nil
}

// copySent copies a sent file to <mediaDir>/sent/sent-<random><ext>
// (ext: fileExt of src; folder 0700, never a symlink; file 0600, created
// exclusively, never following a symlink; at most limit bytes, so a file
// that grew past the checked size fails; a partial copy is removed) and
// returns its path.
func copySent(mediaDir, src string, limit int64) (string, error) {
	dir := filepath.Join(mediaDir, "sent")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
		return "", fmt.Errorf("%s is not a folder", dir)
	}
	in, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer in.Close()
	var rnd [12]byte
	crand.Read(rnd[:])
	dst := filepath.Join(dir, "sent-"+hex.EncodeToString(rnd[:])+fileExt(src))
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	n, err := io.Copy(out, io.LimitReader(in, limit+1))
	if err == nil && n > limit {
		err = fmt.Errorf("%s grew past %d bytes", src, limit)
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(dst)
		return "", err
	}
	return dst, nil
}

// sendLimit is the size limit of an attachment of kind k.
func sendLimit(k model.MessageKind) int64 {
	if k == model.KindDocument {
		return maxDocumentBytes
	}
	return maxMediaBytes
}

// mediaOf validates att and describes its file.
func mediaOf(att model.Attachment) (model.Media, error) {
	invalid := func(f string, a ...any) (model.Media, error) {
		return model.Media{}, fmt.Errorf("fake: "+f+": %w", append(a, model.ErrInvalid)...)
	}
	switch att.Kind {
	case model.KindImage, model.KindVideo, model.KindAudio, model.KindDocument, model.KindSticker:
	default:
		return invalid("attachment kind %d", att.Kind)
	}
	if att.Voice && att.Kind != model.KindAudio {
		return invalid("voice note of kind %d", att.Kind)
	}
	if att.GIF && att.Kind != model.KindVideo {
		return invalid("GIF of kind %d", att.Kind)
	}
	if att.Path == "" {
		return invalid("attachment without a file")
	}
	fi, err := os.Stat(att.Path)
	if err != nil {
		return invalid("attachment %s: %v", att.Path, err)
	}
	limit := sendLimit(att.Kind)
	switch {
	case !fi.Mode().IsRegular():
		return invalid("attachment %s is not a regular file", att.Path)
	case fi.Size() == 0:
		return invalid("attachment %s is empty", att.Path)
	case fi.Size() > limit:
		return invalid("attachment %s is %d bytes (max %d)", att.Path, fi.Size(), limit)
	}
	mt := baseMime(att.Mime)
	if mt == "" {
		if mt, err = detectMime(att.Path); err != nil {
			return invalid("attachment %s: %v", att.Path, err)
		}
	}
	if !mimeFits(att.Kind, mt) {
		return invalid("MIME %q does not fit kind %d", mt, att.Kind)
	}
	md := model.Media{Mime: mt, Size: fi.Size(), GIF: att.GIF, Voice: att.Voice, LocalPath: att.Path, State: model.MediaReady}
	if att.Kind == model.KindDocument {
		name := att.FileName
		if name == "" {
			name = filepath.Base(att.Path)
		}
		md.FileName = sanitizeFileName(name, extOf(mt))
	}
	if att.Kind == model.KindImage || att.Kind == model.KindSticker {
		if f, err := os.Open(att.Path); err == nil {
			if cfg, _, err := image.DecodeConfig(f); err == nil {
				md.Width, md.Height = cfg.Width, cfg.Height
			}
			f.Close()
		}
		md.ThumbPath = att.Path
	}
	if att.Kind == model.KindVideo {
		md.Width, md.Height = mp4Size(att.Path)
	}
	return md, nil
}

// mp4Size is the picture size in an MP4's first track header, 0×0 for a
// file without one (most videos in tests are no real ones).
func mp4Size(path string) (w, h int) {
	data, err := os.ReadFile(path)
	i := bytes.Index(data, []byte("tkhd"))
	if err != nil || i < 4 {
		return 0, 0
	}
	box := data[i-4:]
	n := int64(binary.BigEndian.Uint32(box))
	if n < 92 || n > int64(len(box)) {
		return 0, 0
	}
	side := func(at int64) int { return int(binary.BigEndian.Uint32(box[at:]) >> 16) } // 16.16 fixed point
	return side(n - 8), side(n - 4)
}

// detectMime sniffs a file's content type, falling back to its extension.
func detectMime(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	head := make([]byte, 512)
	n, err := io.ReadFull(f, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return "", err
	}
	mt := baseMime(http.DetectContentType(head[:n]))
	if mt == "application/octet-stream" || mt == "text/plain" {
		if byExt := baseMime(mime.TypeByExtension(filepath.Ext(path))); byExt != "" {
			mt = byExt
		}
	}
	return mt, nil
}

// mimeFits reports whether a MIME type is acceptable for a message kind.
func mimeFits(k model.MessageKind, mt string) bool {
	switch k {
	case model.KindImage:
		return strings.HasPrefix(mt, "image/")
	case model.KindSticker:
		return mt == "image/webp" || mt == "image/png"
	case model.KindVideo:
		return strings.HasPrefix(mt, "video/")
	case model.KindAudio:
		return strings.HasPrefix(mt, "audio/")
	}
	return mt != ""
}
