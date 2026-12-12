package backend

import (
	"bytes"
	"context"
	"image"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

const (
	// streamUploadThreshold: larger files are streamed (readerUploader)
	// instead of being read into memory.
	streamUploadThreshold = 16 << 20
	uploadHeadBytes       = 64 << 10 // head read for sniffing and EXIF orientation

	maxUploadImageSide   = 16384      // px; larger photos must be sent as documents
	maxUploadImagePixels = 50_000_000 // 50 MP
	maxStickerSide       = 512        // WhatsApp stickers are at most 512×512
	maxStickerBytes      = 100 << 10  // WhatsApp's static sticker limit
	maxAnimStickerBytes  = 500 << 10  // WhatsApp's animated sticker limit
)

// File system seams (tests swap them to simulate a file replaced between
// the check and the open).
var (
	uploadLstat = os.Lstat
	uploadOpen  = func(name string) (*os.File, error) {
		return os.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	}
)

// preparedUpload is what we know about the file before uploading.
type preparedUpload struct {
	Kind          model.MessageKind
	Path, Mime    string
	FileName      string // documents: sanitised att.FileName or base name
	Size          int64
	Width, Height int           // images/stickers (DecodeConfig), videos (probeVideoSize)
	Duration      time.Duration // audio/video (probeDuration); 0 = unknown
	Thumb         []byte        // JPEG preview: images via generateThumbnail; nil otherwise
	Animated      bool          // stickers: isAnimatedWebP

	file *os.File // the opened, checked file; uploads read from it
	data []byte   // the whole file when Size <= streamUploadThreshold
}

// close releases the opened file. Safe on a zero value and twice.
func (p *preparedUpload) close() {
	if p.file != nil {
		_ = p.file.Close()
		p.file = nil
	}
}

// reader reads exactly the checked Size bytes of the file.
func (p *preparedUpload) reader() io.Reader {
	return io.NewSectionReader(p.file, 0, p.Size)
}

// prepareUpload stats (regular file, 1..maxUploadBytes, symlinks resolved
// once with EvalSymlinks then re-checked: the resolved path is Lstat'ed,
// opened with O_NOFOLLOW|O_NONBLOCK so a FIFO cannot block and a swapped-in
// symlink fails, and the open file must be the Lstat'ed one), reads the head
// (the whole file up to streamUploadThreshold), detects/validates the mime,
// probes dims/duration and builds the thumbnail. Every failure wraps
// model.ErrInvalid. On success the caller must call close. Disk I/O only.
func prepareUpload(att model.Attachment) (preparedUpload, error) {
	if strings.TrimSpace(att.Path) == "" {
		return preparedUpload{}, invalidf("no file to send")
	}
	if !isMediaKind(att.Kind) {
		return preparedUpload{}, invalidf("cannot send a %s attachment", kindName(att.Kind))
	}
	f, info, err := openUpload(att.Path)
	if err != nil {
		return preparedUpload{}, err
	}
	p := preparedUpload{Kind: att.Kind, Path: f.Name(), Size: info.Size(), file: f}
	if err := p.load(att); err != nil {
		p.close()
		return preparedUpload{}, err
	}
	return p, nil
}

// openUpload resolves, checks and opens an upload source.
func openUpload(path string) (*os.File, os.FileInfo, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, nil, invalidf("file to send: %w", err)
	}
	if resolved, err = filepath.Abs(resolved); err != nil {
		return nil, nil, invalidf("file to send: %w", err)
	}
	before, err := uploadLstat(resolved)
	if err != nil {
		return nil, nil, invalidf("file to send: %w", err)
	}
	if err := checkUploadInfo(resolved, before); err != nil {
		return nil, nil, err
	}
	f, err := uploadOpen(resolved)
	if err != nil {
		return nil, nil, invalidf("file to send: %w", err)
	}
	info, err := f.Stat()
	if err != nil {
		err = invalidf("file to send: %w", err)
	} else if !os.SameFile(before, info) {
		err = invalidf("%s changed while opening it", resolved)
	}
	if err == nil {
		err = checkUploadInfo(resolved, info)
	}
	if err != nil {
		_ = f.Close()
		return nil, nil, err
	}
	return f, info, nil
}

func checkUploadInfo(path string, info os.FileInfo) error {
	if !info.Mode().IsRegular() {
		return invalidf("%s is not a regular file", path)
	}
	if info.Size() <= 0 || info.Size() > maxUploadBytes {
		return invalidf("%s has size %d (1..%d bytes allowed)", path, info.Size(), maxUploadBytes)
	}
	return nil
}

// load reads the head (or the whole small file), picks the mime type and
// fills the kind's metadata.
func (p *preparedUpload) load(att model.Attachment) error {
	n := min(p.Size, uploadHeadBytes)
	if p.Size <= streamUploadThreshold {
		n = p.Size
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(io.NewSectionReader(p.file, 0, n), buf); err != nil {
		return invalidf("read %s: %w", p.Path, err)
	}
	if p.Size <= streamUploadThreshold {
		p.data = buf
	}
	head := buf[:min(int64(len(buf)), uploadHeadBytes)]
	name := att.FileName
	if strings.TrimSpace(name) == "" {
		name = fileBase(att.Path)
	}
	mime, err := resolveMime(att, head, name)
	if err != nil {
		return err
	}
	p.Mime = mime
	if err := checkAttachment(att, p.Mime); err != nil {
		return err
	}
	switch p.Kind {
	case model.KindImage, model.KindSticker:
		cfg, _, err := image.DecodeConfig(p.reader())
		if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
			return invalidf("%s is not a readable %s (send it as a document)", p.Path, mimeBase(p.Mime))
		}
		p.Width, p.Height = cfg.Width, cfg.Height
		if p.Kind == model.KindSticker {
			p.Animated = isAnimatedWebP(head)
			return checkSticker(p.Width, p.Height, p.Size, p.Animated)
		}
		if err := checkImageSize(p.Width, p.Height); err != nil {
			return err
		}
		if o := jpegOrientation(head); o >= 5 && o <= 8 { // rotated by 90°: displayed sideways
			p.Width, p.Height = p.Height, p.Width
		}
		if p.data != nil {
			p.Thumb = uploadThumbnail(p.data, p.Mime)
		}
	case model.KindVideo:
		if w, h, err := probeVideoSize(p.file, p.Size); err == nil {
			p.Width, p.Height = w, h
		}
		p.Duration, _ = probeDuration(p.file, p.Size, p.Mime)
	case model.KindAudio:
		p.Duration, _ = probeDuration(p.file, p.Size, p.Mime)
	case model.KindDocument:
		p.FileName = documentName(name, p.Mime)
	}
	return nil
}

// checkImageSize refuses photos WhatsApp would not show: more than 16384 px
// a side or 50 MP (wraps model.ErrInvalid). Pure.
func checkImageSize(w, h int) error {
	if w > maxUploadImageSide || h > maxUploadImageSide || int64(w)*int64(h) > maxUploadImagePixels {
		return invalidf("the image is too large to send as a photo (%d×%d; send it as a document)", w, h)
	}
	return nil
}

// checkSticker enforces WhatsApp's sticker limits: at most 512×512 px and
// 100 KiB (500 KiB when animated); wraps model.ErrInvalid. Pure.
func checkSticker(w, h int, size int64, animated bool) error {
	if w > maxStickerSide || h > maxStickerSide {
		return invalidf("a sticker is at most %d×%d px (this one is %d×%d)", maxStickerSide, maxStickerSide, w, h)
	}
	limit := int64(maxStickerBytes)
	if animated {
		limit = maxAnimStickerBytes
	}
	if size > limit {
		return invalidf("a sticker is at most %d KiB (this one has %d bytes)", limit>>10, size)
	}
	return nil
}

// uploadThumbnail is the JPEG preview of a photo held in memory (at most
// streamUploadThreshold bytes): generateThumbnail up to its 8 MiB source cap,
// and above it the same decode (pixel cap thumbnailMaxPixels, EXIF
// orientation, flattened on white) with a nearest-neighbour downscale; nil
// when the image is larger or cannot be decoded. Streamed photos get none.
func uploadThumbnail(data []byte, mime string) []byte {
	if len(data) <= thumbnailMaxSourceBytes {
		return generateThumbnail(data, mime)
	}
	if len(data) > streamUploadThreshold {
		return nil
	}
	thumbnailDecodeMu.Lock()
	defer thumbnailDecodeMu.Unlock()
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > thumbnailMaxPixels {
		return nil
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	img = flattenOnWhite(applyOrientation(img, jpegOrientation(data)))
	return encodeThumbnailJPEG(scaleNearest(img, thumbnailMaxDim))
}

// scaleNearest shrinks img to fit a maxDim box (nearest neighbour); smaller
// images are returned as they are.
func scaleNearest(img image.Image, maxDim int) image.Image {
	bnd := img.Bounds()
	w, h := bnd.Dx(), bnd.Dy()
	if w <= maxDim && h <= maxDim {
		return img
	}
	dw, dh := maxDim, max(h*maxDim/w, 1)
	if h > w {
		dw, dh = max(w*maxDim/h, 1), maxDim
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := range dh {
		sy := bnd.Min.Y + y*h/dh
		for x := range dw {
			dst.Set(x, y, img.At(bnd.Min.X+x*w/dw, sy))
		}
	}
	return dst
}

// documentName is the sent name of a document: the last path element of
// name, sanitised (no separators, control characters or leading dots) and
// capped at 255 bytes keeping the extension; "document<ext>" when nothing
// is left. Pure.
func documentName(name, mime string) string {
	if n := sanitizeName(lastElem(name)); n != "" {
		return capName(n)
	}
	return "document" + mimeExt(mime)
}

// readerUploader is implemented by waAdapter (embedded *whatsmeow.Client);
// files over streamUploadThreshold are streamed with a 0600 temp file in
// <cache>/media instead of being read into memory.
type readerUploader interface {
	UploadReader(ctx context.Context, plaintext io.Reader, tempFile io.ReadWriteSeeker, appInfo whatsmeow.MediaType) (whatsmeow.UploadResponse, error)
}

var _ readerUploader = waAdapter{}

// uploadMediaType is the whatsmeow media type (encryption keys and upload
// path) of an attachment kind; stickers use the image keys.
func uploadMediaType(k model.MessageKind) whatsmeow.MediaType {
	switch k {
	case model.KindVideo:
		return whatsmeow.MediaVideo
	case model.KindAudio:
		return whatsmeow.MediaAudio
	case model.KindDocument:
		return whatsmeow.MediaDocument
	}
	return whatsmeow.MediaImage
}

// captionKind reports the kinds that carry a caption (and its mentions).
func captionKind(k model.MessageKind) bool {
	return k == model.KindImage || k == model.KindVideo || k == model.KindDocument
}

// durationSeconds rounds d to whole seconds, at least 1 for a known d.
func durationSeconds(d time.Duration) uint32 {
	if d <= 0 {
		return 0
	}
	s := (d + time.Second/2) / time.Second
	return uint32(min(max(s, 1), time.Duration(maxProbeSecs)))
}

// buildMediaMessage fills the proto the way WhatsApp clients do: URL,
// DirectPath, MediaKey, FileEncSHA256, FileSHA256, FileLength (and the
// media key time) from the upload; Mimetype; Caption (image/video/document
// only, nil when blank); JPEGThumbnail; Width/Height; Seconds; PTT (voice);
// GifPlayback (+ GifAttribution none); StreamingSidecar (video); FileName
// and Title (documents); IsAnimated (stickers); ContextInfo (quote +
// mentions). Pure.
func buildMediaMessage(p preparedUpload, up whatsmeow.UploadResponse, caption string, ci *waE2E.ContextInfo, att model.Attachment) *waE2E.Message {
	var capt *string
	if captionKind(p.Kind) && strings.TrimSpace(caption) != "" {
		capt = proto.String(caption)
	}
	var thumb []byte
	if len(p.Thumb) > 0 {
		thumb = p.Thumb
	}
	url, dp, fl := proto.String(up.URL), proto.String(up.DirectPath), proto.Uint64(up.FileLength)
	ts := proto.Int64(time.Now().Unix())
	mime := proto.String(p.Mime)
	w, h := proto.Uint32(uint32(max(p.Width, 0))), proto.Uint32(uint32(max(p.Height, 0)))
	if p.Width <= 0 || p.Height <= 0 {
		w, h = nil, nil
	}
	msg := &waE2E.Message{}
	switch p.Kind {
	case model.KindImage:
		msg.ImageMessage = &waE2E.ImageMessage{URL: url, DirectPath: dp, MediaKey: up.MediaKey, FileEncSHA256: up.FileEncSHA256,
			FileSHA256: up.FileSHA256, FileLength: fl, MediaKeyTimestamp: ts, Mimetype: mime, Caption: capt,
			JPEGThumbnail: thumb, Width: w, Height: h, ContextInfo: ci}
	case model.KindVideo:
		v := &waE2E.VideoMessage{URL: url, DirectPath: dp, MediaKey: up.MediaKey, FileEncSHA256: up.FileEncSHA256,
			FileSHA256: up.FileSHA256, FileLength: fl, MediaKeyTimestamp: ts, Mimetype: mime, Caption: capt,
			JPEGThumbnail: thumb, Width: w, Height: h, StreamingSidecar: up.StreamingSidecar, ContextInfo: ci}
		if s := durationSeconds(p.Duration); s > 0 {
			v.Seconds = proto.Uint32(s)
		}
		if att.GIF {
			v.GifPlayback = proto.Bool(true)
			v.GifAttribution = waE2E.VideoMessage_NONE.Enum()
		}
		msg.VideoMessage = v
	case model.KindAudio:
		a := &waE2E.AudioMessage{URL: url, DirectPath: dp, MediaKey: up.MediaKey, FileEncSHA256: up.FileEncSHA256,
			FileSHA256: up.FileSHA256, FileLength: fl, MediaKeyTimestamp: ts, Mimetype: mime, ContextInfo: ci}
		if s := durationSeconds(p.Duration); s > 0 {
			a.Seconds = proto.Uint32(s)
		}
		if att.Voice {
			a.PTT = proto.Bool(true)
		}
		msg.AudioMessage = a
	case model.KindDocument:
		name := p.FileName
		if name == "" {
			name = documentName("", p.Mime)
		}
		msg.DocumentMessage = &waE2E.DocumentMessage{URL: url, DirectPath: dp, MediaKey: up.MediaKey, FileEncSHA256: up.FileEncSHA256,
			FileSHA256: up.FileSHA256, FileLength: fl, MediaKeyTimestamp: ts, Mimetype: mime, Caption: capt,
			FileName: proto.String(name), Title: proto.String(name), JPEGThumbnail: thumb, ContextInfo: ci}
	case model.KindSticker:
		msg.StickerMessage = &waE2E.StickerMessage{URL: url, DirectPath: dp, MediaKey: up.MediaKey, FileEncSHA256: up.FileEncSHA256,
			FileSHA256: up.FileSHA256, FileLength: fl, MediaKeyTimestamp: ts, Mimetype: mime,
			Width: w, Height: h, IsAnimated: proto.Bool(p.Animated), ContextInfo: ci}
	default:
		return nil
	}
	return msg
}
