package backend

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/misc"
	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

func upFile(t *testing.T, dir, name string, data []byte) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// sizedFile is a sparse file of size bytes starting with head.
func sizedFile(t *testing.T, dir, name string, head []byte, size int64) string {
	t.Helper()
	p := upFile(t, dir, name, head)
	if err := os.Truncate(p, size); err != nil {
		t.Fatal(err)
	}
	return p
}

// testMP4 is an ISO BMFF file with a 320×240 video track of 7.5 s.
func testMP4(brand string) []byte {
	return mp4File(brand, mvhdV0(1000, 7500), trak(tkhd(0, 320, 240), bmffBox("mdia", hdlr("vide"))))
}

func mustPrepare(t *testing.T, att model.Attachment) preparedUpload {
	t.Helper()
	p, err := prepareUpload(att)
	if err != nil {
		t.Fatalf("prepareUpload(%+v): %v", att, err)
	}
	t.Cleanup(p.close)
	return p
}

func TestPrepareUpload(t *testing.T) {
	dir := t.TempDir()
	img := image.NewRGBA(image.Rect(0, 0, 640, 320))
	jpg := upFile(t, dir, "photo.jpg", encodeJPEG(t, img))
	rotated := upFile(t, dir, "rot.jpg", jpegWithOrientation(t, img, 6))
	link := filepath.Join(dir, "link.jpg")
	if err := os.Symlink(jpg, link); err != nil {
		t.Fatal(err)
	}
	loopA, loopB := filepath.Join(dir, "loopA"), filepath.Join(dir, "loopB")
	_ = os.Symlink(loopB, loopA)
	_ = os.Symlink(loopA, loopB)
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	empty := upFile(t, dir, "empty.jpg", nil)
	huge := sizedFile(t, dir, "huge.bin", []byte("x"), maxUploadBytes+1)
	webm, err := os.ReadFile(filepath.Join("..", "fake", "testdata", "sample.webm"))
	if err != nil {
		t.Fatal(err)
	}
	webmPath := upFile(t, dir, "clip.webm", webm)
	mp4 := upFile(t, dir, "clip.mp4", testMP4("isom"))
	opus := upFile(t, dir, "voice.ogg", oggFile(opusHead(312), 48000*7+312, 3))
	corrupt := upFile(t, dir, "bad.jpg", []byte("\xff\xd8\xff\xe0 not really a jpeg"))
	sticker := upFile(t, dir, "s.webp", webpAnimated(512, 512))
	still := upFile(t, dir, "still.webp", webpStill())
	doc := upFile(t, dir, "report.pdf", []byte("%PDF-1.4\n%%EOF"))

	t.Run("errors", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			att  model.Attachment
		}{
			{"no path", model.Attachment{Kind: model.KindImage, Path: "  "}},
			{"bad kind", model.Attachment{Kind: model.KindText, Path: jpg}},
			{"missing", model.Attachment{Kind: model.KindImage, Path: filepath.Join(dir, "nope.jpg")}},
			{"directory", model.Attachment{Kind: model.KindDocument, Path: dir}},
			{"symlink loop", model.Attachment{Kind: model.KindDocument, Path: loopA}},
			{"fifo", model.Attachment{Kind: model.KindDocument, Path: fifo}},
			{"empty", model.Attachment{Kind: model.KindImage, Path: empty}},
			{"too large", model.Attachment{Kind: model.KindDocument, Path: huge}},
			{"webm as video", model.Attachment{Kind: model.KindVideo, Path: webmPath}},
			{"corrupt image", model.Attachment{Kind: model.KindImage, Path: corrupt}},
			{"pdf as image", model.Attachment{Kind: model.KindImage, Path: doc}},
			{"voice mp4", model.Attachment{Kind: model.KindAudio, Path: mp4, Voice: true}},
		} {
			p, err := prepareUpload(tc.att)
			if err == nil || !errors.Is(err, model.ErrInvalid) {
				t.Errorf("%s: err = %v, want ErrInvalid", tc.name, err)
			}
			if p.file != nil {
				t.Errorf("%s: file left open", tc.name)
			}
		}
	})

	t.Run("image", func(t *testing.T) {
		p := mustPrepare(t, model.Attachment{Kind: model.KindImage, Path: jpg})
		if p.Mime != "image/jpeg" || p.Width != 640 || p.Height != 320 || p.Size == 0 || len(p.Thumb) == 0 || p.data == nil || p.FileName != "" {
			t.Fatalf("image: %+v", p)
		}
		if _, _, err := image.DecodeConfig(bytes.NewReader(p.Thumb)); err != nil {
			t.Fatalf("thumbnail: %v", err)
		}
	})
	t.Run("rotated image swaps dims", func(t *testing.T) {
		p := mustPrepare(t, model.Attachment{Kind: model.KindImage, Path: rotated})
		if p.Width != 320 || p.Height != 640 {
			t.Fatalf("rotated: %dx%d", p.Width, p.Height)
		}
	})
	t.Run("symlink accepted, resolved", func(t *testing.T) {
		p := mustPrepare(t, model.Attachment{Kind: model.KindImage, Path: link})
		want, _ := filepath.EvalSymlinks(jpg)
		if p.Path != want || p.Width != 640 {
			t.Fatalf("symlink: %+v", p)
		}
	})
	t.Run("webm as document", func(t *testing.T) {
		p := mustPrepare(t, model.Attachment{Kind: model.KindDocument, Path: webmPath})
		if p.Mime != "video/webm" || p.FileName != "clip.webm" {
			t.Fatalf("webm doc: %+v", p)
		}
	})
	t.Run("mp4 video", func(t *testing.T) {
		p := mustPrepare(t, model.Attachment{Kind: model.KindVideo, Path: mp4, GIF: true})
		if p.Mime != "video/mp4" || p.Width != 320 || p.Height != 240 || p.Duration != 7500*time.Millisecond || p.Thumb != nil {
			t.Fatalf("mp4: %+v", p)
		}
	})
	t.Run("video without moov", func(t *testing.T) {
		bare := upFile(t, dir, "bare.mp4", mp4File("mp42"))
		p := mustPrepare(t, model.Attachment{Kind: model.KindVideo, Path: bare})
		if p.Width != 0 || p.Duration != 0 {
			t.Fatalf("bare: %+v", p)
		}
	})
	t.Run("opus voice", func(t *testing.T) {
		p := mustPrepare(t, model.Attachment{Kind: model.KindAudio, Path: opus, Voice: true, Mime: "audio/ogg"})
		if p.Mime != mimeOggOpus || p.Duration != 7*time.Second {
			t.Fatalf("opus: %+v", p)
		}
	})
	t.Run("animated sticker", func(t *testing.T) {
		p := mustPrepare(t, model.Attachment{Kind: model.KindSticker, Path: sticker})
		if !p.Animated || p.Width != 512 || p.Height != 512 || p.Thumb != nil {
			t.Fatalf("sticker: %+v", p)
		}
	})
	t.Run("still sticker", func(t *testing.T) {
		p := mustPrepare(t, model.Attachment{Kind: model.KindSticker, Path: still})
		if p.Animated || p.Width != 1 || p.Height != 1 {
			t.Fatalf("still: %+v", p)
		}
	})
	t.Run("document names", func(t *testing.T) {
		for _, tc := range []struct{ given, want string }{
			{"", "report.pdf"},
			{"../../etc/passwd", "passwd"},
			{"..hidden\x01.pdf", "hidden_.pdf"},
			{"...", "document.pdf"},
			{strings.Repeat("é", 200) + ".pdf", ""},
		} {
			p := mustPrepare(t, model.Attachment{Kind: model.KindDocument, Path: doc, FileName: tc.given})
			if tc.want == "" {
				if len(p.FileName) > maxFileNameBytes || !strings.HasSuffix(p.FileName, ".pdf") {
					t.Errorf("long name: %q (%d bytes)", p.FileName, len(p.FileName))
				}
				continue
			}
			if p.FileName != tc.want || p.Mime != "application/pdf" {
				t.Errorf("FileName(%q) = %q (%s)", tc.given, p.FileName, p.Mime)
			}
		}
	})
	t.Run("large file is not read into memory", func(t *testing.T) {
		big := sizedFile(t, dir, "big.bin", []byte("%PDF-1.4\n"), streamUploadThreshold+1)
		p := mustPrepare(t, model.Attachment{Kind: model.KindDocument, Path: big})
		if p.data != nil || p.Size != streamUploadThreshold+1 || p.Mime != "application/pdf" {
			t.Fatalf("big: data=%v size=%d mime=%s", p.data != nil, p.Size, p.Mime)
		}
	})
	t.Run("streamed image includes a thumbnail", func(t *testing.T) {
		big := sizedFile(t, dir, "big.png", encodePNG(t, image.NewRGBA(image.Rect(0, 0, 8, 4))), streamUploadThreshold+10)
		p := mustPrepare(t, model.Attachment{Kind: model.KindImage, Path: big})
		if len(p.Thumb) == 0 || p.Width != 8 || p.data != nil {
			t.Fatalf("big image: %+v", p)
		}
	})
	t.Run("close twice", func(t *testing.T) {
		p := mustPrepare(t, model.Attachment{Kind: model.KindDocument, Path: doc})
		p.close()
		p.close()
		var zero preparedUpload
		zero.close()
	})
}

func TestOpenUploadSwapDetected(t *testing.T) {
	dir := t.TempDir()
	a := upFile(t, dir, "a", []byte("a"))
	// A file that is not the Lstat'ed one is refused (simulated: compare
	// infos of two different files).
	b := upFile(t, dir, "b", []byte("b"))
	ia, _ := os.Lstat(a)
	ib, _ := os.Lstat(b)
	if os.SameFile(ia, ib) {
		t.Fatal("distinct files reported same")
	}
	if err := checkUploadInfo(a, ia); err != nil {
		t.Fatal(err)
	}
	if f, _, err := openUpload(a); err != nil {
		t.Fatal(err)
	} else {
		_ = f.Close()
	}
	// Unreadable file.
	if os.Geteuid() != 0 {
		_ = os.Chmod(b, 0)
		if _, _, err := openUpload(b); !errors.Is(err, model.ErrInvalid) {
			t.Fatalf("unreadable: %v", err)
		}
	}
}

func TestDocumentName(t *testing.T) {
	if documentName("", "application/pdf") != "document.pdf" || documentName("/", "") != "document.bin" {
		t.Fatal("fallback names")
	}
	if documentName(`C:\x\y.txt`, "") != "y.txt" {
		t.Fatal("backslash")
	}
}

func TestDurationSeconds(t *testing.T) {
	for d, want := range map[time.Duration]uint32{
		0: 0, -time.Second: 0, time.Millisecond: 1, 1400 * time.Millisecond: 1, 1500 * time.Millisecond: 2,
		7 * time.Second: 7, 1 << 62: 1 << 31,
	} {
		if got := durationSeconds(d); got != want {
			t.Errorf("durationSeconds(%v) = %d, want %d", d, got, want)
		}
	}
}

func TestUploadMediaType(t *testing.T) {
	for k, want := range map[model.MessageKind]whatsmeow.MediaType{
		model.KindImage: whatsmeow.MediaImage, model.KindSticker: whatsmeow.MediaImage, model.KindVideo: whatsmeow.MediaVideo,
		model.KindAudio: whatsmeow.MediaAudio, model.KindDocument: whatsmeow.MediaDocument,
	} {
		if uploadMediaType(k) != want {
			t.Errorf("uploadMediaType(%d)", k)
		}
	}
}

func TestBuildMediaMessage(t *testing.T) {
	up := whatsmeow.UploadResponse{URL: "https://mmg/u", DirectPath: "/d", MediaKey: []byte{1}, FileEncSHA256: []byte{2},
		FileSHA256: sha32(3), FileLength: 1234, StreamingSidecar: []byte{9}}
	ci := &waE2E.ContextInfo{StanzaID: proto.String("Q"), MentionedJID: []string{"5@s.whatsapp.net"}}
	type ref interface {
		GetURL() string
		GetDirectPath() string
		GetMediaKey() []byte
		GetFileEncSHA256() []byte
		GetFileSHA256() []byte
		GetFileLength() uint64
		GetMimetype() string
		GetMediaKeyTimestamp() int64
		GetContextInfo() *waE2E.ContextInfo
	}
	checkRef := func(name string, r ref, mime string) {
		t.Helper()
		if r.GetURL() != up.URL || r.GetDirectPath() != up.DirectPath || !bytes.Equal(r.GetMediaKey(), up.MediaKey) ||
			!bytes.Equal(r.GetFileEncSHA256(), up.FileEncSHA256) || !bytes.Equal(r.GetFileSHA256(), up.FileSHA256) ||
			r.GetFileLength() != 1234 || r.GetMimetype() != mime || r.GetMediaKeyTimestamp() <= 0 || r.GetContextInfo() != ci {
			t.Errorf("%s: reference fields wrong: %v", name, r)
		}
	}

	img := buildMediaMessage(preparedUpload{Kind: model.KindImage, Mime: "image/png", Width: 10, Height: 20, Thumb: []byte{7}},
		up, "hi @5", ci, model.Attachment{}).GetImageMessage()
	checkRef("image", img, "image/png")
	if img.GetCaption() != "hi @5" || img.GetWidth() != 10 || img.GetHeight() != 20 || !bytes.Equal(img.GetJPEGThumbnail(), []byte{7}) {
		t.Errorf("image: %v", img)
	}
	if img := buildMediaMessage(preparedUpload{Kind: model.KindImage, Mime: "image/png"}, up, "  ", nil, model.Attachment{}).GetImageMessage(); img.Caption != nil || img.Width != nil || img.JPEGThumbnail != nil {
		t.Errorf("blank caption / unknown dims: %v", img)
	}

	vid := buildMediaMessage(preparedUpload{Kind: model.KindVideo, Mime: "video/mp4", Width: 320, Height: 240, Duration: 7400 * time.Millisecond},
		up, "clip", ci, model.Attachment{GIF: true}).GetVideoMessage()
	checkRef("video", vid, "video/mp4")
	if vid.GetCaption() != "clip" || vid.GetSeconds() != 7 || !vid.GetGifPlayback() || vid.GifAttribution == nil ||
		vid.GetGifAttribution() != waE2E.VideoMessage_NONE || !bytes.Equal(vid.GetStreamingSidecar(), []byte{9}) || vid.GetWidth() != 320 {
		t.Errorf("video: %v", vid)
	}
	if vid := buildMediaMessage(preparedUpload{Kind: model.KindVideo, Mime: "video/mp4"}, up, "", nil, model.Attachment{}).GetVideoMessage(); vid.Seconds != nil || vid.GifPlayback != nil || vid.Caption != nil {
		t.Errorf("plain video: %v", vid)
	}

	aud := buildMediaMessage(preparedUpload{Kind: model.KindAudio, Mime: mimeOggOpus, Duration: 3 * time.Second},
		up, "dropped", ci, model.Attachment{Voice: true}).GetAudioMessage()
	checkRef("audio", aud, mimeOggOpus)
	if aud.GetSeconds() != 3 || !aud.GetPTT() {
		t.Errorf("audio: %v", aud)
	}
	if aud := buildMediaMessage(preparedUpload{Kind: model.KindAudio, Mime: "audio/mpeg"}, up, "", nil, model.Attachment{}).GetAudioMessage(); aud.PTT != nil || aud.Seconds != nil {
		t.Errorf("song: %v", aud)
	}

	doc := buildMediaMessage(preparedUpload{Kind: model.KindDocument, Mime: "application/pdf", FileName: "a.pdf"},
		up, "see", ci, model.Attachment{}).GetDocumentMessage()
	checkRef("document", doc, "application/pdf")
	if doc.GetFileName() != "a.pdf" || doc.GetTitle() != "a.pdf" || doc.GetCaption() != "see" {
		t.Errorf("document: %v", doc)
	}
	if doc := buildMediaMessage(preparedUpload{Kind: model.KindDocument, Mime: "application/pdf"}, up, "", nil, model.Attachment{}).GetDocumentMessage(); doc.GetFileName() != "document.pdf" {
		t.Errorf("unnamed document: %v", doc)
	}

	stk := buildMediaMessage(preparedUpload{Kind: model.KindSticker, Mime: "image/webp", Width: 512, Height: 512, Animated: true},
		up, "dropped", ci, model.Attachment{}).GetStickerMessage()
	checkRef("sticker", stk, "image/webp")
	if !stk.GetIsAnimated() || stk.GetWidth() != 512 {
		t.Errorf("sticker: %v", stk)
	}

	if buildMediaMessage(preparedUpload{Kind: model.KindText}, up, "", nil, model.Attachment{}) != nil {
		t.Error("text kind built a message")
	}
}

func TestBuildMediaMessageConverts(t *testing.T) {
	// The sent proto converts into the stored schema-v3 metadata.
	up := whatsmeow.UploadResponse{URL: "u", DirectPath: "/d", MediaKey: []byte{1}, FileEncSHA256: []byte{2}, FileSHA256: sha32(4), FileLength: 99}
	msg := buildMediaMessage(preparedUpload{Kind: model.KindAudio, Mime: mimeOggOpus, Duration: 5 * time.Second}, up, "", nil, model.Attachment{Voice: true})
	c := convert(info("100@s.whatsapp.net", "777@s.whatsapp.net", true), msg, nil)
	if c.media == nil || c.media.FileLength != 99 || c.media.Seconds != 5 || !c.media.PTT {
		t.Fatalf("converted media: %+v", c.media)
	}
}

func TestUploadSizeCaps(t *testing.T) {
	for _, tc := range []struct {
		w, h int
		ok   bool
	}{
		{16384, 1, true}, {16385, 1, false}, {1, 16385, false}, {7071, 7071, true}, {8000, 7000, false},
	} {
		if err := checkImageSize(tc.w, tc.h); (err == nil) != tc.ok || err != nil && !errors.Is(err, model.ErrInvalid) {
			t.Errorf("checkImageSize(%d, %d) = %v", tc.w, tc.h, err)
		}
	}
	for _, tc := range []struct {
		w, h     int
		size     int64
		animated bool
		ok       bool
	}{
		{512, 512, maxStickerBytes, false, true},
		{513, 10, 10, false, false},
		{10, 513, 10, true, false},
		{512, 512, maxStickerBytes + 1, false, false},
		{512, 512, maxAnimStickerBytes, true, true},
		{512, 512, maxAnimStickerBytes + 1, true, false},
	} {
		if err := checkSticker(tc.w, tc.h, tc.size, tc.animated); (err == nil) != tc.ok || err != nil && !errors.Is(err, model.ErrInvalid) {
			t.Errorf("checkSticker(%+v) = %v", tc, err)
		}
	}

	dir := t.TempDir()
	for _, tc := range []struct {
		name string
		att  model.Attachment
		want string
	}{
		{"huge photo", model.Attachment{Kind: model.KindImage, Path: upFile(t, dir, "huge.png", pngIHDR(20000, 10))}, "document"},
		{"big sticker dims", model.Attachment{Kind: model.KindSticker, Path: upFile(t, dir, "big.webp", webpAnimated(600, 600))}, "512"},
		{"heavy static sticker", model.Attachment{Kind: model.KindSticker, Path: sizedFile(t, dir, "heavy.webp", webpStill(), maxStickerBytes+1)}, "KiB"},
	} {
		_, err := prepareUpload(tc.att)
		if !errors.Is(err, model.ErrInvalid) || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
	// The huge photo still goes as a document.
	p := mustPrepare(t, model.Attachment{Kind: model.KindDocument, Path: filepath.Join(dir, "huge.png")})
	if p.Mime != "image/png" {
		t.Fatalf("document mime %q", p.Mime)
	}
}

func TestUploadThumbnailLarge(t *testing.T) {
	pad := func(b []byte, n int) []byte { return append(b, make([]byte, n-len(b))...) }
	jpg := pad(encodeJPEG(t, image.NewRGBA(image.Rect(0, 0, 640, 320))), thumbnailMaxSourceBytes+1024)
	th := uploadThumbnail(jpg, "image/jpeg")
	if th == nil {
		t.Fatal("no thumbnail for a 9 MiB photo")
	}
	if cfg, _, err := image.DecodeConfig(bytes.NewReader(th)); err != nil || cfg.Width != 320 || cfg.Height != 160 {
		t.Fatalf("thumbnail %dx%d %v", cfg.Width, cfg.Height, err)
	}
	if uploadThumbnail(pad(jpg, streamUploadThreshold+1), "image/jpeg") != nil {
		t.Fatal("thumbnail above the in-memory limit")
	}
	if uploadThumbnail(pad(pngIHDR(5000, 5000), thumbnailMaxSourceBytes+1), "image/png") != nil {
		t.Fatal("thumbnail above the pixel cap")
	}
	if uploadThumbnail(pad(pngIHDR(10, 10), thumbnailMaxSourceBytes+1), "image/png") != nil {
		t.Fatal("thumbnail of an undecodable body")
	}
	if uploadThumbnail(make([]byte, thumbnailMaxSourceBytes+1), "image/png") != nil {
		t.Fatal("thumbnail of garbage")
	}
	if uploadThumbnail(encodeJPEG(t, image.NewRGBA(image.Rect(0, 0, 8, 8))), "image/jpeg") == nil {
		t.Fatal("small photo lost its thumbnail")
	}
	// Through prepareUpload.
	p := mustPrepare(t, model.Attachment{Kind: model.KindImage, Path: upFile(t, t.TempDir(), "big.jpg", jpg)})
	if p.Thumb == nil || p.Width != 640 {
		t.Fatalf("prepared big photo: %dx%d thumb %d", p.Width, p.Height, len(p.Thumb))
	}

}

// swapUploadFS replaces the lstat/open seams for one test.
func swapUploadFS(t *testing.T, lstat func(string) (os.FileInfo, error), open func(string) (*os.File, error)) {
	t.Helper()
	oldL, oldO := uploadLstat, uploadOpen
	if lstat != nil {
		uploadLstat = lstat
	}
	if open != nil {
		uploadOpen = open
	}
	t.Cleanup(func() { uploadLstat, uploadOpen = oldL, oldO })
}

func TestOpenUploadSeams(t *testing.T) {
	dir := t.TempDir()
	a := upFile(t, dir, "a.pdf", []byte("%PDF-1.4"))
	other := upFile(t, dir, "other.pdf", []byte("%PDF-1.4 other"))
	att := model.Attachment{Kind: model.KindDocument, Path: a}

	t.Run("file swapped between lstat and open", func(t *testing.T) {
		swapUploadFS(t, nil, func(string) (*os.File, error) { return os.Open(other) })
		if _, err := prepareUpload(att); !errors.Is(err, model.ErrInvalid) || !strings.Contains(err.Error(), "changed") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("fstat fails", func(t *testing.T) {
		swapUploadFS(t, nil, func(name string) (*os.File, error) {
			f, err := os.Open(name)
			if err == nil {
				_ = f.Close()
			}
			return f, err
		})
		if _, err := prepareUpload(att); !errors.Is(err, model.ErrInvalid) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("open fails", func(t *testing.T) {
		swapUploadFS(t, nil, func(string) (*os.File, error) { return nil, syscall.ELOOP })
		if _, err := prepareUpload(att); !errors.Is(err, model.ErrInvalid) || !errors.Is(err, syscall.ELOOP) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("lstat fails", func(t *testing.T) {
		swapUploadFS(t, func(string) (os.FileInfo, error) { return nil, os.ErrPermission }, nil)
		if _, err := prepareUpload(att); !errors.Is(err, model.ErrInvalid) || !errors.Is(err, os.ErrPermission) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("grown to a directory after lstat", func(t *testing.T) {
		swapUploadFS(t, nil, func(string) (*os.File, error) { return os.Open(dir) })
		if _, err := prepareUpload(att); !errors.Is(err, model.ErrInvalid) {
			t.Fatalf("err = %v", err)
		}
	})
}

func TestUploadPreviewHighResolutionJPEG(t *testing.T) {
	// Just over the ordinary 16 MP decoder limit. The scaled JPEG path
	// should still produce a bounded preview with the right aspect ratio.
	img := image.NewGray(image.Rect(0, 0, 6000, 3000))
	p := mustPrepare(t, model.Attachment{Kind: model.KindImage, Path: upFile(t, t.TempDir(), "large.jpg", encodeJPEG(t, img))})
	m := buildMediaMessage(p, whatsmeow.UploadResponse{}, "", nil, model.Attachment{})
	cfg, _, err := image.DecodeConfig(bytes.NewReader(m.GetImageMessage().GetJPEGThumbnail()))
	if err != nil || cfg.Width != 80 || cfg.Height != 40 {
		t.Fatalf("large JPEG preview %v %v", cfg, err)
	}
}

func TestUploadVideoPoster(t *testing.T) {
	bin, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("optional video thumbnailer is not installed")
	}
	path := filepath.Join(t.TempDir(), "clip.mp4")
	cmd := exec.Command(bin, "-nostdin", "-loglevel", "error", "-f", "lavfi", "-i", "color=blue:s=480x270", "-frames:v", "1", "-c:v", "mpeg4", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("no synthetic video encoder: %v %s", err, out)
	}
	p := mustPrepare(t, model.Attachment{Kind: model.KindVideo, Path: path})
	m := buildMediaMessage(p, whatsmeow.UploadResponse{}, "", nil, model.Attachment{GIF: true})
	v := m.GetVideoMessage()
	cfg, _, err := image.DecodeConfig(bytes.NewReader(v.GetJPEGThumbnail()))
	if err != nil || !v.GetGifPlayback() || cfg.Width != 71 || cfg.Height != 40 {
		t.Fatalf("video preview %v %v", cfg, err)
	}
}

// The MP4 the UI makes of a picked GIF is described like any video, with
// its real size and duration, and flagged for GIF playback.
func TestUploadConvertedGIF(t *testing.T) {
	if out, err := exec.Command("ffmpeg", "-hide_banner", "-encoders").Output(); err != nil || !bytes.Contains(out, []byte("libx264 ")) {
		t.Skip("no ffmpeg with libx264")
	}
	g := &gif.GIF{Delay: []int{20, 100, 130}}
	for i := range g.Delay {
		f := image.NewPaletted(image.Rect(0, 0, 161, 91), color.Palette{color.Black, color.White})
		f.Pix[i] = 1
		g.Image = append(g.Image, f)
	}
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, g); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	src, err := os.Open(upFile(t, dir, "in.gif", buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	att := model.Attachment{Kind: model.KindVideo, GIF: true, Mime: "video/mp4", Path: filepath.Join(dir, "out.mp4")}
	if err := misc.GIFToMP4(t.Context(), src, att.Path); err != nil {
		t.Fatal(err)
	}
	p := mustPrepare(t, att)
	if p.Width != 160 || p.Height != 90 || p.Duration != 2500*time.Millisecond || p.Mime != "video/mp4" {
		t.Fatalf("prepared %d×%d, %v, %s", p.Width, p.Height, p.Duration, p.Mime)
	}
	v := buildMediaMessage(p, whatsmeow.UploadResponse{StreamingSidecar: []byte("sidecar")}, "look", nil, att).GetVideoMessage()
	if !v.GetGifPlayback() || v.GetGifAttribution() != waE2E.VideoMessage_NONE || v.GetSeconds() != 3 ||
		v.GetWidth() != 160 || v.GetHeight() != 90 || v.GetMimetype() != "video/mp4" || v.GetCaption() != "look" ||
		string(v.GetStreamingSidecar()) != "sidecar" {
		t.Fatalf("message %v", v)
	}
	if cfg, _, err := image.DecodeConfig(bytes.NewReader(v.GetJPEGThumbnail())); err != nil || cfg.Width <= cfg.Height {
		t.Fatalf("thumbnail %v, %v", cfg, err)
	}
}
