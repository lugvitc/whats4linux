package gtkui

import (
	"bytes"
	"encoding/binary"
	"errors"
	"log"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// The open guard (R-M4-7). A received file is handed to the desktop's
// default application only when it is plainly an inert document, image,
// audio, video or archive; anything else is saved to Downloads instead.
// It is an allowlist: a block-list misses the many handler-run types a
// desktop may have installed (.jnlp with javaws, Wine's .js/.hta/.reg,
// .kdelnk, kitty's .command, package installers, …).

// safeOpenExts are the inert extensions (lower case, with the dot). The
// backend's media cache keeps the same intent (internal/backend
// media_paths.go inertDocExts): a cached file carries one of these or
// ".bin". No .svg/.html (scripts in a browser), no macro formats (.docm).
var safeOpenExts = setOf(
	// documents
	".pdf", ".doc", ".docx", ".odt", ".rtf", ".xls", ".xlsx", ".ods", ".csv",
	".ppt", ".pptx", ".odp", ".txt", ".md", ".log", ".epub",
	// archives (an archive manager shows members, it does not run them)
	".zip", ".7z", ".tar", ".gz", ".tgz", ".xz", ".bz2", ".zst", ".rar",
	// images
	".jpg", ".jpeg", ".png", ".gif", ".webp", ".bmp", ".tif", ".tiff", ".heic", ".heif", ".avif",
	// audio
	".mp3", ".m4a", ".aac", ".ogg", ".oga", ".opus", ".wav", ".flac", ".amr", ".weba",
	// video
	".mp4", ".m4v", ".mov", ".mkv", ".webm", ".avi", ".3gp",
)

// safeOpenMimes are the inert declared media types (lower case, no
// parameters) besides image/* (not SVG), audio/* and video/*. An empty or
// application/octet-stream type claims nothing and is left to the
// extension and content checks.
var safeOpenMimes = setOf(
	"application/pdf", "application/msword", "application/rtf", "text/rtf",
	"application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	"application/vnd.openxmlformats-officedocument.presentationml.presentation",
	"application/vnd.oasis.opendocument.text", "application/vnd.oasis.opendocument.spreadsheet",
	"application/vnd.oasis.opendocument.presentation", "application/vnd.ms-excel",
	"application/vnd.ms-powerpoint", "text/plain", "text/markdown", "text/x-markdown", "text/csv",
	"application/csv", "text/x-log", "application/epub+zip",
	"application/zip", "application/x-zip-compressed", "application/x-7z-compressed",
	"application/x-tar", "application/gzip", "application/x-gzip", "application/x-xz",
	"application/x-bzip2", "application/zstd", "application/x-zstd", "application/vnd.rar",
	"application/x-rar-compressed",
)

func setOf(items ...string) map[string]bool {
	m := make(map[string]bool, len(items))
	for _, s := range items {
		m[s] = true
	}
	return m
}

// safeOpenExt reports whether name's extension (last path element, case
// insensitive) is on the allowlist. Pure.
func safeOpenExt(name string) bool {
	return safeOpenExts[strings.ToLower(filepath.Ext(lastPathElem(name)))]
}

// safeOpenMime reports whether a declared media type is inert (or makes
// no claim). Pure.
func safeOpenMime(mime string) bool {
	base, _, _ := strings.Cut(mime, ";")
	base = strings.ToLower(strings.TrimSpace(base))
	switch {
	case base == "", base == "application/octet-stream", safeOpenMimes[base]:
		return true
	case strings.HasPrefix(base, "image/"):
		return !strings.HasPrefix(base, "image/svg")
	case strings.HasPrefix(base, "audio/"), strings.HasPrefix(base, "video/"):
		return true
	}
	return false
}

// safeToOpen reports whether a received file may be launched (R-M4-7):
// the cached file and the message's file name both carry an allowlisted
// extension (media sent without a name, such as a photo or a voice note,
// has only the cache's), the declared media type is inert, and the first
// bytes look like an inert format (programHead is a veto). Pure.
func safeToOpen(fileName, cachePath, mime string, head []byte) bool {
	if fileName != "" && !safeOpenExt(fileName) {
		return false
	}
	return safeOpenExt(cachePath) && safeOpenMime(mime) && inertHead(head)
}

// inertHead reports content that starts like an allowlisted format: a
// known document, archive, image, audio or video signature, or text.
// Program-like content (programHead) never is. Pure.
func inertHead(head []byte) bool {
	if programHead(head) {
		return false
	}
	return knownInertSignature(head) || textHead(head)
}

// magic is a signature at an offset.
type magic struct {
	off int
	sig string
}

var inertMagics = []magic{
	{0, "%PDF-"}, {0, "{\\rtf"},
	{0, "\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1"}, // OLE (.doc .xls .ppt)
	{0, "PK\x03\x04"}, {0, "PK\x05\x06"},    // zip, OOXML, ODF, EPUB
	{0, "7z\xbc\xaf\x27\x1c"}, {0, "Rar!\x1a\x07"}, {0, "\x1f\x8b"}, // 7z, rar, gzip
	{0, "\xfd7zXZ\x00"}, {0, "BZh"}, {0, "\x28\xb5\x2f\xfd"}, {257, "ustar"}, // xz, bzip2, zstd, tar
	{0, "\xff\xd8\xff"}, {0, "\x89PNG\r\n\x1a\n"}, {0, "GIF8"}, {0, "BM"},
	{0, "II*\x00"}, {0, "MM\x00*"},
	{4, "ftyp"},             // MP4, MOV, M4A, 3GP, HEIF, AVIF
	{0, "\x1a\x45\xdf\xa3"}, // Matroska, WebM
	{0, "OggS"}, {0, "fLaC"}, {0, "ID3"},
	{0, "#!AMR\n"}, {0, "#!AMR-WB\n"},
}

func knownInertSignature(head []byte) bool {
	for _, m := range inertMagics {
		if len(head) >= m.off+len(m.sig) && string(head[m.off:m.off+len(m.sig)]) == m.sig {
			return true
		}
	}
	if len(head) >= 12 && string(head[:4]) == "RIFF" {
		switch string(head[8:12]) {
		case "WAVE", "AVI ", "WEBP":
			return true
		}
	}
	// MPEG audio frame sync (MP3 without ID3, AAC ADTS).
	return len(head) >= 2 && head[0] == 0xff && head[1]&0xe0 == 0xe0
}

// textHead: valid UTF-8 without NULs (a rune cut at the end of the head
// is fine), or UTF-16 with a byte order mark; empty counts as text.
func textHead(head []byte) bool {
	if bytes.HasPrefix(head, []byte{0xff, 0xfe}) || bytes.HasPrefix(head, []byte{0xfe, 0xff}) {
		return true
	}
	if bytes.IndexByte(head, 0) >= 0 {
		return false
	}
	for i := len(head) - 1; i >= 0 && i >= len(head)-utf8.UTFMax; i-- {
		if utf8.RuneStart(head[i]) {
			if !utf8.FullRune(head[i:]) {
				head = head[:i]
			}
			break
		}
	}
	return utf8.Valid(head)
}

// programHead reports program-like content: ELF, PE ("MZ"), Mach-O or a
// Java class, a "#!" script (not the AMR audio header), a desktop or KDE
// link entry anywhere in the head, or a zip that is a Java or Android
// package. Pure.
func programHead(head []byte) bool {
	h := string(head)
	switch {
	case strings.HasPrefix(h, "\x7fELF"), strings.HasPrefix(h, "MZ"),
		strings.HasPrefix(h, "\xfe\xed\xfa\xce"), strings.HasPrefix(h, "\xfe\xed\xfa\xcf"),
		strings.HasPrefix(h, "\xce\xfa\xed\xfe"), strings.HasPrefix(h, "\xcf\xfa\xed\xfe"),
		strings.HasPrefix(h, "\xca\xfe\xba\xbe"):
		return true
	case strings.HasPrefix(h, "#!") && !strings.HasPrefix(h, "#!AMR"):
		return true
	case strings.Contains(h, "[Desktop Entry]"), strings.Contains(h, "[KDE Desktop Entry]"):
		return true
	}
	return packageZip(head)
}

// packageZip reports a zip whose first member marks a Java (.jar) or
// Android (.apk) package, or whose head names a jar manifest.
func packageZip(head []byte) bool {
	if !bytes.HasPrefix(head, []byte("PK\x03\x04")) {
		return false
	}
	if bytes.Contains(head, []byte("META-INF/MANIFEST.MF")) {
		return true
	}
	if len(head) < 30 {
		return false
	}
	n := int(binary.LittleEndian.Uint16(head[26:28]))
	name := string(head[30:min(len(head), 30+n)])
	return strings.HasPrefix(name, "META-INF/") || name == "AndroidManifest.xml" || name == "classes.dex"
}

// errNotSafeToOpen: the guard saved the file instead of launching it.
var errNotSafeToOpen = errors.New("gtkui: not safe to open")

// checkAndLaunch is the package's one way to hand a received file to the
// desktop (documents, the gallery's Docs tab; the lightbox and player
// should use it too). Signature kept stable for those callers:
//
//   - got must come from FetchMedia (the cached file, LocalPath set);
//   - off the main thread its first bytes are read, then on the main
//     thread safeToOpen(file name of msg, got.LocalPath, got.Mime, head)
//     decides: safe → launchFileFn (GtkFileLauncher, portal when
//     sandboxed); "No app to open <name>" plus the Save as dialog when no
//     handler takes it;
//   - not safe → saved to Downloads ("Saved instead of opening <name>",
//     the save dialog on a name clash); finish then gets the save's
//     result, or errNotSafeToOpen when the backend cannot save;
//   - a read error → "Couldn't open <name>".
//
// finish (never nil) runs last, on the main thread.
func checkAndLaunch(h *Host, chat model.Chat, msg model.Message, got model.Media, finish func(error)) {
	path, post := got.LocalPath, hostPost(h)
	name := mediaDisplayName(msg, "")
	go func() {
		head, err := readHead(path, riskyHeadBytes)
		post(func() {
			if err != nil {
				log.Printf("open document %s/%s: %v", chat.ID, msg.ID, err)
				h.Toast(i18n.Tf("Couldn't open %s", name))
				finish(err)
				return
			}
			if !safeToOpen(mediaFileName(msg), path, got.Mime, head) {
				r, ok := newSaveRequest(h, chat, msg, savedInsteadToast)
				if !ok {
					h.Toast(i18n.Tf("Couldn't open %s", name))
					finish(errNotSafeToOpen)
					return
				}
				r.after = finish
				r.toDownloads()
				return
			}
			launchFileFn(h.Window(), path, func(err error) {
				if err != nil && !dialogDismissed(err) {
					log.Printf("open document %s/%s: %v", chat.ID, msg.ID, err)
					h.Toast(i18n.Tf("No app to open %s", name))
					saveAsMedia(h, chat, msg)
				}
				finish(err)
			})
		})
	}()
}
