package gtkui

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// Pure helpers of the attachment flow (M4 Task 7): classification,
// sniffing, the outbox for pasted images, PNG encoding of clipboard
// pixels and the per-chat staged-attachment state machine. Nothing here
// touches GTK; every function doing file I/O runs off the main thread.

// maxAttachBytes is the backend's maxUploadBytes.
const maxAttachBytes = 100 << 20

// maxPastePixels caps a pasted/dropped picture: the texture is downloaded
// on the main thread (4 bytes a pixel, plus a Go copy and the PNG
// encoder's), so the cap is 8K UHD (7680×4320, ~33 MP, ~133 MB a copy)
// rather than the decoder's 50 MP. Larger pictures are sent from a file.
const maxPastePixels = 7680 * 4320

// sniffBytes is how much of a file sniffFile reads.
const sniffBytes = 512

// Attachment errors (user-facing through attachErrorText).
var (
	errAttachFolder     = errors.New("attach: a folder")
	errAttachNotFile    = errors.New("attach: not a regular file")
	errAttachEmpty      = errors.New("attach: empty file")
	errAttachTooBig     = errors.New("attach: larger than 100 MB")
	errAttachUnreadable = errors.New("attach: unreadable")
	errAttachNotLocal   = errors.New("attach: not a local file")
	errAttachTooLarge   = errors.New("attach: picture too large")
)

// attachErrorText is the toast for an attachment error.
func attachErrorText(err error) string {
	switch {
	case errors.Is(err, errAttachFolder):
		return i18n.T("Folders can't be sent")
	case errors.Is(err, errAttachNotFile):
		return i18n.T("Only regular files can be sent")
	case errors.Is(err, errAttachEmpty):
		return i18n.T("The file is empty")
	case errors.Is(err, errAttachTooBig):
		return i18n.T("Files larger than 100 MB can't be sent")
	case errors.Is(err, errAttachNotLocal):
		return i18n.T("Only local files can be attached")
	case errors.Is(err, errAttachTooLarge):
		return i18n.T("The picture is too large")
	default:
		return i18n.T("The file can't be read")
	}
}

// mimeBaseOf is the lower-cased type/subtype of m ("" when malformed).
func mimeBaseOf(m string) string {
	base, _, _ := strings.Cut(m, ";")
	base = strings.ToLower(strings.TrimSpace(base))
	if t, s, ok := strings.Cut(base, "/"); !ok || t == "" || s == "" {
		return ""
	}
	return base
}

// classifyAttachment maps a detected mime to the kind React picks
// (image/* → image, video/mp4|3gpp → video, other video/* → document,
// audio/* → audio, else document). WebP stays an image; the preview
// card toggles it to a sticker.
func classifyAttachment(m string) model.MessageKind {
	base := mimeBaseOf(m)
	switch {
	case strings.HasPrefix(base, "image/"):
		return model.KindImage
	case base == "video/mp4" || base == "video/3gpp":
		return model.KindVideo
	case strings.HasPrefix(base, "audio/"):
		return model.KindAudio
	default:
		return model.KindDocument
	}
}

// canToggleSticker reports whether a file of mime m may be sent as a
// sticker (React "Send as sticker": image/webp only).
func canToggleSticker(m string) bool { return mimeBaseOf(m) == "image/webp" }

// attachOpen opens a file for sniffing without blocking on a FIFO
// swapped in after the Stat (a seam for tests).
var attachOpen = func(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
}

// sniffFile reads ≤ 512 bytes of path (symlinks followed) and returns
// its mime and size; directories, non-regular files, 0 bytes and more
// than maxAttachBytes are refused with the attach errors. Off the main
// thread.
func sniffFile(path string) (string, int64, error) {
	if path == "" {
		return "", 0, errAttachNotLocal
	}
	st, err := os.Stat(path)
	if err != nil {
		return "", 0, fmt.Errorf("%w: %w", errAttachUnreadable, err)
	}
	switch {
	case st.IsDir():
		return "", 0, errAttachFolder
	case !st.Mode().IsRegular():
		return "", 0, errAttachNotFile
	case st.Size() == 0:
		return "", 0, errAttachEmpty
	case st.Size() > maxAttachBytes:
		return "", 0, errAttachTooBig
	}
	f, err := attachOpen(path)
	if err != nil {
		return "", 0, fmt.Errorf("%w: %w", errAttachUnreadable, err)
	}
	defer f.Close()
	fst, err := f.Stat()
	if err != nil || !fst.Mode().IsRegular() || !os.SameFile(st, fst) {
		return "", 0, errAttachNotFile // swapped after the Stat
	}
	head := make([]byte, sniffBytes)
	n, err := io.ReadFull(f, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return "", 0, fmt.Errorf("%w: %w", errAttachUnreadable, err)
	}
	if n == 0 {
		return "", 0, errAttachEmpty
	}
	return sniffMime(head[:n], path), fst.Size(), nil
}

// sniffMime is the content type of head, refined by the name's extension
// when the content is generic (octet-stream, text, zip containers).
func sniffMime(head []byte, name string) string {
	m := mimeBaseOf(http.DetectContentType(head))
	if len(head) >= 12 && string(head[4:8]) == "ftyp" && strings.HasPrefix(string(head[8:12]), "3g") {
		return "video/3gpp"
	}
	switch m {
	case "application/ogg":
		return "audio/ogg"
	case "audio/wave":
		return "audio/wav"
	case "application/octet-stream", "text/plain", "application/zip":
		if byExt := mimeBaseOf(mime.TypeByExtension(strings.ToLower(filepath.Ext(name)))); byExt != "" {
			return byExt
		}
	}
	return m
}

// attachCandidate is a file that passed sniffFile.
type attachCandidate struct {
	Path, Mime string
	Size       int64
}

// pickFirstAttachable sniffs paths in order and returns the first that
// can be attached; err is the first path's error when none can ("" paths
// count as non-local). Off the main thread.
func pickFirstAttachable(paths []string) (attachCandidate, error) {
	var first error
	for _, p := range paths {
		m, size, err := sniffFile(p)
		if err == nil {
			return attachCandidate{Path: p, Mime: m, Size: size}, nil
		}
		if first == nil {
			first = err
		}
	}
	if first == nil {
		first = errAttachNotLocal
	}
	return attachCandidate{}, first
}

// attachCacheDir is the user cache root (a seam for tests).
var attachCacheDir = os.UserCacheDir

// outboxPath is $XDG_CACHE_HOME/whats4linux/outbox (not created).
func outboxPath() (string, error) {
	cache, err := attachCacheDir()
	if err != nil {
		return "", fmt.Errorf("outbox: %w", err)
	}
	if cache == "" {
		return "", errors.New("outbox: no cache directory")
	}
	return filepath.Join(cache, "whats4linux", "outbox"), nil
}

// outboxDir is outboxPath, created 0700; a symlink or non-directory there
// is refused.
func outboxDir() (string, error) {
	dir, err := outboxPath()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return "", fmt.Errorf("outbox: %w", err)
	}
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", fmt.Errorf("outbox: %w", err)
	}
	st, err := os.Lstat(dir)
	if err != nil {
		return "", fmt.Errorf("outbox: %w", err)
	}
	if !st.IsDir() {
		return "", fmt.Errorf("outbox: %s is not a directory", dir)
	}
	if st.Mode().Perm() != 0o700 {
		if err := os.Chmod(dir, 0o700); err != nil {
			return "", fmt.Errorf("outbox: %w", err)
		}
	}
	return dir, nil
}

// outboxExt accepts the extensions writeOutbox uses.
var outboxExt = regexp.MustCompile(`^\.[a-z0-9]{1,8}$`)

// outboxCreate creates a new outbox file (a seam for tests).
var outboxCreate = func(p string) (*os.File, error) {
	return os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
}

// outboxPrefix starts every outbox file name.
const outboxPrefix = "paste-"

// writeOutbox writes data to a new 0600 file paste-<random><ext> in the
// outbox, never following symlinks, and returns its path.
func writeOutbox(data []byte, ext string) (string, error) {
	if !outboxExt.MatchString(ext) {
		return "", fmt.Errorf("outbox: bad extension %q", ext)
	}
	dir, err := outboxDir()
	if err != nil {
		return "", err
	}
	var rnd [12]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return "", fmt.Errorf("outbox: %w", err)
	}
	p := filepath.Join(dir, outboxPrefix+hex.EncodeToString(rnd[:])+ext)
	f, err := outboxCreate(p)
	if err != nil {
		return "", fmt.Errorf("outbox: %w", err)
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(p)
		return "", fmt.Errorf("outbox: %w", err)
	}
	if err := f.Close(); err != nil {
		os.Remove(p)
		return "", fmt.Errorf("outbox: %w", err)
	}
	return p, nil
}

// purgeOutbox removes regular files in dir last modified before
// now-olderThan; other entries are skipped. A missing dir is fine; a
// symlinked one is refused.
func purgeOutbox(dir string, olderThan time.Duration, now time.Time) error {
	st, err := os.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return fmt.Errorf("outbox: %s is not a directory", dir)
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	cut := now.Add(-olderThan)
	var errs []error
	for _, e := range ents {
		if !e.Type().IsRegular() {
			continue
		}
		info, err := e.Info()
		if err != nil || !info.ModTime().Before(cut) {
			continue
		}
		if err := os.Remove(filepath.Join(dir, e.Name())); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// isOutboxFile reports whether p is a file writeOutbox made (removing a
// staged temp file never touches anything else).
func isOutboxFile(p string) bool {
	if p == "" || !strings.HasPrefix(filepath.Base(p), outboxPrefix) {
		return false
	}
	dir, err := outboxPath()
	return err == nil && filepath.Dir(filepath.Clean(p)) == dir
}

// encodeTexturePNG converts a GdkTextureDownloader buffer (R8G8B8A8
// premultiplied, rows stride bytes apart) to PNG bytes; pictures over
// maxPastePixels and short buffers are refused.
func encodeTexturePNG(w, h, stride int, pix []byte) ([]byte, error) {
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("texture: bad size %d×%d", w, h)
	}
	if int64(w)*int64(h) > maxPastePixels {
		return nil, fmt.Errorf("%w: %d×%d", errAttachTooLarge, w, h)
	}
	row := 4 * w
	if stride < row {
		return nil, fmt.Errorf("texture: stride %d < %d", stride, row)
	}
	if need := int64(stride)*int64(h-1) + int64(row); int64(len(pix)) < need {
		return nil, fmt.Errorf("texture: %d bytes, need %d", len(pix), need)
	}
	// image.RGBA is alpha-premultiplied like the download.
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		copy(img.Pix[y*img.Stride:y*img.Stride+row], pix[y*stride:y*stride+row])
	}
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// stagedItem is an attachment waiting in the preview card.
type stagedItem struct {
	Att  model.Attachment
	Temp bool   // Att.Path is an outbox file (deleted when dropped or sent)
	Name string // shown name
	Size int64
}

// attachPhase is the state of one chat's staged attachment.
type attachPhase int

const (
	attachEmpty attachPhase = iota
	attachStaged
	attachSending
)

// attachState is the staged-attachment state machine of one chat:
// Empty → Staged → Sending → (Empty on success | Staged on failure);
// Stage (replace) and Remove from Staged drop the old item. Every
// returned dropTemp is a temp file to delete, reported exactly once.
type attachState struct {
	phase attachPhase
	item  stagedItem
}

// tempOf is it's temp path ("" when it is the user's own file).
func tempOf(it stagedItem) string {
	if it.Temp {
		return it.Att.Path
	}
	return ""
}

// Stage stages it, replacing a staged item (whose temp file is returned).
// While sending nothing changes: ok is false and it's own temp file is
// returned for deletion.
func (s *attachState) Stage(it stagedItem) (dropTemp string, ok bool) {
	if s.phase == attachSending {
		return tempOf(it), false
	}
	if s.phase == attachStaged && tempOf(s.item) != it.Att.Path {
		dropTemp = tempOf(s.item)
	}
	s.phase, s.item = attachStaged, it
	return dropTemp, true
}

// Remove drops the staged item (not while sending).
func (s *attachState) Remove() (dropTemp string) {
	if s.phase != attachStaged {
		return ""
	}
	dropTemp = tempOf(s.item)
	s.phase, s.item = attachEmpty, stagedItem{}
	return dropTemp
}

// SetKind switches the staged item's kind (sticker toggle, "send as
// document"); false when nothing is staged.
func (s *attachState) SetKind(k model.MessageKind) bool {
	if s.phase != attachStaged {
		return false
	}
	s.item.Att.Kind = k
	if k == model.KindDocument && s.item.Att.FileName == "" {
		s.item.Att.FileName = s.item.Name
	}
	return true
}

// BeginSend moves a staged item to Sending and returns it with caption.
func (s *attachState) BeginSend(caption string) (model.Attachment, bool) {
	if s.phase != attachStaged {
		return model.Attachment{}, false
	}
	s.phase = attachSending
	att := s.item.Att
	att.Caption = caption
	return att, true
}

// Finish ends a send: success empties the state (the temp file is
// returned), failure keeps the item staged.
func (s *attachState) Finish(ok bool) (dropTemp string) {
	if s.phase != attachSending {
		return ""
	}
	if !ok {
		s.phase = attachStaged
		return ""
	}
	dropTemp = tempOf(s.item)
	s.phase, s.item = attachEmpty, stagedItem{}
	return dropTemp
}

// Staged returns the item (staged or being sent).
func (s *attachState) Staged() (stagedItem, bool) {
	return s.item, s.phase != attachEmpty
}

// Sending reports whether the item is being sent.
func (s *attachState) Sending() bool { return s.phase == attachSending }

// kindEmoji is React's FILE_TYPE_ICONS.
func kindEmoji(k model.MessageKind) string {
	switch k {
	case model.KindImage:
		return "📷"
	case model.KindVideo:
		return "🎥"
	case model.KindAudio:
		return "🎵"
	case model.KindSticker:
		return "🏷️"
	default:
		return "📄"
	}
}

// formatKB is React's `(size / 1024).toFixed(2) KB`.
func formatKB(size int64) string {
	return fmt.Sprintf("%.2f KB", float64(max(size, 0))/1024)
}

// attachDisplayName is a safe one-line name for the card: the base name
// with control and format characters (bidi overrides and isolates,
// zero-width space, BOM, soft hyphen; Unicode Cc/Cf except ZWNJ and ZWJ,
// which Persian/Indic names and emoji sequences need) and the line
// and paragraph separators replaced, at most 255 bytes with the
// extension kept (the stem is cut on a rune boundary).
func attachDisplayName(path string) string {
	name := filepath.Base(path)
	if name == "." || name == string(filepath.Separator) {
		name = ""
	}
	name = strings.Map(func(r rune) rune {
		if r == '\u200c' || r == '\u200d' { // ZWNJ (Persian, Indic), ZWJ (emoji sequences): kept
			return r
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029' {
			return '�'
		}
		return r
	}, strings.ToValidUTF8(name, "�"))
	if len(name) <= maxNameBytes {
		return name
	}
	ext := filepath.Ext(name)
	if len(ext) >= maxNameBytes/2 || ext == name {
		ext = "" // no usable extension: a plain cut
	}
	stem := name[:len(name)-len(ext)]
	for len(stem)+len(ext) > maxNameBytes {
		_, sz := utf8.DecodeLastRuneInString(stem)
		stem = stem[:len(stem)-sz]
	}
	return stem + ext
}

// maxNameBytes caps a shown file name.
const maxNameBytes = 255
