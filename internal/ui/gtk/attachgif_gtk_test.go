// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gio/v2"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// Files picked with a slow GIF show at once; the GIF is converted in its
// upload bubble, keeps the order, stays out of the photo album and can be
// cancelled there.
func TestAttachGIFUploadQueue(t *testing.T) {
	started := filepath.Join(t.TempDir(), "started")
	gifFFmpegScript(t, "touch '"+started+"'\nexec sleep 60\n")
	e := newAttachEnv(t, true, registerImagePart, registerVideoPart)
	// Keep the GIF above the following album on screen. GTK cannot
	// activate the cancel button while its row is outside the viewport.
	e.v.rootBox.SetSizeRequest(-1, 860)
	sender := &testAlbumSender{e.b, make(chan []model.AlbumItem, 2)}
	e.ctl().deps.service = func() model.MediaService { return sender }
	e.v.Open(chatA)
	pumpUntil(t, "loaded", e.v.Loaded)
	dir := t.TempDir()
	photo := func(name string) string { return writeFile(t, dir, name, pngBytes(t, 8, 8)) }
	one, two, three := photo("1.png"), photo("2.png"), photo("3.png")
	anim := writeFile(t, dir, "anim.gif", attachGIF(t, 8, 8, 10, 10))
	e.ctl().StageResolvedBatch(chatA.ID, func() []string { return []string{one, anim, two, three} }, false)
	pumpUntil(t, "batch", func() bool { b := attachmentBatchOf(e.h).cur; return b != nil && len(b.files) == 4 })
	b := attachmentBatchOf(e.h).cur
	if it := b.files[1].item; it.Name != "anim.gif" || !pictureKind(it.Att.Kind) {
		t.Fatalf("no picture preview for %+v", it)
	}
	if _, err := os.Stat(started); err == nil {
		t.Fatal("converting before Send")
	}
	b.sendAll()
	k := e.v.ctl
	pumpUntil(t, "conversion", func() bool { _, err := os.Stat(started); return err == nil })
	if len(k.uploads) != 3 || k.uploads[0].item.Name != "anim.gif" || len(e.b.all()) != 1 || e.b.all()[0].att.Path != one || len(sender.sent) != 0 {
		t.Fatalf("%d uploads, sent %+v, %d albums", len(k.uploads), e.b.all(), len(sender.sent))
	}
	job := k.uploads[0]
	var overlay *mediaOverlay
	pumpUntil(t, "GIF preview in the bubble", func() bool {
		for v := range playerPartsFor(e.h).video {
			overlay = v.ov
			return v.pic.Paintable() != nil && v.ov.job == job && v.ov.busy.Mapped()
		}
		return false
	})
	if !overlay.busy.Activate() {
		t.Fatal("GIF cancel button inactive")
	}
	pumpUntil(t, "the photos after it", func() bool { return len(k.uploads) == 0 })
	if items := <-sender.sent; len(items) != 2 || items[0].Attachment.Path != two || items[1].Attachment.Path != three {
		t.Fatalf("album %+v", items)
	}
	pumpUntil(t, "outbox empty", func() bool { return len(gifOutbox(t)) == 0 })
	if len(e.b.all()) != 1 || len(e.toasts) != 0 {
		t.Fatalf("the cancelled GIF was sent: %+v, toasts %v", e.b.all(), e.toasts)
	}
}

// A picked GIF in the whole app: sent, it is an animated GIF in the chat.
func TestAttachGIFInApp(t *testing.T) {
	needFFmpeg(t)
	withCacheDir(t)
	path := writeFile(t, t.TempDir(), "anim.gif", attachGIF(t, 40, 30, 10, 10, 10))
	prev := attachChooseFile
	t.Cleanup(func() { attachChooseFile = prev })
	attachChooseFile = func(_ *Host, _ bool, cb func([]*gio.File)) { cb(gfiles(path)) }
	sent := func(u *ui) *model.Media {
		msgs := u.chatView.ctl.msgs
		if len(u.chatView.ctl.uploads) != 0 || len(msgs) == 0 || !msgs[len(msgs)-1].FromMe {
			return nil
		}
		return msgs[len(msgs)-1].Media
	}
	runUISteps(t, m4Fake(t, 20*time.Millisecond), Options{SelectChat: fake.M4ChatID}, steps(
		stepLoaded,
		uiStep{"open", func(u *ui) bool { return u.chatView.ChatID() == fake.M4ChatID && u.chatView.Loaded() }},
		uiStep{"pick", func(u *ui) bool { attachPick(u.c.host(), fake.M4ChatID, false); return true }},
		uiStep{"send", func(u *ui) bool {
			b := attachmentBatchOf(u.c.host()).cur
			if b == nil {
				return false
			}
			b.sendAll()
			return true
		}},
		uiStep{"sent", func(u *ui) bool {
			md := sent(u)
			if md == nil {
				return false
			}
			if !md.GIF || md.Mime != "video/mp4" {
				failf("sent media %+v", *md)
			}
			return true
		}},
		uiStep{"no temp file", func(*ui) bool { return len(gifOutbox(t)) == 0 }},
	)...)
}
