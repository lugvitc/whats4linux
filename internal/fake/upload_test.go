package fake

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// uploadLog observes one upload.
type uploadLog struct {
	mu       sync.Mutex
	progress []int
	ids      []string
	refuse   bool
	onStep   func()
}

func (l *uploadLog) Progress(p int) {
	l.mu.Lock()
	l.progress = append(l.progress, p)
	l.mu.Unlock()
	if l.onStep != nil {
		l.onStep()
	}
}

func (l *uploadLog) BeginSend(id string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ids = append(l.ids, id)
	return !l.refuse
}

func uploadBackend(t *testing.T) (*Backend, model.Attachment) {
	t.Helper()
	b, err := New(Options{Scenario: "m4", Seed: 1, MediaDir: t.TempDir(), StatusStep: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	return b, model.Attachment{Kind: model.KindImage, Path: pngFile(t, 40, 20), Caption: "a *b*"}
}

func pngFile(t *testing.T, w, h int) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "p.png")
	if err := os.WriteFile(p, genPNG(w, h, 1, 0, false), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func sentFiles(t *testing.T, b *Backend) int {
	t.Helper()
	files, err := os.ReadDir(filepath.Join(b.opts.MediaDir, "sent"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return len(files)
}

func TestFakeUploadReportsProgressAndID(t *testing.T) {
	b, att := uploadBackend(t)
	l := &uploadLog{}
	m, err := b.SendMedia(model.WithUpload(bg, l), M4ChatID, att, model.SendOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.IsSorted(l.progress) || len(l.progress) < 2 || l.progress[0] <= 0 || slices.Max(l.progress) > 99 {
		t.Fatalf("progress %v", l.progress)
	}
	if !slices.Equal(l.ids, []string{m.ID}) || m.ID == "" {
		t.Fatalf("announced %q, sent %q", l.ids, m.ID)
	}
	if got := msgOf(t, b, M4ChatID, m.ID); got.Text != "a b" {
		t.Fatalf("stored %+v", got)
	}
}

// A cancelled upload stores nothing, before and at the handoff.
func TestFakeUploadCancelled(t *testing.T) {
	b, att := uploadBackend(t)
	before := len(allMessages(t, b, M4ChatID))
	ctx, cancel := context.WithCancel(bg)
	l := &uploadLog{onStep: cancel}
	if _, err := b.SendMedia(model.WithUpload(ctx, l), M4ChatID, att, model.SendOptions{}); !errors.Is(err, context.Canceled) || len(l.ids) != 0 {
		t.Fatalf("%v, announced %v", err, l.ids)
	}
	l = &uploadLog{refuse: true}
	if _, err := b.SendMedia(model.WithUpload(bg, l), M4ChatID, att, model.SendOptions{}); !errors.Is(err, context.Canceled) || len(l.ids) != 1 {
		t.Fatalf("%v, announced %v", err, l.ids)
	}
	if n := len(allMessages(t, b, M4ChatID)); n != before {
		t.Fatalf("%d messages, had %d", n, before)
	}
	if n := sentFiles(t, b); n != 0 {
		t.Fatalf("%d files left behind", n)
	}
}

func TestFakeSendAlbum(t *testing.T) {
	b, att := uploadBackend(t)
	second, refused, bad := att, att, att
	second.Path, second.Caption = pngFile(t, 20, 40), ""
	bad.Path = filepath.Join(t.TempDir(), "gone.png")
	logs := []*uploadLog{{}, {refuse: true}, {}, {}}
	items := []model.AlbumItem{}
	for i, a := range []model.Attachment{att, refused, bad, second} {
		items = append(items, model.AlbumItem{Attachment: a, Context: model.WithUpload(bg, logs[i])})
	}
	res := b.SendAlbum(bg, M4ChatID, items, model.SendOptions{QuotedID: M4MsgDoc})
	if len(res) != 4 || res[0].Err != nil || res[3].Err != nil || !errors.Is(res[1].Err, context.Canceled) || !errors.Is(res[2].Err, model.ErrInvalid) {
		t.Fatalf("results %+v", res)
	}
	first, last := msgOf(t, b, M4ChatID, res[0].Message.ID), msgOf(t, b, M4ChatID, res[3].Message.ID)
	if first.Media.AlbumID == "" || first.Media.AlbumID != last.Media.AlbumID || first.Text != "a b" || last.Text != "" ||
		first.ReplyToID != M4MsgDoc || last.ReplyToID != M4MsgDoc {
		t.Fatalf("first %+v %+v\nlast %+v %+v", first, first.Media, last, last.Media)
	}
	if n := sentFiles(t, b); n != 2 {
		t.Fatalf("%d files kept", n)
	}
	// One file is no album.
	one := b.SendAlbum(bg, M4ChatID, items[:1], model.SendOptions{})
	if m := msgOf(t, b, M4ChatID, one[0].Message.ID); m.Media.AlbumID != "" {
		t.Fatalf("album %q of one photo", m.Media.AlbumID)
	}
	for _, r := range b.SendAlbum(bg, "nobody@s.whatsapp.net", items[:1], model.SendOptions{}) {
		if r.Err == nil {
			t.Fatal("sent to an unknown chat")
		}
	}
	ctx, cancel := context.WithCancel(bg)
	cancel()
	if r := b.SendAlbum(ctx, M4ChatID, items[:1], model.SendOptions{}); !errors.Is(r[0].Err, context.Canceled) {
		t.Fatalf("cancelled: %+v", r)
	}
}

func TestFakeDescribeAttachment(t *testing.T) {
	b, att := uploadBackend(t)
	md, err := b.DescribeAttachment(bg, att)
	if err != nil {
		t.Fatal(err)
	}
	m, err := b.SendMedia(bg, M4ChatID, att, model.SendOptions{})
	if err != nil {
		t.Fatal(err)
	}
	sent := *m.Media
	sent.LocalPath, sent.ThumbPath = md.LocalPath, ""
	if md.LocalPath != att.Path || md.Width != 40 || md != sent {
		t.Fatalf("described %+v, sent %+v", md, sent)
	}
	if _, err := b.DescribeAttachment(bg, model.Attachment{Kind: model.KindImage}); !errors.Is(err, model.ErrInvalid) {
		t.Fatalf("no file: %v", err)
	}
	if data, err := b.AttachmentPreview(bg, att); data != nil || err != nil {
		t.Fatalf("preview %d bytes, %v", len(data), err)
	}
	ctx, cancel := context.WithCancel(bg)
	cancel()
	if _, err := b.DescribeAttachment(ctx, att); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
	if _, err := b.AttachmentPreview(ctx, att); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled preview: %v", err)
	}
}
