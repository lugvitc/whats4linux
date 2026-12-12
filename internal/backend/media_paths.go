package backend

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	maxFileNameBytes = 255 // longest name written on Linux file systems
	maxSafeExtBytes  = 8   // a document's own extension is kept up to this length
)

// extraMediaExts adds the media types mediaExtension does not know.
var extraMediaExts = map[string]string{
	"audio/wav": ".wav", "audio/x-wav": ".wav", "audio/wave": ".wav", "audio/vnd.wave": ".wav",
	"audio/webm": ".weba", "video/webm": ".webm", "video/quicktime": ".mov", "audio/amr": ".amr",
	"audio/opus": ".opus", "audio/flac": ".flac", "text/plain": ".txt", "application/zip": ".zip",
	"video/x-matroska": ".mkv",
}

// inertDocExts are the document extensions a cached file may keep: inert
// document, archive, image, audio and video types a desktop shows rather
// than runs. The UI's open guard (internal/ui/gtk openguard.go
// safeOpenExts) uses the same list minus ".md": markdown stays ".md" in
// the cache, but the UI never launches it (default markdown handlers
// render raw HTML), it saves it to Downloads instead. Any other document
// extension (.exe, .desktop, .jnlp, .hta, .deb, .svg, …) is replaced by
// the mime type's extension, which is always one of these or ".bin". The
// user-facing save name keeps the original.
var inertDocExts = map[string]bool{
	".pdf": true, ".doc": true, ".docx": true, ".odt": true, ".rtf": true, ".xls": true, ".xlsx": true,
	".ods": true, ".csv": true, ".ppt": true, ".pptx": true, ".odp": true, ".txt": true, ".md": true,
	".log": true, ".epub": true,
	".zip": true, ".7z": true, ".tar": true, ".gz": true, ".tgz": true, ".xz": true, ".bz2": true,
	".zst": true, ".rar": true,
	".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".webp": true, ".bmp": true, ".tif": true,
	".tiff": true, ".heic": true, ".heif": true, ".avif": true,
	".mp3": true, ".m4a": true, ".aac": true, ".ogg": true, ".oga": true, ".opus": true, ".wav": true,
	".flac": true, ".amr": true, ".weba": true,
	".mp4": true, ".m4v": true, ".mov": true, ".mkv": true, ".webm": true, ".avi": true, ".3gp": true,
}

// mimeExt is the cache/save extension for any media mime type (".bin" when
// unknown). Pure.
func mimeExt(mime string) string {
	base := strings.ToLower(strings.TrimSpace(mime))
	if i := strings.IndexByte(base, ';'); i >= 0 {
		base = strings.TrimSpace(base[:i])
	}
	if ext, ok := extraMediaExts[base]; ok {
		return ext
	}
	return mediaExtension(base)
}

// safeExt returns name's extension (lower case, with the dot) when it is 1 to
// 8 ASCII letters or digits, else "". Pure.
func safeExt(name string) string {
	i := strings.LastIndexByte(name, '.')
	if i < 0 || i == len(name)-1 || len(name)-i-1 > maxSafeExtBytes {
		return ""
	}
	ext := name[i+1:]
	for j := 0; j < len(ext); j++ {
		c := ext[j]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			return ""
		}
	}
	return "." + strings.ToLower(ext)
}

// mediaFileExt is a safe extension for a cached download: the document's own
// extension when it is an inert type (inertDocExts, so a launcher picks the
// right application), else the extension of mime (".bin" when unknown).
// Pure.
func mediaFileExt(mime, fileName string) string {
	if ext := safeExt(fileName); inertDocExts[ext] {
		return ext
	}
	return mimeExt(mime)
}

// mediaCachePath is <cache>/media/<hex(fileSHA256)><ext>: downloads are
// content-addressed by the plaintext hash whatsmeow verifies, so forwarded
// copies share one file. ok is false when the hash is not 32 bytes (no
// stable content name; see mediaKeyedPath). Pure (no I/O).
func (b *Backend) mediaCachePath(fileSHA256 []byte, mime, fileName string) (path string, ok bool) {
	if len(fileSHA256) != sha256.Size || b.paths.media == "" {
		return "", false
	}
	return filepath.Join(b.paths.media, hex.EncodeToString(fileSHA256)+mediaFileExt(mime, fileName)), true
}

// mediaKeyedPath names the download of a message whose media has no usable
// hash: <cache>/media/k-<hex(sha256(chatID NUL messageID))><ext>. Pure.
func (b *Backend) mediaKeyedPath(chatID, messageID, mime, fileName string) string {
	return filepath.Join(b.paths.media, "k-"+messageKeyHash(chatID, messageID)+mediaFileExt(mime, fileName))
}

// mediaPathFor is the cache path of a message's download: content-addressed
// when the hash is known, keyed by the message otherwise. Pure.
func (b *Backend) mediaPathFor(chatID, messageID string, fileSHA256 []byte, mime, fileName string) string {
	if p, ok := b.mediaCachePath(fileSHA256, mime, fileName); ok {
		return p
	}
	return b.mediaKeyedPath(chatID, messageID, mime, fileName)
}

// thumbCachePath is <cache>/thumbs/<hex(sha256(chatID NUL messageID))>.jpg,
// the thumbnail file of one message. Pure.
func (b *Backend) thumbCachePath(chatID, messageID string) string {
	return filepath.Join(b.paths.thumbs, messageKeyHash(chatID, messageID)+thumbnailExt)
}

func messageKeyHash(chatID, messageID string) string {
	sum := sha256.Sum256([]byte(chatID + "\x00" + messageID))
	return hex.EncodeToString(sum[:])
}

// mediaDownloadName suggests a save name: the stored document name (its last
// path element), else "<sanitised message ID><ext>". The result has no path
// separators, control characters or leading dots, is valid UTF-8 and is at
// most 255 bytes with the extension kept (cut on a rune boundary). Pure.
func mediaDownloadName(messageID, mime, storedName string) string {
	if name := sanitizeName(lastElem(storedName)); name != "" {
		return capName(name)
	}
	ext := mimeExt(mime)
	id := sanitizeName(messageID)
	if id == "" {
		id = "media"
	}
	return capName(id + ext)
}

// lastElem is the part after the last '/' or '\'.
func lastElem(name string) string {
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		return name[i+1:]
	}
	return name
}

// sanitizeName maps separators, control and reserved characters to '_',
// repairs invalid UTF-8 and trims leading dots and surrounding spaces.
func sanitizeName(name string) string {
	name = strings.ToValidUTF8(name, "_")
	name = strings.Map(func(r rune) rune {
		// Format characters (bidi overrides and isolates U+202A-202E and
		// U+2066-2069, marks U+200E/F, ...) and line/paragraph separators
		// could disguise the name or its extension.
		if r < 32 || r == 127 || unicode.IsControl(r) || r == unicode.ReplacementChar ||
			unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029' {
			return '_'
		}
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|':
			return '_'
		}
		return r
	}, name)
	name = strings.TrimSpace(name)
	name = strings.TrimLeft(name, ".")
	return strings.TrimSpace(name)
}

// capName cuts name to maxFileNameBytes, keeping a short extension.
func capName(name string) string {
	if len(name) <= maxFileNameBytes {
		return name
	}
	ext := ""
	if e := filepath.Ext(name); len(e) <= 16 && utf8.ValidString(e) {
		ext = e
	}
	stem := name[:len(name)-len(ext)]
	limit := maxFileNameBytes - len(ext)
	for limit > 0 && !utf8.RuneStart(stem[limit]) {
		limit--
	}
	return stem[:limit] + ext
}
