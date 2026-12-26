package backend

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"strings"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
)

var (
	_ model.MediaService        = (*Backend)(nil)
	_ model.AttachmentDescriber = (*Backend)(nil)
)

// sentFile is what a message of ours leaves on this computer besides its
// row (the zero value: nothing).
type sentFile struct {
	image   []byte // the file of a small image, for the image cache; else nil
	mime    string // of image
	preview []byte // the photo preview or video poster of the upload bubble
}

// DescribeAttachment implements model.AttachmentDescriber.
func (b *Backend) DescribeAttachment(ctx context.Context, att model.Attachment) (model.Media, error) {
	if err := ctx.Err(); err != nil {
		return model.Media{}, err
	}
	p, err := describeUpload(att)
	if err != nil {
		return model.Media{}, err
	}
	defer p.close()
	return model.Media{
		Mime: p.Mime, Width: p.Width, Height: p.Height, Size: p.Size,
		Duration: time.Duration(durationSeconds(p.Duration)) * time.Second,
		FileName: p.FileName, GIF: att.GIF && p.Kind == model.KindVideo, Voice: att.Voice && p.Kind == model.KindAudio,
		LocalPath: att.Path, State: model.MediaReady,
	}, nil
}

// AttachmentPreview implements model.AttachmentDescriber.
func (b *Backend) AttachmentPreview(ctx context.Context, att model.Attachment) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	p, err := describeUpload(att)
	if err != nil {
		return nil, err
	}
	defer p.close()
	return p.preview(ctx), ctx.Err()
}

// SendMedia uploads att and sends it to chatID. Steps: op(ctx) → loggedIn
// → parseJID (channels: ErrUnsupported, their media is not encrypted) →
// len(Caption) ≤ maxTextBytes → quotedContext(opts.QuotedID) →
// prepareUpload (content-validated, see resolveMime) + mentions from the
// caption → upload (Upload with the bytes read once, or
// UploadReader above streamUploadThreshold) → the uploaded bytes are placed
// at mediaCachePath(FileSHA256, …) (small images instead go to the store's
// image cache inside sendAndStore) so our own bubble is Ready without
// downloading → sendAndStore, whose pending echo (EventNewMessage) and
// result carry the enriched Media. Returns the message with its final
// status (StatusFailed or StatusUnconfirmed + error when the send failed after storing); an
// upload failure stores nothing. Caption is ignored for audio and stickers;
// a blank caption is none. Validation failures wrap model.ErrInvalid.
// Network and disk I/O; never call it on the GTK main thread.
func (b *Backend) SendMedia(ctx context.Context, chatID string, att model.Attachment, opts model.SendOptions) (model.Message, error) {
	ctx, done, err := b.op(ctx)
	if err != nil {
		return model.Message{}, err
	}
	defer done()
	client, err := b.loggedIn()
	if err != nil {
		return model.Message{}, err
	}
	chat, err := parseJID(chatID)
	if err != nil {
		return model.Message{}, fmt.Errorf("%w: %w", model.ErrInvalid, err)
	}
	if chat.Server == types.NewsletterServer {
		return model.Message{}, fmt.Errorf("backend: media in channels: %w", model.ErrUnsupported)
	}
	msg, file, err := b.uploadMessage(ctx, client, chat, att, opts, false)
	if err != nil {
		return model.Message{}, err
	}
	return b.sendAndStore(ctx, client, chat, msg, file)
}

func (b *Backend) uploadMessage(ctx context.Context, client waClient, chat types.JID, att model.Attachment, opts model.SendOptions, album bool) (*waE2E.Message, sentFile, error) {
	if err := ctx.Err(); err != nil {
		return nil, sentFile{}, err
	}
	caption := att.Caption
	if !captionKind(att.Kind) || strings.TrimSpace(caption) == "" {
		caption = ""
	}
	if len(caption) > maxTextBytes {
		return nil, sentFile{}, invalidf("caption too long (%d bytes, max %d)", len(caption), maxTextBytes)
	}
	ci, err := b.quotedContext(ctx, chat, opts.QuotedID, opts.QuoteSelection)
	if err != nil {
		return nil, sentFile{}, err
	}
	p, err := prepareUploadContext(ctx, att)
	if err != nil {
		return nil, sentFile{}, err
	}
	defer p.close()
	ci = b.mentionContext(ctx, chat, caption, nil, ci)
	if err := ctx.Err(); err != nil {
		return nil, sentFile{}, err
	}
	if err := b.writeRefused(ctx, client, chat); err != nil {
		return nil, sentFile{}, err // before the upload
	}
	if err := ctx.Err(); err != nil {
		return nil, sentFile{}, err
	}
	if hook := model.UploadFrom(ctx); hook != nil && len(p.Thumb) > 0 {
		hook.Preview(p.Thumb)
	}
	up, imageData, err := b.uploadAttachment(ctx, client, &p)
	if err != nil {
		return nil, sentFile{}, fmt.Errorf("backend: upload: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, sentFile{}, err
	}
	msg := buildMediaMessage(p, up, caption, ci, att)
	// Album staging must not retain the full contents of every photo.
	if album && len(imageData) > 0 {
		sum := sha256.Sum256(imageData)
		b.cacheUploaded(up, &p, sum[:], func(w io.Writer) error { _, err := w.Write(imageData); return err })
		imageData = nil
	}
	return msg, sentFile{image: imageData, mime: p.Mime, preview: p.Thumb}, nil
}

// uploadAttachment uploads p and places the plaintext in the media cache.
// imageData is the file of a small image, for sendAndStore to put in the
// image cache (nil otherwise: the file is in the media cache).
func (b *Backend) uploadAttachment(ctx context.Context, client waClient, p *preparedUpload) (up whatsmeow.UploadResponse, imageData []byte, err error) {
	mt := uploadMediaType(p.Kind)
	if ru, ok := client.(readerUploader); ok && p.data == nil {
		up, err = b.uploadStream(ctx, ru, p, mt)
		return up, nil, err
	}
	data := p.data
	if data == nil { // a large file and a client that cannot stream
		data = make([]byte, p.Size)
		if _, err := io.ReadFull(p.reader(), data); err != nil {
			return up, nil, fmt.Errorf("read %s: %w", p.Path, err)
		}
	}
	if up, err = client.Upload(ctx, data, mt); err != nil {
		return up, nil, err
	}
	if p.Kind == model.KindImage && p.data != nil {
		return up, data, nil
	}
	sum := sha256.Sum256(data)
	b.cacheUploaded(up, p, sum[:], func(w io.Writer) error {
		_, err := w.Write(data)
		return err
	})
	return up, nil, nil
}

// uploadStream uploads p through UploadReader with an encryption temp file
// in <cache>/media (0600, removed afterwards), copying the plaintext it reads
// into a second temp file that becomes the cache entry when the upload
// succeeds and its hash matches. A failing cache copy never fails the upload;
// a file that shrank while it was read (fewer bytes than prepareUpload saw)
// fails it, so nothing is stored or sent.
func (b *Backend) uploadStream(ctx context.Context, ru readerUploader, p *preparedUpload, mt whatsmeow.MediaType) (whatsmeow.UploadResponse, error) {
	var enc *os.File
	plain := &softTee{h: sha256.New()}
	if dir := b.paths.media; dir != "" && os.MkdirAll(dir, 0o700) == nil {
		var err error
		if enc, err = os.CreateTemp(dir, ".part-*"); err != nil {
			return whatsmeow.UploadResponse{}, fmt.Errorf("temp file: %w", err)
		}
		defer func() { _ = enc.Close(); _ = os.Remove(enc.Name()) }()
		if f, err := os.CreateTemp(dir, ".part-*"); err == nil {
			plain.f = f
			defer func() {
				if plain.f != nil {
					_ = plain.f.Close()
					_ = os.Remove(plain.f.Name())
				}
			}()
		}
	}
	var tmp io.ReadWriteSeeker
	if enc != nil {
		tmp = enc
	}
	up, err := ru.UploadReader(ctx, io.TeeReader(cancelReader{ctx, p.reader()}, plain), tmp, mt)
	if err != nil {
		return up, err
	}
	if plain.n != p.Size || up.FileLength != uint64(p.Size) {
		return whatsmeow.UploadResponse{}, fmt.Errorf("%s changed while sending it (read %d of %d bytes)", p.Path, plain.n, p.Size)
	}
	if plain.f != nil && !plain.failed {
		f := plain.f
		plain.f = nil // keep it from the deferred removal; cacheUploaded owns it now
		b.placeCacheFile(up, p, plain.h.Sum(nil), f)
	}
	return up, nil
}

// softTee hashes everything written to it and copies it to f until a write
// fails; it never returns an error, so the upload it shadows goes on.
type softTee struct {
	f      *os.File
	h      hash.Hash
	n      int64
	failed bool
}

func (t *softTee) Write(p []byte) (int, error) {
	t.h.Write(p)
	t.n += int64(len(p))
	if t.f != nil && !t.failed {
		if _, err := t.f.Write(p); err != nil {
			t.failed = true
		}
	}
	return len(p), nil
}

// cacheDest is where the plaintext of an upload is cached, or ok false when
// it has no usable hash or sum (our own hash of the bytes) differs from it.
func (b *Backend) cacheDest(up whatsmeow.UploadResponse, p *preparedUpload, sum []byte) (string, bool) {
	if !bytes.Equal(sum, up.FileSHA256) {
		return "", false
	}
	return b.mediaCachePath(up.FileSHA256, p.Mime, p.FileName)
}

// cacheUploaded writes an uploaded file into the media cache through a temp
// file (0600) renamed into place. Failures are logged only.
func (b *Backend) cacheUploaded(up whatsmeow.UploadResponse, p *preparedUpload, sum []byte, write func(io.Writer) error) {
	if _, ok := b.cacheDest(up, p, sum); !ok {
		return
	}
	if err := os.MkdirAll(b.paths.media, 0o700); err != nil {
		b.log.Warnf("cache sent media: %v", err)
		return
	}
	f, err := os.CreateTemp(b.paths.media, ".part-*")
	if err != nil {
		b.log.Warnf("cache sent media: %v", err)
		return
	}
	if err := write(f); err != nil {
		_ = f.Close()
		_ = os.Remove(f.Name())
		b.log.Warnf("cache sent media: %v", err)
		return
	}
	b.placeCacheFile(up, p, sum, f)
}

// placeCacheFile closes f (a finished temp file in the media directory)
// and renames it to the cache path of the upload, removing it on failure.
func (b *Backend) placeCacheFile(up whatsmeow.UploadResponse, p *preparedUpload, sum []byte, f *os.File) {
	name := f.Name()
	err := f.Close()
	dest, ok := b.cacheDest(up, p, sum)
	switch {
	case err != nil:
	case !ok:
		err = errors.New("hash mismatch")
	default:
		err = os.Rename(name, dest)
	}
	if err != nil {
		_ = os.Remove(name)
		b.log.Warnf("cache sent media: %v", err)
		return
	}
	b.maybeEvictMedia()
}
