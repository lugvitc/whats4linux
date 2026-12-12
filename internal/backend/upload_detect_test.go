package backend

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

// webpStill is a 1×1 lossless WebP.
func webpStill() []byte {
	var f []byte
	f = append(f, "RIFF"...)
	f = binary.LittleEndian.AppendUint32(f, 4+8+6)
	f = append(f, "WEBPVP8L"...)
	f = binary.LittleEndian.AppendUint32(f, 5)
	return append(f, 0x2f, 0, 0, 0, 0, 0)
}

// webpAnimated is a VP8X header of a w×h animated WebP.
func webpAnimated(w, h int) []byte {
	var f []byte
	f = append(f, "RIFF"...)
	f = binary.LittleEndian.AppendUint32(f, 4+8+10)
	f = append(f, "WEBPVP8X"...)
	f = binary.LittleEndian.AppendUint32(f, 10)
	f = append(f, 0x02, 0, 0, 0)
	f = append(f, byte(w-1), byte((w-1)>>8), byte((w-1)>>16))
	return append(f, byte(h-1), byte((h-1)>>8), byte((h-1)>>16))
}

func encodeGIF(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := gif.Encode(&buf, image.NewPaletted(image.Rect(0, 0, w, h), color.Palette{color.Black, color.White}), nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestDetectMime(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	ogg := func(head []byte) []byte { return oggPageBytes(1, 0, 0, 2, head) }
	zip := append([]byte("PK\x03\x04"), make([]byte, 40)...)
	for _, tc := range []struct {
		name string
		head []byte
		file string
		want string
	}{
		{"jpeg", encodeJPEG(t, img), "x", "image/jpeg"},
		{"png", encodePNG(t, img), "x.jpg", "image/png"},
		{"gif", encodeGIF(t, 2, 2), "", "image/gif"},
		{"webp still", webpStill(), "", "image/webp"},
		{"webp animated", webpAnimated(512, 512), "", "image/webp"},
		{"mp4 isom", mp4File("isom"), "", "video/mp4"},
		{"mp4 mp42", mp4File("mp42"), "", "video/mp4"},
		{"3gp", mp4File("3gp4"), "", "video/3gpp"},
		{"3g2", mp4File("3g2a"), "", "video/3gpp2"},
		{"m4a", mp4File("M4A "), "", "audio/mp4"},
		{"quicktime", mp4File("qt  "), "", "video/quicktime"},
		{"heic", mp4File("heic"), "", "image/heic"},
		{"avif", mp4File("avif"), "", "image/avif"},
		{"ogg opus", ogg(opusHead(312)), "", mimeOggOpus},
		{"ogg vorbis", ogg(vorbisID(44100)), "", "audio/ogg"},
		{"ogg theora", ogg([]byte("\x80theora\x03\x02")), "", "video/ogg"},
		{"ogg unknown", ogg([]byte("XXXXXXXXXX")), "", "application/ogg"},
		{"ogg truncated", []byte("OggS\x00\x02"), "", "application/ogg"},
		{"ogg segments beyond head", append([]byte("OggS"), make([]byte, 22)...), "", "application/ogg"},
		{"pdf", []byte("%PDF-1.7\n..."), "x.bin", "application/pdf"},
		{"docx by extension", zip, "Report.DOCX", "application/vnd.openxmlformats-officedocument.wordprocessingml.document"},
		{"zip unknown extension", zip, "a.foo", "application/zip"},
		{"zip no extension", zip, "", "application/zip"},
		{"csv text", []byte("a,b\n1,2\n"), "data.csv", "text/csv"},
		{"text unknown extension", []byte("hello"), "a.weird", "text/plain"},
		{"text with zip extension stays text", []byte("hello"), "a.docx", "text/plain"},
		{"text with binary extension stays text", []byte("hello"), "a.mp4", "text/plain"},
		{"html", []byte("<!DOCTYPE html><html>"), "", "text/html"},
		{"mp3 id3", []byte("ID3\x03\x00\x00\x00\x00\x00\x00"), "", "audio/mpeg"},
		{"wav", wavFile(8000, 16, 16), "", "audio/wave"},
		{"binary unknown → extension", []byte{0, 1, 2, 3, 0xfe}, "song.mp3", "audio/mpeg"},
		{"binary unknown", []byte{0, 1, 2, 3, 0xfe}, "blob", mimeOctet},
		{"binary zip extension ignored", []byte{0, 1, 2, 3, 0xfe}, "x.docx", mimeOctet},
		{"empty head by extension", nil, "/tmp/dir/a.pdf", "application/pdf"},
		{"empty head unknown", nil, "a", mimeOctet},
		{"empty head no name", []byte{}, "", mimeOctet},
		{"long head", append(encodePNG(t, img), make([]byte, 4096)...), "", "image/png"},
	} {
		if got := detectMime(tc.head, tc.file); got != tc.want {
			t.Errorf("%s: detectMime = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestResolveMime(t *testing.T) {
	opus := oggPageBytes(1, 0, 0, 2, opusHead(0))
	webm, err := os.ReadFile(filepath.Join("..", "fake", "testdata", "sample.webm"))
	if err != nil {
		t.Fatal(err)
	}
	mp3ID3 := []byte("ID3\x03\x00\x00\x00\x00\x00\x00")
	rawMP3 := []byte{0xff, 0xfb, 0x90, 0x64, 0, 0, 0, 0}
	elf := append([]byte("\x7fELF\x02\x01\x01"), make([]byte, 64)...)
	jpg := encodeJPEG(t, image.NewRGBA(image.Rect(0, 0, 2, 2)))
	for _, tc := range []struct {
		name string
		att  model.Attachment
		head []byte
		file string
		want string // "" = ErrInvalid
	}{
		// Voice: content only; the given type and the codecs never decide.
		{"voice opus", model.Attachment{Kind: model.KindAudio, Voice: true}, opus, "v.ogg", mimeOggOpus},
		{"voice opus, given ogg", model.Attachment{Kind: model.KindAudio, Voice: true, Mime: " AUDIO/OGG "}, opus, "", mimeOggOpus},
		{"voice opus, given mpeg ignored", model.Attachment{Kind: model.KindAudio, Voice: true, Mime: "audio/mpeg"}, opus, "", mimeOggOpus},
		{"voice raw mp3, given opus", model.Attachment{Kind: model.KindAudio, Voice: true, Mime: mimeOggOpus}, rawMP3, "v.ogg", ""},
		// Plain audio: content when conclusive, else given, else extension.
		{"audio id3", model.Attachment{Kind: model.KindAudio, Mime: "audio/aac"}, mp3ID3, "", "audio/mpeg"},
		{"audio raw mp3, given", model.Attachment{Kind: model.KindAudio, Mime: "Audio/MPEG; bitrate=128"}, rawMP3, "", "audio/mpeg"},
		{"audio raw mp3, extension", model.Attachment{Kind: model.KindAudio}, rawMP3, "song.mp3", "audio/mpeg"},
		{"audio raw, nothing", model.Attachment{Kind: model.KindAudio}, rawMP3, "song", mimeOctet},
		{"audio text content wins", model.Attachment{Kind: model.KindAudio, Mime: "audio/mpeg"}, []byte("hello there"), "", "text/plain"},
		// Images, stickers, videos: content only.
		{"image", model.Attachment{Kind: model.KindImage, Mime: "image/png"}, jpg, "x.png", "image/jpeg"},
		{"image elf", model.Attachment{Kind: model.KindImage, Mime: "image/jpeg"}, elf, "x.jpg", ""},
		{"image empty", model.Attachment{Kind: model.KindImage}, nil, "x.jpg", ""},
		{"sticker", model.Attachment{Kind: model.KindSticker}, webpStill(), "", "image/webp"},
		{"video webm given mp4", model.Attachment{Kind: model.KindVideo, Mime: "video/mp4"}, webm, "x.mp4", "video/webm"},
		{"video elf given mp4", model.Attachment{Kind: model.KindVideo, Mime: "video/mp4"}, elf, "x.mp4", ""},
		// Documents: content (+ extension refinement); given only for octet-stream.
		{"doc pdf", model.Attachment{Kind: model.KindDocument, Mime: "text/plain"}, []byte("%PDF-1.4"), "", "application/pdf"},
		{"doc binary given", model.Attachment{Kind: model.KindDocument, Mime: "application/x-foo"}, elf, "a", "application/x-foo"},
		{"doc binary no given", model.Attachment{Kind: model.KindDocument}, elf, "a.docx", mimeOctet},
		{"doc csv", model.Attachment{Kind: model.KindDocument}, []byte("a,b\n"), "x.csv", "text/csv"},
		// Malformed given types are refused for every kind.
		{"given control char", model.Attachment{Kind: model.KindDocument, Mime: "text/plain\x00"}, elf, "", ""},
		{"given malformed", model.Attachment{Kind: model.KindDocument, Mime: "no-slash"}, elf, "", ""},
	} {
		got, err := resolveMime(tc.att, tc.head, tc.file)
		if tc.want == "" {
			if !errors.Is(err, model.ErrInvalid) {
				t.Errorf("%s: resolveMime = %q, %v; want ErrInvalid", tc.name, got, err)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("%s: resolveMime = %q, %v; want %q", tc.name, got, err, tc.want)
		}
	}
}

func TestSniffedContentDecides(t *testing.T) {
	// End to end through checkAttachment: a given type never lets other
	// content pass as media.
	webm, _ := os.ReadFile(filepath.Join("..", "fake", "testdata", "sample.webm"))
	mp3 := append([]byte("ID3\x03\x00\x00\x00\x00\x00\x00"), make([]byte, 64)...)
	elf := append([]byte("\x7fELF\x02\x01\x01"), make([]byte, 64)...)
	for _, tc := range []struct {
		name string
		att  model.Attachment
		head []byte
	}{
		{"webm as mp4 video", model.Attachment{Kind: model.KindVideo, Mime: "video/mp4"}, webm},
		{"mp3 as opus voice", model.Attachment{Kind: model.KindAudio, Voice: true, Mime: mimeOggOpus}, mp3},
		{"elf as mp4 video", model.Attachment{Kind: model.KindVideo, Mime: "video/mp4"}, elf},
	} {
		mime, err := resolveMime(tc.att, tc.head, "x.mp4")
		if err == nil {
			err = checkAttachment(tc.att, mime)
		}
		if !errors.Is(err, model.ErrInvalid) {
			t.Errorf("%s: accepted as %q (%v)", tc.name, mime, err)
		}
	}
}

func TestNormalizeMime(t *testing.T) {
	for given, want := range map[string]string{
		"": "", "  ": "", "IMAGE/JPEG": "image/jpeg", "audio/ogg; codecs=OPUS": mimeOggOpus,
		"audio/ogg; codecs=vorbis": "audio/ogg", "text/plain; charset=utf-8": "text/plain",
		"application/vnd.foo+zip": "application/vnd.foo+zip",
	} {
		if got, err := normalizeMime(given); err != nil || got != want {
			t.Errorf("normalizeMime(%q) = %q, %v; want %q", given, got, err, want)
		}
	}
	for _, bad := range []string{"text/\x01plain", "a/b\x7f", "noslash", "/x", "x/", "a/b; =", "\u00e9/x"} {
		if got, err := normalizeMime(bad); !errors.Is(err, model.ErrInvalid) {
			t.Errorf("normalizeMime(%q) = %q, %v; want ErrInvalid", bad, got, err)
		}
	}
}

func TestSniffContent(t *testing.T) {
	if sniffContent(nil) != "" || sniffContent([]byte{0, 1, 2, 0xfe}) != "" {
		t.Fatal("inconclusive content")
	}
	if sniffContent(append([]byte("%PDF-1.4"), make([]byte, 1024)...)) != "application/pdf" || sniffContent([]byte("hi")) != "text/plain" {
		t.Fatal("conclusive content")
	}
}

func TestMimeHelpers(t *testing.T) {
	if mimeBase(" Audio/OGG ; codecs=opus") != "audio/ogg" || mimeBase("") != "" {
		t.Fatal("mimeBase")
	}
	for mime, want := range map[string]bool{
		mimeOggOpus: true, "audio/ogg;codecs=OPUS": true, "audio/ogg": false,
		"audio/ogg; codecs=vorbis": false, "audio/mpeg; codecs=opus": false, "": false,
	} {
		if isOggOpus(mime) != want {
			t.Errorf("isOggOpus(%q) != %v", mime, want)
		}
	}
	names := map[model.MessageKind]string{model.KindImage: "image", model.KindVideo: "video", model.KindAudio: "audio",
		model.KindDocument: "document", model.KindSticker: "sticker", model.KindText: "kind-0", model.KindPoll: "kind-" + strconv.Itoa(int(model.KindPoll))}
	for k, want := range names {
		if kindName(k) != want {
			t.Errorf("kindName(%d) = %q", k, kindName(k))
		}
	}
	if err := invalidf("x %d", 1); !errors.Is(err, model.ErrInvalid) || !strings.Contains(err.Error(), "x 1") {
		t.Fatalf("invalidf: %v", err)
	}
	if extMime(".nope") != mimeOctet || extMime(".pdf") != "application/pdf" {
		t.Fatal("extMime")
	}
}

func TestCheckAttachment(t *testing.T) {
	const (
		ok  = true
		bad = false
	)
	for _, tc := range []struct {
		att  model.Attachment
		mime string
		want bool
	}{
		{model.Attachment{Kind: model.KindImage}, "image/jpeg", ok},
		{model.Attachment{Kind: model.KindImage}, "image/png", ok},
		{model.Attachment{Kind: model.KindImage}, "image/webp", ok},
		{model.Attachment{Kind: model.KindImage}, "image/gif", ok},
		{model.Attachment{Kind: model.KindImage}, "IMAGE/JPEG; q=1", ok},
		{model.Attachment{Kind: model.KindImage}, "image/svg+xml", bad},
		{model.Attachment{Kind: model.KindImage}, "image/heic", bad},
		{model.Attachment{Kind: model.KindImage}, "video/mp4", bad},
		{model.Attachment{Kind: model.KindImage, GIF: true}, "image/gif", bad},
		{model.Attachment{Kind: model.KindSticker}, "image/webp", ok},
		{model.Attachment{Kind: model.KindSticker}, "image/png", bad},
		{model.Attachment{Kind: model.KindVideo}, "video/mp4", ok},
		{model.Attachment{Kind: model.KindVideo}, "video/3gpp", ok},
		{model.Attachment{Kind: model.KindVideo, GIF: true}, "video/mp4", ok},
		{model.Attachment{Kind: model.KindVideo}, "video/webm", bad},
		{model.Attachment{Kind: model.KindVideo}, "video/quicktime", bad},
		{model.Attachment{Kind: model.KindVideo, Voice: true}, "video/mp4", bad},
		{model.Attachment{Kind: model.KindAudio}, "audio/mpeg", ok},
		{model.Attachment{Kind: model.KindAudio}, "audio/ogg", ok},
		{model.Attachment{Kind: model.KindAudio}, "audio/", bad},
		{model.Attachment{Kind: model.KindAudio}, "application/ogg", bad},
		{model.Attachment{Kind: model.KindAudio, Voice: true}, mimeOggOpus, ok},
		{model.Attachment{Kind: model.KindAudio, Voice: true}, "audio/mpeg", bad},
		{model.Attachment{Kind: model.KindAudio, Voice: true}, "audio/ogg", bad},
		{model.Attachment{Kind: model.KindAudio, GIF: true}, "audio/mpeg", bad},
		{model.Attachment{Kind: model.KindDocument}, "application/x-anything", ok},
		{model.Attachment{Kind: model.KindDocument}, "", ok},
		{model.Attachment{Kind: model.KindDocument, Voice: true}, "audio/ogg", bad},
		{model.Attachment{Kind: model.KindDocument, GIF: true}, "video/mp4", bad},
		{model.Attachment{Kind: model.KindText}, "text/plain", bad},
		{model.Attachment{Kind: model.KindPoll}, "", bad},
		{model.Attachment{Kind: model.MessageKind(999)}, "image/jpeg", bad},
	} {
		err := checkAttachment(tc.att, tc.mime)
		if (err == nil) != tc.want {
			t.Errorf("checkAttachment(%+v, %q) = %v, want ok=%v", tc.att, tc.mime, err, tc.want)
		}
		if err != nil && !errors.Is(err, model.ErrInvalid) {
			t.Errorf("%+v: error %v does not wrap ErrInvalid", tc.att, err)
		}
	}
}
