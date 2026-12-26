package backend

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

// describeFiles are attachments of every kind with their files' contents.
func describeFiles(t *testing.T) map[string]model.Attachment {
	t.Helper()
	dir := t.TempDir()
	rotated, err := os.ReadFile("../ui/gtk/testdata/media/exif6.jpg") // displayed sideways
	if err != nil {
		t.Fatal(err)
	}
	return map[string]model.Attachment{
		"image":     {Kind: model.KindImage, Path: upFile(t, dir, "p.jpg", encodeJPEG(t, image.NewRGBA(image.Rect(0, 0, 64, 32)))), Caption: "look"},
		"rotated":   {Kind: model.KindImage, Path: upFile(t, dir, "r.jpg", rotated)},
		"video":     {Kind: model.KindVideo, Path: upFile(t, dir, "v.mp4", testMP4("isom"))},
		"gif video": {Kind: model.KindVideo, Path: upFile(t, dir, "g.mp4", testMP4("mp42")), GIF: true},
		"voice":     {Kind: model.KindAudio, Path: upFile(t, dir, "v.ogg", oggFile(opusHead(312), 48000*4+312, 2)), Voice: true},
		"short":     {Kind: model.KindAudio, Path: upFile(t, dir, "s.ogg", oggFile(opusHead(312), 4800+312, 2)), Voice: true},
		"song":      {Kind: model.KindAudio, Path: upFile(t, dir, "s.mp3", append([]byte("ID3\x03\x00\x00\x00\x00\x00\x00"), make([]byte, 100)...))},
		"document":  {Kind: model.KindDocument, Path: upFile(t, dir, "d.pdf", []byte("%PDF-1.4\n%%EOF")), FileName: "../.Q3 report.pdf"},
		"unnamed":   {Kind: model.KindDocument, Path: upFile(t, dir, "plain.txt", []byte("hello"))},
		"sticker":   {Kind: model.KindSticker, Path: upFile(t, dir, "s.webp", webpAnimated(512, 512))},
	}
}

// What the upload bubble shows comes from DescribeAttachment: it has to be
// what the sent message carries, or the bubble changes once it is sent.
func TestDescribeAttachmentMatchesSentMessage(t *testing.T) {
	for name, att := range describeFiles(t) {
		t.Run(name, func(t *testing.T) {
			b, _, c := newUploadBackend(t)
			got, err := b.DescribeAttachment(context.Background(), att)
			if err != nil {
				t.Fatal(err)
			}
			if len(c.types) != 0 || got.State != model.MediaReady || got.LocalPath != att.Path {
				t.Fatalf("uploads %v, described %+v", c.types, got)
			}
			m, err := b.SendMedia(context.Background(), mchat, att, model.SendOptions{})
			if err != nil {
				t.Fatal(err)
			}
			sent := *echoOf(t, b, m.ID).Media
			sent.LocalPath, sent.ThumbPath = got.LocalPath, ""
			if got != sent {
				t.Fatalf("described %+v\nsent      %+v", got, sent)
			}
		})
	}
}

func TestDescribeAttachmentRefusesWhatCannotBeSent(t *testing.T) {
	b, _, _ := newUploadBackend(t)
	dir := t.TempDir()
	text := upFile(t, dir, "a.txt", []byte("hello"))
	for name, att := range map[string]model.Attachment{
		"no file":      {Kind: model.KindImage},
		"missing":      {Kind: model.KindImage, Path: filepath.Join(dir, "gone.png")},
		"folder":       {Kind: model.KindDocument, Path: dir},
		"wrong kind":   {Kind: model.KindText, Path: text},
		"not an image": {Kind: model.KindImage, Path: text},
	} {
		if md, err := b.DescribeAttachment(context.Background(), att); !errors.Is(err, model.ErrInvalid) || md != (model.Media{}) {
			t.Errorf("%s: %+v, %v", name, md, err)
		}
		if data, err := b.AttachmentPreview(context.Background(), att); !errors.Is(err, model.ErrInvalid) || data != nil {
			t.Errorf("%s preview: %d bytes, %v", name, len(data), err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := b.DescribeAttachment(ctx, model.Attachment{Kind: model.KindDocument, Path: text}); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
	if _, err := b.AttachmentPreview(ctx, model.Attachment{Kind: model.KindDocument, Path: text}); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled preview: %v", err)
	}
}

// posterVideo is a short real video larger than any preview.
func posterVideo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg")
	}
	path := filepath.Join(t.TempDir(), "clip.mp4")
	if out, err := exec.Command("ffmpeg", "-nostdin", "-loglevel", "error", "-f", "lavfi", "-i", "testsrc=size=640x360:duration=1:rate=5",
		"-c:v", "mpeg4", path).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v\n%s", err, out)
	}
	return path
}

func TestAttachmentPreview(t *testing.T) {
	b, _, c := newUploadBackend(t)
	data, err := b.AttachmentPreview(context.Background(), model.Attachment{Kind: model.KindVideo, Path: posterVideo(t)})
	if err != nil {
		t.Fatal(err)
	}
	if cfg, err := jpeg.DecodeConfig(bytes.NewReader(data)); err != nil || cfg.Width != 320 || cfg.Height != 180 {
		t.Fatalf("poster %+v, %v", cfg, err)
	}
	for name, att := range map[string]model.Attachment{
		"broken video": {Kind: model.KindVideo, Path: upFile(t, t.TempDir(), "v.mp4", testMP4("isom"))},
		"document":     {Kind: model.KindDocument, Path: upFile(t, t.TempDir(), "a.txt", []byte("hello"))},
	} {
		if data, err := b.AttachmentPreview(context.Background(), att); err != nil || data != nil {
			t.Errorf("%s: %d bytes, %v", name, len(data), err)
		}
	}
	if len(c.types) != 0 {
		t.Fatalf("uploads %v", c.types)
	}
}

// previewHook records the preview an upload bubble gets.
type previewHook struct{ data []byte }

func (h *previewHook) Preview(data []byte)   { h.data = bytes.Clone(data) }
func (h *previewHook) Progress(int)          {}
func (h *previewHook) BeginSend(string) bool { return true }
func (h *previewHook) ctx() context.Context  { return model.WithUpload(context.Background(), h) }
func (h *previewHook) check(m *model.Message) error {
	if len(h.data) == 0 {
		return errors.New("no preview")
	}
	if m.Media == nil || m.Media.ThumbPath == "" {
		return errors.New("the echo has no thumbnail")
	}
	got, err := os.ReadFile(m.Media.ThumbPath)
	if err == nil && !bytes.Equal(got, h.data) {
		err = errors.New("the thumbnail is not the upload's preview")
	}
	return err
}

// The wire carries a tiny preview. The sent message must not fall back to
// it: the video would turn blurry the moment it is sent.
func TestSentMediaKeepsTheUploadPreview(t *testing.T) {
	video := posterVideo(t)
	photo := upFile(t, t.TempDir(), "p.jpg", encodeJPEG(t, image.NewRGBA(image.Rect(0, 0, 640, 480))))
	for name, att := range map[string]model.Attachment{
		"video": {Kind: model.KindVideo, Path: video},
		"gif":   {Kind: model.KindVideo, Path: video, GIF: true},
		"photo": {Kind: model.KindImage, Path: photo},
	} {
		t.Run(name, func(t *testing.T) {
			b, _, c := newUploadBackend(t)
			h := &previewHook{}
			m, err := b.SendMedia(h.ctx(), mchat, att, model.SendOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if err := h.check(echoOf(t, b, m.ID)); err != nil {
				t.Fatal(err)
			}
			wire := c.lastSent().GetVideoMessage().GetJPEGThumbnail()
			if att.Kind == model.KindImage {
				wire = c.lastSent().GetImageMessage().GetJPEGThumbnail()
			}
			if len(wire) == 0 || bytes.Equal(wire, h.data) {
				t.Fatalf("the wire preview has %d bytes, the bubble's %d", len(wire), len(h.data))
			}
		})
	}
	t.Run("album", func(t *testing.T) {
		b, _, _ := newUploadBackend(t)
		hooks := []*previewHook{{}, {}}
		items := []model.AlbumItem{
			{Context: hooks[0].ctx(), Attachment: model.Attachment{Kind: model.KindImage, Path: photo}},
			{Context: hooks[1].ctx(), Attachment: model.Attachment{Kind: model.KindVideo, Path: video}},
		}
		res := b.SendAlbum(context.Background(), mchat, items, model.SendOptions{})
		for i, r := range res {
			if r.Err != nil {
				t.Fatal(r.Err)
			}
			if err := hooks[i].check(&r.Message); err != nil {
				t.Fatalf("item %d: %v", i, err)
			}
		}
	})
	t.Run("no room for it", func(t *testing.T) {
		b, _, _ := newUploadBackend(t)
		b.paths.thumbs = upFile(t, t.TempDir(), "not-a-folder", []byte("x"))
		m, err := b.SendMedia(context.Background(), mchat, model.Attachment{Kind: model.KindImage, Path: photo}, model.SendOptions{})
		if err != nil || m.Status != model.StatusSent || m.Media.ThumbPath != "" {
			t.Fatalf("%+v, %v", m, err)
		}
	})
}
