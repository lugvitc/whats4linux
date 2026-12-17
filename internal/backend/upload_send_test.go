package backend

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"image"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
)

// uploadCapture records uploads and sent messages of a fake client.
type uploadCapture struct {
	mu        sync.Mutex
	types     []whatsmeow.MediaType
	sizes     []int
	sent      []*waE2E.Message
	badHash   bool  // return a FileSHA256 that does not match the bytes
	uploadErr error // fail uploads
}

func (c *uploadCapture) response(data []byte) whatsmeow.UploadResponse {
	sum := sha256.Sum256(data)
	if c.badHash {
		sum[0] ^= 0xff
	}
	return whatsmeow.UploadResponse{URL: "https://mmg.example/u", DirectPath: "/v/u", MediaKey: bytes.Repeat([]byte{7}, 32),
		FileEncSHA256: bytes.Repeat([]byte{8}, 32), FileSHA256: sum[:], FileLength: uint64(len(data))}
}

func (c *uploadCapture) record(mt whatsmeow.MediaType, n int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.types = append(c.types, mt)
	c.sizes = append(c.sizes, n)
	return c.uploadErr
}

func (c *uploadCapture) lastSent() *waE2E.Message {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.sent) == 0 {
		return nil
	}
	return c.sent[len(c.sent)-1]
}

// hookUploads wires fk's Upload and SendMessage to c.
func (c *uploadCapture) hook(fk *fakeWA) {
	fk.upload = func(_ context.Context, data []byte, mt whatsmeow.MediaType) (whatsmeow.UploadResponse, error) {
		if err := c.record(mt, len(data)); err != nil {
			return whatsmeow.UploadResponse{}, err
		}
		return c.response(data), nil
	}
	fk.send = func(_ context.Context, _ types.JID, msg *waE2E.Message, extra whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
		c.mu.Lock()
		c.sent = append(c.sent, msg)
		c.mu.Unlock()
		return whatsmeow.SendResponse{ID: extra.ID, Timestamp: t0}, nil
	}
}

// streamFakeWA adds UploadReader (readerUploader) to the fake client.
type streamFakeWA struct {
	*fakeWA
	cap      *uploadCapture
	tempName string // the temp file passed by the backend
	tempMode os.FileMode
	readErr  error // returned instead of reading the plaintext
	// onUpload runs first in UploadReader; a non-nil error is returned.
	onUpload func(ctx context.Context) error
}

func (s *streamFakeWA) UploadReader(ctx context.Context, plaintext io.Reader, temp io.ReadWriteSeeker, mt whatsmeow.MediaType) (whatsmeow.UploadResponse, error) {
	s.record("UploadReader")
	if f, ok := temp.(*os.File); ok {
		s.tempName = f.Name()
		if st, err := f.Stat(); err == nil {
			s.tempMode = st.Mode().Perm()
		}
	}
	if s.onUpload != nil {
		if err := s.onUpload(ctx); err != nil {
			return whatsmeow.UploadResponse{}, err
		}
	}
	if s.readErr != nil {
		return whatsmeow.UploadResponse{}, s.readErr
	}
	data, err := io.ReadAll(plaintext)
	if err != nil {
		return whatsmeow.UploadResponse{}, err
	}
	if temp != nil {
		if _, err := temp.Write(data[:min(len(data), 64)]); err != nil {
			return whatsmeow.UploadResponse{}, err
		}
	}
	if err := s.cap.record(mt, len(data)); err != nil {
		return whatsmeow.UploadResponse{}, err
	}
	return s.cap.response(data), nil
}

var _ readerUploader = (*streamFakeWA)(nil)

// newUploadBackend is a paired, connected backend with capturing uploads.
func newUploadBackend(t *testing.T) (*Backend, *fakeWA, *uploadCapture) {
	t.Helper()
	b, fk := newPairedFake(t)
	c := &uploadCapture{}
	c.hook(fk)
	return b, fk, c
}

func newStreamBackend(t *testing.T) (*Backend, *streamFakeWA) {
	t.Helper()
	fk := newFakeWA().pair()
	fk.setConnected(true)
	c := &uploadCapture{}
	c.hook(fk)
	s := &streamFakeWA{fakeWA: fk, cap: c}
	b, _ := newFakeBackend(t, fk)
	setClient(b, s)
	return b, s
}

func echoOf(t *testing.T, b *Backend, id string) *model.Message {
	t.Helper()
	for _, ev := range ofType(drain(b), model.EventNewMessage) {
		if ev.Message != nil && ev.Message.ID == id {
			return ev.Message
		}
	}
	t.Fatalf("no EventNewMessage echo for %s", id)
	return nil
}

func tempLeft(t *testing.T, b *Backend) []string {
	t.Helper()
	entries, err := os.ReadDir(b.paths.media)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if isTempName(e.Name()) {
			out = append(out, e.Name())
		}
	}
	return out
}

func storedCount(t *testing.T, b *Backend, chat string) int {
	t.Helper()
	msgs, err := b.st().Messages(chat, 100, nil)
	if err != nil {
		t.Fatal(err)
	}
	return len(msgs)
}

func TestSendMediaHappyPath(t *testing.T) {
	dir := t.TempDir()
	img := image.NewRGBA(image.Rect(0, 0, 64, 32))
	files := map[string][]byte{
		"photo.jpg": encodeJPEG(t, img),
		"clip.mp4":  testMP4("mp42"),
		"voice.ogg": oggFile(opusHead(312), 48000*4+312, 2),
		"song.mp3":  append([]byte("ID3\x03\x00\x00\x00\x00\x00\x00"), make([]byte, 100)...),
		"r.pdf":     []byte("%PDF-1.4\n%%EOF"),
		"s.webp":    webpAnimated(512, 512),
	}
	for _, tc := range []struct {
		name   string
		att    model.Attachment
		mt     whatsmeow.MediaType
		kind   model.MessageKind
		text   string
		check  func(t *testing.T, msg *waE2E.Message)
		inImgs bool // cached through the store's image cache
	}{
		{"image", model.Attachment{Kind: model.KindImage, Path: "photo.jpg", Caption: "look"}, whatsmeow.MediaImage, model.KindImage, "look",
			func(t *testing.T, m *waE2E.Message) {
				if x := m.GetImageMessage(); x.GetWidth() != 64 || len(x.GetJPEGThumbnail()) == 0 || x.GetCaption() != "look" {
					t.Errorf("image proto: %v", x)
				}
			}, true},
		{"gif video", model.Attachment{Kind: model.KindVideo, Path: "clip.mp4", Caption: "fun", GIF: true}, whatsmeow.MediaVideo, model.KindVideo, "fun",
			func(t *testing.T, m *waE2E.Message) {
				if x := m.GetVideoMessage(); !x.GetGifPlayback() || x.GetSeconds() != 8 || x.GetWidth() != 320 {
					t.Errorf("video proto: %v", x)
				}
			}, false},
		{"voice", model.Attachment{Kind: model.KindAudio, Path: "voice.ogg", Voice: true, Caption: "ignored"}, whatsmeow.MediaAudio, model.KindAudio, "",
			func(t *testing.T, m *waE2E.Message) {
				if x := m.GetAudioMessage(); !x.GetPTT() || x.GetSeconds() != 4 || x.GetMimetype() != mimeOggOpus {
					t.Errorf("voice proto: %v", x)
				}
			}, false},
		{"song", model.Attachment{Kind: model.KindAudio, Path: "song.mp3"}, whatsmeow.MediaAudio, model.KindAudio, "",
			func(t *testing.T, m *waE2E.Message) {
				if x := m.GetAudioMessage(); x.GetPTT() || x.GetMimetype() != "audio/mpeg" {
					t.Errorf("song proto: %v", x)
				}
			}, false},
		{"document", model.Attachment{Kind: model.KindDocument, Path: "r.pdf", FileName: "Q3 report.pdf", Caption: "fyi"}, whatsmeow.MediaDocument, model.KindDocument, "fyi",
			func(t *testing.T, m *waE2E.Message) {
				if x := m.GetDocumentMessage(); x.GetFileName() != "Q3 report.pdf" || x.GetMimetype() != "application/pdf" {
					t.Errorf("document proto: %v", x)
				}
			}, false},
		{"sticker", model.Attachment{Kind: model.KindSticker, Path: "s.webp", Caption: "ignored"}, whatsmeow.MediaImage, model.KindSticker, "",
			func(t *testing.T, m *waE2E.Message) {
				if x := m.GetStickerMessage(); !x.GetIsAnimated() || x.GetWidth() != 512 {
					t.Errorf("sticker proto: %v", x)
				}
			}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, _, c := newUploadBackend(t)
			data := files[tc.att.Path]
			tc.att.Path = upFile(t, dir, tc.att.Path, data)
			got, err := b.SendMedia(context.Background(), mchat, tc.att, model.SendOptions{})
			if err != nil {
				t.Fatalf("SendMedia: %v", err)
			}
			if len(c.types) != 1 || c.types[0] != tc.mt || c.sizes[0] != len(data) {
				t.Fatalf("uploads %v %v, want one %s of %d bytes", c.types, c.sizes, tc.mt, len(data))
			}
			sent := c.lastSent()
			if sent == nil {
				t.Fatal("nothing sent")
			}
			tc.check(t, sent)
			if got.Status != model.StatusSent || got.Kind != tc.kind || got.Text != tc.text || !got.FromMe {
				t.Fatalf("result: %+v", got)
			}
			echo := echoOf(t, b, got.ID)
			for name, m := range map[string]*model.Message{"result": &got, "echo": echo} {
				md := m.Media
				if md == nil || md.State != model.MediaReady || md.LocalPath == "" {
					t.Fatalf("%s media: %+v", name, md)
				}
				onDisk, err := os.ReadFile(md.LocalPath)
				if err != nil || !bytes.Equal(onDisk, data) {
					t.Fatalf("%s cached file differs (%v)", name, err)
				}
				if inMedia := strings.HasPrefix(md.LocalPath, b.paths.media); inMedia == tc.inImgs {
					t.Fatalf("%s cached at %s (want image cache: %v)", name, md.LocalPath, tc.inImgs)
				}
			}
			if echo.Status != model.StatusPending {
				t.Fatalf("echo status %v", echo.Status)
			}
			if left := tempLeft(t, b); len(left) != 0 {
				t.Fatalf("temp files left: %v", left)
			}
			if info, err := os.Stat(got.Media.LocalPath); err != nil || info.Mode().Perm()&0o077 != 0 && !tc.inImgs {
				t.Fatalf("cache file mode: %v %v", info.Mode(), err)
			}
		})
	}
}

func TestSendMediaEchoHasMedia(t *testing.T) {
	b, _, _ := newUploadBackend(t)
	p := upFile(t, t.TempDir(), "v.mp4", testMP4("isom"))
	got, err := b.SendMedia(context.Background(), mchat, model.Attachment{Kind: model.KindVideo, Path: p}, model.SendOptions{})
	if err != nil {
		t.Fatal(err)
	}
	echo := echoOf(t, b, got.ID)
	if echo.Media == nil || echo.Media.State != model.MediaReady || echo.Media.Size != int64(len(testMP4("isom"))) ||
		echo.Media.Duration == 0 || echo.Media.Width != 320 || echo.Media.Mime != "video/mp4" {
		t.Fatalf("echo media: %+v", echo.Media)
	}
	// Stored metadata (schema v3) came from the proto.
	_, row, err := b.st().MessageWithMedia(mchat, got.ID)
	if err != nil || row == nil || row.FileLength != int64(len(testMP4("isom"))) || row.Seconds != 8 {
		t.Fatalf("stored row: %+v %v", row, err)
	}
}

func TestSendMediaStreamsLargeFile(t *testing.T) {
	size := int64(streamUploadThreshold + 1)
	t.Run("stream", func(t *testing.T) {
		b, s := newStreamBackend(t)
		p := sizedFile(t, t.TempDir(), "big.pdf", []byte("%PDF-1.4\n"), size)
		got, err := b.SendMedia(context.Background(), mchat, model.Attachment{Kind: model.KindDocument, Path: p}, model.SendOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if s.count("UploadReader") != 1 || s.count("Upload") != 0 || s.cap.sizes[0] != int(size) {
			t.Fatalf("UploadReader %d, Upload %d, sizes %v", s.count("UploadReader"), s.count("Upload"), s.cap.sizes)
		}
		if filepath.Dir(s.tempName) != b.paths.media || s.tempMode != 0o600 {
			t.Fatalf("temp file %s mode %v", s.tempName, s.tempMode)
		}
		if _, err := os.Stat(s.tempName); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("temp file not removed: %v", err)
		}
		if left := tempLeft(t, b); len(left) != 0 {
			t.Fatalf("temp files left: %v", left)
		}
		if got.Media == nil || got.Media.State != model.MediaReady || got.Media.Size != size {
			t.Fatalf("media: %+v", got.Media)
		}
		if echoOf(t, b, got.ID).Media.State != model.MediaReady {
			t.Fatal("echo not ready")
		}
	})
	t.Run("large image streams to the media cache", func(t *testing.T) {
		b, s := newStreamBackend(t)
		p := sizedFile(t, t.TempDir(), "big.png", encodePNG(t, image.NewRGBA(image.Rect(0, 0, 8, 4))), size)
		got, err := b.SendMedia(context.Background(), mchat, model.Attachment{Kind: model.KindImage, Path: p}, model.SendOptions{})
		if err != nil || s.count("UploadReader") != 1 {
			t.Fatal(err)
		}
		if got.Media == nil || got.Media.State != model.MediaReady || !strings.HasPrefix(got.Media.LocalPath, b.paths.media) {
			t.Fatalf("media: %+v", got.Media)
		}
	})
	t.Run("client without UploadReader reads it", func(t *testing.T) {
		b, fk, c := newUploadBackend(t)
		p := sizedFile(t, t.TempDir(), "big.pdf", []byte("%PDF-1.4\n"), size)
		got, err := b.SendMedia(context.Background(), mchat, model.Attachment{Kind: model.KindDocument, Path: p}, model.SendOptions{})
		if err != nil || fk.count("Upload") != 1 || c.sizes[0] != int(size) {
			t.Fatalf("fallback: %v %d %v", err, fk.count("Upload"), c.sizes)
		}
		if got.Media == nil || got.Media.State != model.MediaReady {
			t.Fatalf("media: %+v", got.Media)
		}
	})
	t.Run("upload failure removes temp files and stores nothing", func(t *testing.T) {
		b, s := newStreamBackend(t)
		s.readErr = errors.New("network down")
		p := sizedFile(t, t.TempDir(), "big.pdf", []byte("%PDF-1.4\n"), size)
		if _, err := b.SendMedia(context.Background(), mchat, model.Attachment{Kind: model.KindDocument, Path: p}, model.SendOptions{}); err == nil {
			t.Fatal("no error")
		}
		if left := tempLeft(t, b); len(left) != 0 {
			t.Fatalf("temp files left: %v", left)
		}
		if storedCount(t, b, mchat) != 0 || s.count("SendMessage") != 0 {
			t.Fatal("stored or sent after a failed upload")
		}
	})
	t.Run("hash mismatch is not cached", func(t *testing.T) {
		b, s := newStreamBackend(t)
		s.cap.badHash = true
		p := sizedFile(t, t.TempDir(), "big.pdf", []byte("%PDF-1.4\n"), size)
		got, err := b.SendMedia(context.Background(), mchat, model.Attachment{Kind: model.KindDocument, Path: p}, model.SendOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if got.Media == nil || got.Media.State != model.MediaRemote || len(tempLeft(t, b)) != 0 {
			t.Fatalf("media %+v, temps %v", got.Media, tempLeft(t, b))
		}
	})
	t.Run("no media directory", func(t *testing.T) {
		b, s := newStreamBackend(t)
		b.paths.media = ""
		p := sizedFile(t, t.TempDir(), "big.pdf", []byte("%PDF-1.4\n"), size)
		got, err := b.SendMedia(context.Background(), mchat, model.Attachment{Kind: model.KindDocument, Path: p}, model.SendOptions{})
		if err != nil || s.tempName != "" || got.Status != model.StatusSent {
			t.Fatalf("no media dir: %v temp=%q %+v", err, s.tempName, got)
		}
	})
	t.Run("media directory is a file", func(t *testing.T) {
		b, s := newStreamBackend(t)
		_ = os.RemoveAll(b.paths.media)
		if err := os.WriteFile(b.paths.media, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		p := sizedFile(t, t.TempDir(), "big.pdf", []byte("%PDF-1.4\n"), size)
		got, err := b.SendMedia(context.Background(), mchat, model.Attachment{Kind: model.KindDocument, Path: p}, model.SendOptions{})
		if err != nil || s.tempName != "" || got.Status != model.StatusSent {
			t.Fatalf("media dir file: %v temp=%q %+v", err, s.tempName, got)
		}
	})
}

func TestSendMediaCacheFailures(t *testing.T) {
	t.Run("media directory is a file", func(t *testing.T) {
		b, _, _ := newUploadBackend(t)
		_ = os.RemoveAll(b.paths.media)
		if err := os.WriteFile(b.paths.media, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		p := upFile(t, t.TempDir(), "r.pdf", []byte("%PDF-1.4"))
		got, err := b.SendMedia(context.Background(), mchat, model.Attachment{Kind: model.KindDocument, Path: p}, model.SendOptions{})
		if err != nil || got.Status != model.StatusSent || got.Media == nil || got.Media.State != model.MediaRemote {
			t.Fatalf("%v %+v", err, got.Media)
		}
	})
	t.Run("hash mismatch", func(t *testing.T) {
		b, _, c := newUploadBackend(t)
		c.badHash = true
		p := upFile(t, t.TempDir(), "r.pdf", []byte("%PDF-1.4"))
		got, err := b.SendMedia(context.Background(), mchat, model.Attachment{Kind: model.KindDocument, Path: p}, model.SendOptions{})
		if err != nil || got.Media == nil || got.Media.State != model.MediaRemote {
			t.Fatalf("%v %+v", err, got.Media)
		}
	})
	t.Run("write and place failures", func(t *testing.T) {
		b, _, _ := newUploadBackend(t)
		p := &preparedUpload{Mime: "application/pdf"}
		data := []byte("abc")
		sum := sha256.Sum256(data)
		up := whatsmeow.UploadResponse{FileSHA256: sum[:]}
		b.cacheUploaded(up, p, sum[:], func(io.Writer) error { return errors.New("disk full") })
		if left := tempLeft(t, b); len(left) != 0 {
			t.Fatalf("temp left after write failure: %v", left)
		}
		// A temp file that cannot be closed (already closed) is removed.
		f, err := os.CreateTemp(b.paths.media, ".part-*")
		if err != nil {
			t.Fatal(err)
		}
		_ = f.Close()
		b.placeCacheFile(up, p, sum[:], f)
		if left := tempLeft(t, b); len(left) != 0 {
			t.Fatalf("temp left after close failure: %v", left)
		}
		// Rename onto a directory fails and the temp file is removed.
		dest, _ := b.mediaCachePath(sum[:], p.Mime, "")
		if err := os.MkdirAll(filepath.Join(dest, "x"), 0o700); err != nil {
			t.Fatal(err)
		}
		f, _ = os.CreateTemp(b.paths.media, ".part-*")
		b.placeCacheFile(up, p, sum[:], f)
		if left := tempLeft(t, b); len(left) != 0 {
			t.Fatalf("temp left after rename failure: %v", left)
		}
		// CreateTemp failure (media dir not writable).
		if os.Geteuid() != 0 {
			_ = os.Chmod(b.paths.media, 0o500)
			b.cacheUploaded(up, p, sum[:], func(w io.Writer) error { _, err := w.Write(data); return err })
			_ = os.Chmod(b.paths.media, 0o700)
		}
	})
}

func TestSoftTee(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "tee")
	if err != nil {
		t.Fatal(err)
	}
	tee := &softTee{f: f, h: sha256.New()}
	if n, err := tee.Write([]byte("ab")); n != 2 || err != nil {
		t.Fatal(n, err)
	}
	_ = f.Close()
	if n, err := tee.Write([]byte("cd")); n != 2 || err != nil || !tee.failed || tee.n != 4 {
		t.Fatalf("after failure: %d %v %+v", n, err, tee)
	}
	sum := sha256.Sum256([]byte("abcd"))
	if !bytes.Equal(tee.h.Sum(nil), sum[:]) {
		t.Fatal("hash covers every byte")
	}
	noFile := &softTee{h: sha256.New()}
	if n, _ := noFile.Write([]byte("x")); n != 1 || noFile.failed {
		t.Fatal("no file")
	}
}

func TestSendMediaReply(t *testing.T) {
	b, _, c := newUploadBackend(t)
	seedMessage(t, b, model.Message{ID: "Q1", ChatID: mchat, SenderID: "5@s.whatsapp.net", At: t0, Kind: model.KindText, Text: "original question"})
	p := upFile(t, t.TempDir(), "a.jpg", encodeJPEG(t, image.NewRGBA(image.Rect(0, 0, 4, 4))))
	got, err := b.SendMedia(context.Background(), mchat, model.Attachment{Kind: model.KindImage, Path: p, Caption: "hey @5"},
		model.SendOptions{QuotedID: "Q1", QuoteSelection: "question"})
	if err != nil {
		t.Fatal(err)
	}
	ci := c.lastSent().GetImageMessage().GetContextInfo()
	if ci.GetStanzaID() != "Q1" || ci.GetParticipant() != "5@s.whatsapp.net" || ci.GetQuotedMessage().GetConversation() != "original question" ||
		ci.GetPartiallySelectedContent().GetText() != "question" ||
		len(ci.GetMentionedJID()) != 1 || ci.GetMentionedJID()[0] != "5@s.whatsapp.net" {
		t.Fatalf("context: %v", ci)
	}
	if got.ReplyToID != "Q1" {
		t.Fatalf("reply id %q", got.ReplyToID)
	}
	// Mentions without a quote; none for kinds without a caption.
	got2, err := b.SendMedia(context.Background(), mchat, model.Attachment{Kind: model.KindImage, Path: p, Caption: "@5"}, model.SendOptions{})
	if err != nil || c.lastSent().GetImageMessage().GetContextInfo().GetMentionedJID()[0] != "5@s.whatsapp.net" || got2.ID == got.ID {
		t.Fatalf("mention only: %v", err)
	}
	st := upFile(t, t.TempDir(), "s.webp", webpStill())
	if _, err := b.SendMedia(context.Background(), mchat, model.Attachment{Kind: model.KindSticker, Path: st, Caption: "@5"}, model.SendOptions{}); err != nil {
		t.Fatal(err)
	}
	if c.lastSent().GetStickerMessage().GetContextInfo() != nil {
		t.Fatal("sticker carries caption mentions")
	}
}

func TestSendMediaErrors(t *testing.T) {
	dir := t.TempDir()
	jpg := upFile(t, dir, "a.jpg", encodeJPEG(t, image.NewRGBA(image.Rect(0, 0, 4, 4))))
	att := model.Attachment{Kind: model.KindImage, Path: jpg}
	ctx := context.Background()

	t.Run("closed backend", func(t *testing.T) {
		b, _, _ := newUploadBackend(t)
		_ = b.Close()
		if _, err := b.SendMedia(ctx, mchat, att, model.SendOptions{}); !errors.Is(err, ErrClosed) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("cancelled context", func(t *testing.T) {
		b, fk, _ := newUploadBackend(t)
		cctx, cancel := context.WithCancel(ctx)
		cancel()
		if _, err := b.SendMedia(cctx, mchat, att, model.SendOptions{}); err == nil || fk.count("Upload") != 0 {
			t.Fatalf("err = %v, uploads %d", err, fk.count("Upload"))
		}
	})
	t.Run("not logged in", func(t *testing.T) {
		b, _ := newFakeBackend(t, newFakeWA())
		if _, err := b.SendMedia(ctx, mchat, att, model.SendOptions{}); !errors.Is(err, ErrNotReady) {
			t.Fatalf("err = %v", err)
		}
	})
	b, fk, c := newUploadBackend(t)
	for _, tc := range []struct {
		name string
		chat string
		att  model.Attachment
		opts model.SendOptions
		want error
	}{
		{"bad JID", "not a jid@@", att, model.SendOptions{}, model.ErrInvalid},
		{"empty JID", "", att, model.SendOptions{}, model.ErrInvalid},
		{"channel", "123@newsletter", att, model.SendOptions{}, model.ErrUnsupported},
		{"caption too long", mchat, model.Attachment{Kind: model.KindImage, Path: jpg, Caption: strings.Repeat("x", maxTextBytes+1)}, model.SendOptions{}, model.ErrInvalid},
		{"bad attachment", mchat, model.Attachment{Kind: model.KindSticker, Path: jpg}, model.SendOptions{}, model.ErrInvalid},
		{"missing file", mchat, model.Attachment{Kind: model.KindImage, Path: filepath.Join(dir, "nope")}, model.SendOptions{}, model.ErrInvalid},
		{"unknown quote", mchat, att, model.SendOptions{QuotedID: "nope"}, nil},
	} {
		if _, err := b.SendMedia(ctx, tc.chat, tc.att, tc.opts); err == nil || tc.want != nil && !errors.Is(err, tc.want) {
			t.Errorf("%s: err = %v, want %v", tc.name, err, tc.want)
		}
	}
	if fk.count("Upload") != 0 || storedCount(t, b, mchat) != 0 {
		t.Fatal("uploaded or stored on a validation error")
	}
	// A long caption on a kind without captions is ignored, not refused.
	ogg := upFile(t, dir, "v.ogg", oggFile(opusHead(0), 48000, 0))
	if _, err := b.SendMedia(ctx, mchat, model.Attachment{Kind: model.KindAudio, Path: ogg, Caption: strings.Repeat("x", maxTextBytes+1)}, model.SendOptions{}); err != nil {
		t.Fatalf("audio caption: %v", err)
	}
	drain(b)

	t.Run("upload failure stores nothing", func(t *testing.T) {
		before := storedCount(t, b, mchat)
		c.uploadErr = errors.New("boom")
		defer func() { c.uploadErr = nil }()
		if _, err := b.SendMedia(ctx, mchat, att, model.SendOptions{}); err == nil || !strings.Contains(err.Error(), "upload") {
			t.Fatalf("err = %v", err)
		}
		if storedCount(t, b, mchat) != before || len(ofType(drain(b), model.EventNewMessage)) != 0 {
			t.Fatal("stored or announced after a failed upload")
		}
	})
	t.Run("send failure", func(t *testing.T) {
		fk.send = func(context.Context, types.JID, *waE2E.Message, whatsmeow.SendRequestExtra) (whatsmeow.SendResponse, error) {
			return whatsmeow.SendResponse{}, errors.New("offline")
		}
		defer c.hook(fk)
		got, err := b.SendMedia(ctx, mchat, att, model.SendOptions{})
		if err == nil || got.Status != model.StatusFailed || got.ID == "" {
			t.Fatalf("send failure: %v %+v", err, got)
		}
		stored, serr := b.st().Message(mchat, got.ID)
		if serr != nil || stored.Status != model.StatusFailed {
			t.Fatalf("stored: %+v %v", stored, serr)
		}
		if echo := echoOf(t, b, got.ID); echo.Media == nil || echo.Media.State != model.MediaReady {
			t.Fatalf("echo media: %+v", echo.Media)
		}
	})
}

func TestBackendIsMediaService(t *testing.T) {
	var s model.MediaService = (*Backend)(nil)
	if s == nil {
		t.Fatal("nil")
	}
}

func TestSendMediaFileShrinksWhileStreaming(t *testing.T) {
	b, s := newStreamBackend(t)
	p := sizedFile(t, t.TempDir(), "big.pdf", []byte("%PDF-1.4\n"), streamUploadThreshold+4096)
	s.onUpload = func(context.Context) error { return os.Truncate(p, streamUploadThreshold) }
	_, err := b.SendMedia(context.Background(), mchat, model.Attachment{Kind: model.KindDocument, Path: p}, model.SendOptions{})
	if err == nil || !strings.Contains(err.Error(), "changed while sending") {
		t.Fatalf("err = %v", err)
	}
	if storedCount(t, b, mchat) != 0 || s.count("SendMessage") != 0 || len(tempLeft(t, b)) != 0 {
		t.Fatalf("stored %d, sent %d, temps %v", storedCount(t, b, mchat), s.count("SendMessage"), tempLeft(t, b))
	}
	if entries, _ := os.ReadDir(b.paths.media); len(entries) != 0 {
		t.Fatalf("cache entries after a failed send: %v", entries)
	}
}

// blockUploads makes every upload wait for its context and reports entry.
func blockUploads(fk *fakeWA, s *streamFakeWA) chan struct{} {
	entered := make(chan struct{}, 4)
	wait := func(ctx context.Context) error {
		entered <- struct{}{}
		<-ctx.Done()
		return ctx.Err()
	}
	if s != nil {
		s.onUpload = wait
	}
	fk.upload = func(ctx context.Context, _ []byte, _ whatsmeow.MediaType) (whatsmeow.UploadResponse, error) {
		return whatsmeow.UploadResponse{}, wait(ctx)
	}
	return entered
}

func TestSendMediaCancelDuringUpload(t *testing.T) {
	for _, streamed := range []bool{false, true} {
		b, s := newStreamBackend(t)
		size := int64(4096)
		if streamed {
			size = streamUploadThreshold + 1
		}
		p := sizedFile(t, t.TempDir(), "doc.pdf", []byte("%PDF-1.4\n"), size)
		entered := blockUploads(s.fakeWA, s)
		ctx, cancel := context.WithCancel(context.Background())
		errs := make(chan error, 1)
		go func() {
			_, err := b.SendMedia(ctx, mchat, model.Attachment{Kind: model.KindDocument, Path: p}, model.SendOptions{})
			errs <- err
		}()
		<-entered
		cancel()
		if err := <-errs; !errors.Is(err, context.Canceled) {
			t.Fatalf("streamed=%v: err = %v", streamed, err)
		}
		if storedCount(t, b, mchat) != 0 || s.count("SendMessage") != 0 || len(tempLeft(t, b)) != 0 {
			t.Fatalf("streamed=%v: stored %d, sent %d, temps %v", streamed, storedCount(t, b, mchat), s.count("SendMessage"), tempLeft(t, b))
		}
	}
}

func TestSendMediaLogoutDuringUpload(t *testing.T) {
	for _, streamed := range []bool{false, true} {
		b, s := newStreamBackend(t)
		b.newSession = func() (*session, error) { return b.openTestSession(newFakeWA()) }
		size := int64(4096)
		if streamed {
			size = streamUploadThreshold + 1
		}
		p := sizedFile(t, t.TempDir(), "doc.pdf", []byte("%PDF-1.4\n"), size)
		entered := blockUploads(s.fakeWA, s)
		errs := make(chan error, 1)
		go func() {
			_, err := b.SendMedia(context.Background(), mchat, model.Attachment{Kind: model.KindDocument, Path: p}, model.SendOptions{})
			errs <- err
		}()
		<-entered
		if err := b.Logout(context.Background()); err != nil {
			t.Fatal(err)
		}
		if err := <-errs; err == nil {
			t.Fatalf("streamed=%v: upload survived the logout", streamed)
		}
		if s.count("SendMessage") != 0 || len(tempLeft(t, b)) != 0 {
			t.Fatalf("streamed=%v: sent %d, temps %v", streamed, s.count("SendMessage"), tempLeft(t, b))
		}
		if st := b.st(); st != nil && storedCount(t, b, mchat) != 0 {
			t.Fatalf("streamed=%v: stored after logout", streamed)
		}
	}
}

func TestSendMediaQuoteCheckedFirst(t *testing.T) {
	b, _, _ := newUploadBackend(t)
	_, err := b.SendMedia(context.Background(), mchat, model.Attachment{Kind: model.KindImage, Path: filepath.Join(t.TempDir(), "missing.jpg")},
		model.SendOptions{QuotedID: "nope"})
	if err == nil || !strings.Contains(err.Error(), "quoted") || errors.Is(err, model.ErrInvalid) {
		t.Fatalf("err = %v, want the quote error before the file is looked at", err)
	}
}
