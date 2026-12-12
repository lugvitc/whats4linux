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
// bytes are the signature of the cache extension's own format
// (headMatches; programHead is a veto). Content-sniffing handlers open a
// file by what it holds, so a ".docx" holding HTML or a ".pdf" holding
// PostScript is not opened. Pure.
func safeToOpen(fileName, cachePath, mime string, head []byte) bool {
	if fileName != "" && !safeOpenExt(fileName) {
		return false
	}
	return safeOpenExt(cachePath) && safeOpenMime(mime) && !programHead(head) &&
		headMatches(strings.ToLower(filepath.Ext(lastPathElem(cachePath))), head)
}

// headMatches reports whether head starts like a file of extension ext
// (lower case, with the dot). Only the text types accept text, and not
// text that is PostScript ("%!") or another type's signature. Pure.
func headMatches(ext string, head []byte) bool {
	h := string(head)
	switch ext {
	case ".pdf":
		return strings.HasPrefix(h, "%PDF-")
	case ".rtf":
		return strings.HasPrefix(h, "{\\rtf")
	case ".doc", ".xls", ".ppt":
		return strings.HasPrefix(h, oleMagic)
	case ".docx":
		return ooxmlZip(head, "word/")
	case ".xlsx":
		return ooxmlZip(head, "xl/")
	case ".pptx":
		return ooxmlZip(head, "ppt/")
	case ".odt":
		return zipMimetype(head, "application/vnd.oasis.opendocument.text")
	case ".ods":
		return zipMimetype(head, "application/vnd.oasis.opendocument.spreadsheet")
	case ".odp":
		return zipMimetype(head, "application/vnd.oasis.opendocument.presentation")
	case ".epub":
		return zipMimetype(head, "application/epub+zip")
	case ".zip":
		// A local file header, or the 22-byte end record of an empty zip.
		return strings.HasPrefix(h, "PK\x03\x04") || len(h) == 22 && strings.HasPrefix(h, "PK\x05\x06")
	case ".7z":
		return strings.HasPrefix(h, "7z\xbc\xaf\x27\x1c")
	case ".rar":
		return strings.HasPrefix(h, "Rar!\x1a\x07\x00") || strings.HasPrefix(h, "Rar!\x1a\x07\x01\x00")
	case ".gz", ".tgz":
		return strings.HasPrefix(h, "\x1f\x8b\x08") // deflate
	case ".xz":
		return strings.HasPrefix(h, "\xfd7zXZ\x00")
	case ".bz2":
		return len(h) >= 10 && strings.HasPrefix(h, "BZh") && h[3] >= '1' && h[3] <= '9' &&
			(h[4:10] == "1AY&SY" || h[4:10] == "\x17rE8P\x90")
	case ".zst":
		return strings.HasPrefix(h, "\x28\xb5\x2f\xfd")
	case ".tar":
		return len(h) >= 263 && (h[257:263] == "ustar\x00" || h[257:263] == "ustar ")
	case ".jpg", ".jpeg":
		return strings.HasPrefix(h, "\xff\xd8\xff")
	case ".png":
		return strings.HasPrefix(h, "\x89PNG\r\n\x1a\n\x00\x00\x00\x0dIHDR")
	case ".gif":
		return strings.HasPrefix(h, "GIF87a") || strings.HasPrefix(h, "GIF89a")
	case ".webp":
		return riffForm(head, "WEBP")
	case ".bmp":
		return bmpHeader(head)
	case ".tif", ".tiff":
		return strings.HasPrefix(h, "II*\x00") || strings.HasPrefix(h, "MM\x00*")
	case ".heic", ".heif", ".avif", ".mp4", ".m4v", ".m4a", ".3gp":
		return isoBMFF(head, false)
	case ".mov":
		return isoBMFF(head, true)
	case ".mkv", ".webm", ".weba":
		return strings.HasPrefix(h, "\x1a\x45\xdf\xa3")
	case ".ogg", ".oga", ".opus":
		return strings.HasPrefix(h, "OggS\x00")
	case ".flac":
		return strings.HasPrefix(h, "fLaC")
	case ".wav":
		return riffForm(head, "WAVE")
	case ".avi":
		return riffForm(head, "AVI ")
	case ".amr":
		return strings.HasPrefix(h, amrMagic) || strings.HasPrefix(h, amrWBMagic)
	case ".mp3":
		return id3Header(head) || mpegAudioFrame(head)
	case ".aac":
		return id3Header(head) || adtsFrame(head)
	case ".txt", ".md", ".log", ".csv":
		if !textHead(head) {
			return false
		}
		if strings.HasPrefix(h, "\xff\xfe") || strings.HasPrefix(h, "\xfe\xff") {
			return true // UTF-16 (its byte order mark is also an MPEG frame sync)
		}
		return !strings.HasPrefix(h, "%!") && !otherSignature(head)
	}
	return false
}

// textExts are the allowlisted types that hold text.
var textExts = setOf(".txt", ".md", ".log", ".csv")

// otherSignature reports text that is also another allowlisted format's
// signature (a PDF or RTF that only looks like text): a sniffing handler
// would open it as that format.
func otherSignature(head []byte) bool {
	for ext := range safeOpenExts {
		if !textExts[ext] && headMatches(ext, head) {
			return true
		}
	}
	return false
}

const (
	oleMagic   = "\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1" // OLE2 (.doc .xls .ppt)
	amrMagic   = "#!AMR\n"
	amrWBMagic = "#!AMR-WB\n"
)

// zipFirstEntry is the name and stored data of a zip's first member
// (data is nil unless the member is stored uncompressed). ok is false when
// head is not a zip local file header.
func zipFirstEntry(head []byte) (name string, data []byte, ok bool) {
	if len(head) < 30 || string(head[:4]) != "PK\x03\x04" {
		return "", nil, false
	}
	n := int(binary.LittleEndian.Uint16(head[26:28]))
	extra := int(binary.LittleEndian.Uint16(head[28:30]))
	if 30+n > len(head) {
		return "", nil, false
	}
	name = string(head[30 : 30+n])
	if method := binary.LittleEndian.Uint16(head[8:10]); method == 0 {
		size := int(binary.LittleEndian.Uint32(head[18:22]))
		if start := 30 + n + extra; start+size <= len(head) {
			data = head[start : start+size]
		}
	}
	return name, data, true
}

// ooxmlZip: an Office Open XML package (its first member is the content
// types part, the package relationships, the properties or the
// application's own folder).
func ooxmlZip(head []byte, appDir string) bool {
	name, _, ok := zipFirstEntry(head)
	return ok && (name == "[Content_Types].xml" || strings.HasPrefix(name, "_rels/") ||
		strings.HasPrefix(name, "docProps/") || strings.HasPrefix(name, appDir))
}

// zipMimetype: an ODF or EPUB package, whose first member is the stored
// "mimetype" file holding want.
func zipMimetype(head []byte, want string) bool {
	name, data, ok := zipFirstEntry(head)
	return ok && name == "mimetype" && string(data) == want
}

func riffForm(head []byte, form string) bool {
	return len(head) >= 12 && string(head[:4]) == "RIFF" && string(head[8:12]) == form
}

// bmpHeader: "BM", zero reserved fields, a known DIB header size and a
// pixel data offset past the headers.
func bmpHeader(head []byte) bool {
	if len(head) < 18 || string(head[:2]) != "BM" || binary.LittleEndian.Uint32(head[6:10]) != 0 {
		return false
	}
	dib := binary.LittleEndian.Uint32(head[14:18])
	switch dib {
	case 12, 40, 52, 56, 64, 108, 124:
	default:
		return false
	}
	off := binary.LittleEndian.Uint32(head[10:14])
	return off >= 14+dib && off < 1<<26
}

// isoBMFF: an ISO base media file (MP4, MOV, M4A, 3GP, HEIF, AVIF): a
// first box of plausible size, "ftyp" with a printable brand. QuickTime
// files may instead start with another top-level atom (qt).
func isoBMFF(head []byte, qt bool) bool {
	if len(head) < 12 {
		return false
	}
	size := binary.BigEndian.Uint32(head[:4])
	switch typ := string(head[4:8]); {
	case typ == "ftyp":
		if size < 16 || size > 4096 {
			return false
		}
		for _, c := range head[8:12] {
			if c < 0x20 || c > 0x7e {
				return false
			}
		}
		return true
	case qt && (typ == "moov" || typ == "mdat" || typ == "wide" || typ == "free" || typ == "skip"):
		return size == 1 || size >= 8
	}
	return false
}

// id3Header: an ID3v2 tag (version 2 to 4, sizes are syncsafe).
func id3Header(head []byte) bool {
	if len(head) < 10 || string(head[:3]) != "ID3" || head[3] < 2 || head[3] > 4 || head[4] == 0xff {
		return false
	}
	for _, b := range head[6:10] {
		if b&0x80 != 0 {
			return false
		}
	}
	return true
}

// mpegAudioFrame: an MPEG audio frame header with a valid version, layer,
// bitrate and sample rate.
func mpegAudioFrame(head []byte) bool {
	if len(head) < 4 || head[0] != 0xff || head[1]&0xe0 != 0xe0 {
		return false
	}
	version, layer := (head[1]>>3)&3, (head[1]>>1)&3
	bitrate, rate := head[2]>>4, (head[2]>>2)&3
	return version != 1 && layer != 0 && bitrate != 0 && bitrate != 15 && rate != 3
}

// adtsFrame: an AAC ADTS frame header (layer 0, a valid sample rate).
func adtsFrame(head []byte) bool {
	return len(head) >= 7 && head[0] == 0xff && head[1]&0xf6 == 0xf0 && (head[2]>>2)&0x0f < 13
}

// textHead: UTF-8 (optionally with a byte order mark) without NULs or
// other C0 controls except tab, CR, LF and form feed, or UTF-16 with a
// byte order mark whose code units decode the same way; a sequence cut at
// the end of the head is fine. Empty counts as text.
func textHead(head []byte) bool {
	switch {
	case bytes.HasPrefix(head, []byte{0xff, 0xfe}):
		return utf16Text(head[2:], binary.LittleEndian)
	case bytes.HasPrefix(head, []byte{0xfe, 0xff}):
		return utf16Text(head[2:], binary.BigEndian)
	}
	head = bytes.TrimPrefix(head, []byte("\xef\xbb\xbf"))
	for i := len(head) - 1; i >= 0 && i >= len(head)-utf8.UTFMax; i-- {
		if utf8.RuneStart(head[i]) {
			if !utf8.FullRune(head[i:]) {
				head = head[:i]
			}
			break
		}
	}
	if !utf8.Valid(head) {
		return false
	}
	for _, c := range head {
		if !textByte(rune(c)) {
			return false
		}
	}
	return true
}

func textByte(r rune) bool { return r >= 0x20 || r == '\t' || r == '\n' || r == '\r' || r == '\f' }

// utf16Text checks UTF-16 code units: paired surrogates, no controls.
func utf16Text(b []byte, order binary.ByteOrder) bool {
	units := make([]uint16, 0, len(b)/2)
	for i := 0; i+1 < len(b); i += 2 {
		units = append(units, order.Uint16(b[i:]))
	}
	for i := 0; i < len(units); i++ {
		u := units[i]
		switch {
		case u >= 0xd800 && u < 0xdc00: // high surrogate
			if i+1 == len(units) {
				return true // cut at the end of the head
			}
			if units[i+1] < 0xdc00 || units[i+1] >= 0xe000 {
				return false
			}
			i++
		case u >= 0xdc00 && u < 0xe000:
			return false
		case !textByte(rune(u)):
			return false
		}
	}
	return true
}

// programHead reports program-like content: ELF, PE ("MZ"), Mach-O or a
// Java class, a "#!" script (not exactly the AMR audio headers), a desktop or KDE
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
	case strings.HasPrefix(h, "#!") && !strings.HasPrefix(h, amrMagic) && !strings.HasPrefix(h, amrWBMagic):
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
// desktop: documents, the gallery's Docs tab, and the lightbox, player and
// video bubble (through launchMediaFile). Signature kept stable for those
// callers:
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
