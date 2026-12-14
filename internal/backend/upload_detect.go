package backend

import (
	"fmt"
	"mime"
	"net/http"
	"strings"

	"github.com/lugvitc/whats4linux/internal/model"
)

const (
	mimeOctet    = "application/octet-stream"
	mimeOggOpus  = "audio/ogg; codecs=opus"
	sniffMaxHead = 512 // bytes net/http.DetectContentType looks at
)

// extMimes maps file extensions to mime types for files the content sniffer
// cannot tell apart (ZIP-based office files, text formats, raw MPEG audio).
// A fixed table so detection does not depend on the system's mime database.
var extMimes = map[string]string{
	".docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	".xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	".pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
	".odt":  "application/vnd.oasis.opendocument.text",
	".ods":  "application/vnd.oasis.opendocument.spreadsheet",
	".odp":  "application/vnd.oasis.opendocument.presentation",
	".epub": "application/epub+zip",
	".apk":  "application/vnd.android.package-archive",
	".jar":  "application/java-archive",
	".zip":  "application/zip",
	".doc":  "application/msword",
	".xls":  "application/vnd.ms-excel",
	".ppt":  "application/vnd.ms-powerpoint",
	".pdf":  "application/pdf",
	".txt":  "text/plain",
	".csv":  "text/csv",
	".json": "application/json",
	".md":   "text/markdown",
	".mp3":  "audio/mpeg",
	".m4a":  "audio/mp4",
	".aac":  "audio/aac",
	".opus": mimeOggOpus,
	".ogg":  "audio/ogg",
	".mp4":  "video/mp4",
	".3gp":  "video/3gpp",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".png":  "image/png",
	".gif":  "image/gif",
	".webp": "image/webp",
}

// zipExts are the extensions whose files are ZIP containers.
var zipExts = map[string]bool{
	".docx": true, ".xlsx": true, ".pptx": true, ".odt": true, ".ods": true, ".odp": true,
	".epub": true, ".apk": true, ".jar": true, ".zip": true,
}

// detectMime sniffs the first 512 bytes (net/http.DetectContentType plus
// signatures it lacks: WebP, Ogg Opus vs Vorbis, MP4/3GP/M4A ftyp brands,
// PDF, ZIP-based office files by extension) and falls back to the extension,
// then "application/octet-stream". Parameters are dropped except for Ogg
// Opus ("audio/ogg; codecs=opus"). Pure.
func detectMime(head []byte, name string) string {
	if len(head) > sniffMaxHead {
		head = head[:sniffMaxHead]
	}
	ext := safeExt(lastElem(name))
	if m := sniffExtra(head); m != "" {
		return m
	}
	if len(head) == 0 {
		return extMime(ext)
	}
	sniffed := mimeBase(http.DetectContentType(head))
	switch {
	case sniffed == "application/zip":
		if zipExts[ext] {
			return extMimes[ext]
		}
		return sniffed
	case sniffed == mimeOctet || sniffed == "text/plain":
		if m := extMimes[ext]; m != "" && !zipExts[ext] && (sniffed == mimeOctet || isTextMime(m)) {
			return m
		}
	}
	return sniffed
}

// sniffExtra recognises the containers DetectContentType misses or reports
// too coarsely: Ogg (Opus/Vorbis), ISO BMFF brands and WebP. "" otherwise.
func sniffExtra(head []byte) string {
	switch {
	case len(head) >= 4 && string(head[:4]) == "OggS":
		return oggMime(head)
	case len(head) >= 12 && string(head[4:8]) == "ftyp":
		return bmffMime(string(head[8:12]))
	case len(head) >= 12 && string(head[:4]) == "RIFF" && string(head[8:12]) == "WEBP":
		return "image/webp"
	case len(head) >= 5 && string(head[:5]) == "%PDF-":
		return "application/pdf"
	}
	return ""
}

// oggMime tells Ogg Opus from Vorbis by the first packet of the first page.
func oggMime(head []byte) string {
	if len(head) >= 27 {
		payload := 27 + int(head[26])
		if payload < len(head) {
			p := head[payload:]
			switch {
			case len(p) >= 8 && string(p[:8]) == "OpusHead":
				return mimeOggOpus
			case len(p) >= 7 && string(p[:7]) == "\x01vorbis":
				return "audio/ogg"
			case len(p) >= 7 && string(p[:7]) == "\x80theora":
				return "video/ogg"
			}
		}
	}
	return "application/ogg"
}

// bmffMime maps an ftyp major brand to a mime type.
func bmffMime(brand string) string {
	switch {
	case strings.HasPrefix(brand, "3g2"):
		return "video/3gpp2"
	case strings.HasPrefix(brand, "3g"):
		return "video/3gpp"
	case brand == "M4A " || brand == "M4B " || brand == "M4P ":
		return "audio/mp4"
	case brand == "qt  ":
		return "video/quicktime"
	case brand == "heic" || brand == "heix" || brand == "mif1" || brand == "msf1":
		return "image/heic"
	case brand == "avif" || brand == "avis":
		return "image/avif"
	}
	return "video/mp4"
}

func extMime(ext string) string {
	if m := extMimes[ext]; m != "" {
		return m
	}
	return mimeOctet
}

func isTextMime(m string) bool {
	return strings.HasPrefix(m, "text/") || m == "application/json"
}

// mimeBase is mime lower-cased without parameters.
func mimeBase(mime string) string {
	mime = strings.ToLower(strings.TrimSpace(mime))
	if i := strings.IndexByte(mime, ';'); i >= 0 {
		mime = strings.TrimSpace(mime[:i])
	}
	return mime
}

// isOggOpus reports "audio/ogg" with an Opus codecs parameter.
func isOggOpus(mime string) bool {
	if mimeBase(mime) != "audio/ogg" {
		return false
	}
	i := strings.IndexByte(mime, ';')
	return i >= 0 && strings.Contains(strings.ToLower(mime[i:]), "opus")
}

// sniffContent is the type the content itself proves (sniffExtra, then
// net/http.DetectContentType without parameters), or "" when the content is
// inconclusive (empty, or only "application/octet-stream"). Pure.
func sniffContent(head []byte) string {
	if len(head) > sniffMaxHead {
		head = head[:sniffMaxHead]
	}
	if len(head) == 0 {
		return ""
	}
	if m := sniffExtra(head); m != "" {
		return m
	}
	if m := mimeBase(http.DetectContentType(head)); m != mimeOctet {
		return m
	}
	return ""
}

// normalizeMime cleans a caller-given mime type: "type/subtype" lower-cased,
// parameters dropped except an Opus codec on audio/ogg. "" stays "".
// Control characters or a malformed value wrap model.ErrInvalid. Pure.
func normalizeMime(given string) (string, error) {
	given = strings.TrimSpace(given)
	if given == "" {
		return "", nil
	}
	for _, r := range given {
		if r < 0x20 || r == 0x7f {
			return "", invalidf("mime type has control characters")
		}
	}
	mt, params, err := mime.ParseMediaType(given)
	if err != nil {
		return "", invalidf("mime type %q: %w", given, err)
	}
	if i := strings.IndexByte(mt, '/'); i <= 0 || i == len(mt)-1 {
		return "", invalidf("mime type %q is not type/subtype", given)
	}
	if mt == "audio/ogg" && strings.Contains(strings.ToLower(params["codecs"]), "opus") {
		return mimeOggOpus, nil
	}
	return mt, nil
}

// resolveMime is the mime type to send and to validate. Images, stickers,
// videos and voice notes are judged only by their content (sniffContent;
// inconclusive content → ErrInvalid), so a caller-given type or a file
// extension can never make arbitrary bytes pass as media. Plain audio uses
// the content when it is conclusive, else the given type, else the
// extension (raw MP3 frames without an ID3 tag sniff as nothing).
// Documents use detectMime (content, refined by the extension for ZIP and
// text formats) and the given type only when that is octet-stream. Pure.
func resolveMime(att model.Attachment, head []byte, name string) (string, error) {
	given, err := normalizeMime(att.Mime)
	if err != nil {
		return "", err
	}
	sniffed := sniffContent(head)
	switch {
	case att.Kind == model.KindDocument:
		if m := detectMime(head, name); m != mimeOctet || given == "" {
			return m, nil
		}
		return given, nil
	case att.Kind == model.KindAudio && !att.Voice && sniffed == "":
		if given != "" {
			return given, nil
		}
		return detectMime(head, name), nil
	case sniffed == "":
		return "", invalidf("the content of the %s is not recognised (send it as a document)", kindName(att.Kind))
	}
	return sniffed, nil
}

// checkAttachment validates kind against mime (wrapping model.ErrInvalid):
// KindImage: image/jpeg|png|webp|gif; KindSticker: image/webp only;
// KindVideo: video/mp4|video/3gpp (other video/* must be sent as documents);
// KindAudio: audio/*; Voice requires audio/ogg with Opus; GIF only with
// KindVideo; KindDocument: anything; any other kind → ErrInvalid. Pure.
func checkAttachment(att model.Attachment, mime string) error {
	base := mimeBase(mime)
	if att.Voice && att.Kind != model.KindAudio {
		return invalidf("voice flag on a %s attachment", kindName(att.Kind))
	}
	if att.GIF && att.Kind != model.KindVideo {
		return invalidf("GIF flag on a %s attachment", kindName(att.Kind))
	}
	ok := false
	switch att.Kind {
	case model.KindImage:
		ok = base == "image/jpeg" || base == "image/png" || base == "image/webp" || base == "image/gif"
	case model.KindSticker:
		ok = base == "image/webp"
	case model.KindVideo:
		ok = base == "video/mp4" || base == "video/3gpp"
	case model.KindAudio:
		ok = strings.HasPrefix(base, "audio/") && len(base) > len("audio/")
		if ok && att.Voice {
			ok = isOggOpus(mime)
		}
	case model.KindDocument:
		ok = true
	default:
		return invalidf("cannot send a %s attachment", kindName(att.Kind))
	}
	if !ok {
		return invalidf("%q cannot be sent as %s (send it as a document)", mime, kindName(att.Kind))
	}
	return nil
}

// invalidf wraps model.ErrInvalid with a message (%w allowed in format).
func invalidf(format string, args ...any) error {
	return fmt.Errorf("backend: %w: "+format, append([]any{model.ErrInvalid}, args...)...)
}

// kindName names an attachment kind for error messages.
func kindName(k model.MessageKind) string {
	switch k {
	case model.KindImage:
		return "image"
	case model.KindVideo:
		return "video"
	case model.KindAudio:
		return "audio"
	case model.KindDocument:
		return "document"
	case model.KindSticker:
		return "sticker"
	}
	return fmt.Sprintf("kind-%d", int(k))
}
