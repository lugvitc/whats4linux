//go:build !race

package gtkui

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

func TestAlbumPair(t *testing.T) {
	testUI(t)
	registerMediaForTest(t)
	w := newTimelineRow(mediaContext(&stubBackend{}))
	now := time.Now()
	var msgs []model.Message
	for _, name := range []string{"progressive.jpg", "alpha.png"} {
		m := readyImage(name, absTestdata(t, name), 400, 400)
		m.Media.AlbumID = "pair"
		m.FromMe, m.At, m.Status = true, now, model.StatusSent
		msgs = append(msgs, m)
	}
	msgs[1].Text = "This caption should wrap inside the photo column even on a very wide screen."
	w.bind(view.AlbumRows(view.BuildRows(msgs, now))[1], false)
	win := showInWindow(t, w.root)
	win.SetDefaultSize(1000, 600)
	a := w.parts.slots[SlotContent].parts["media.album"].(*albumPart)
	pumpUntil(t, "wide album row", func() bool { return w.row.Width() >= 800 && a.root.Width() > 0 })
	if len(a.tiles) != 2 || a.root.Width() != view.MediaMaxW || w.text.Width() > view.MediaMaxW || w.text.Text() != msgs[1].Text {
		t.Fatalf("album width %d, caption %q width %d", a.root.Width(), w.text.Text(), w.text.Width())
	}
	for i, tile := range a.tiles {
		root := gtk.BaseWidget(tile.Root())
		if root.Width() != view.MediaMaxW || root.Height() != view.MediaMaxW/2 {
			t.Fatalf("tile %d has size %dx%d", i, root.Width(), root.Height())
		}
		centerY := float64(a.root.Height()) * float64(2*i+1) / 4
		x, y, ok := pointIn(a.root, w.bubble, float64(a.root.Width())/2, centerY)
		if m := w.albumItemAt(x, y); !ok || m == nil || m.ID != msgs[i].ID {
			t.Fatalf("wrong target for stacked tile %d", i)
		}
	}
}

func TestAlbumHistoryGrid(t *testing.T) {
	testUI(t)
	registerPlayerForTest(t)
	auto := mediaAutoDownload
	mediaAutoDownload = false
	t.Cleanup(func() { mediaAutoDownload = auto })
	c := mediaContext(&stubBackend{})
	c.Dark = func() bool { return true }
	w := newTimelineRow(c)
	w.root.AddCSSClass("dark")
	useAppCSS(t, w.root)
	start := time.Date(2026, 12, 23, 22, 58, 27, 0, time.Local)
	var msgs []model.Message
	for i, sec := range []int{0, 28, 40, 105} {
		path := absTestdata(t, []string{"progressive.jpg", "alpha.png", "still.webp", "progressive.jpg"}[i])
		m := readyImage(string(rune('a'+i)), path, 720, 1280)
		m.FromMe, m.At, m.Status = true, start.Add(time.Duration(sec)*time.Second), model.StatusSent
		m.Media.ThumbPath, m.Media.LocalPath, m.Media.State = path, "", model.MediaRemote
		m.Media.Size = 823 * 1024
		msgs = append(msgs, m)
	}
	bind := func() { w.bind(view.AlbumRows(view.BuildRows(msgs, start))[1], false) }
	bind()
	win := showInWindow(t, w.root)
	win.SetDefaultSize(650, 420)
	a, ok := w.parts.slots[SlotContent].parts["media.album"].(*albumPart)
	if !ok || w.body.Visible() || len(a.stamps) != 4 || len(a.tiles) != 4 {
		t.Fatal("expected a single grid with four individual timestamps")
	}
	pumpUntil(t, "album thumbnails", func() bool {
		for _, tile := range a.tiles {
			if tile.(*mediaPart).shown == nil {
				return false
			}
		}
		return true
	})
	shot := func(name string) {
		if dir := os.Getenv("W4L_MEDIA_SHOTS"); dir != "" {
			pumpFor(120 * time.Millisecond)
			if err := saveWidgetPNG(w.root, w.root.Width(), w.root.Height(), filepath.Join(dir, name+".png")); err != nil {
				t.Fatal(err)
			}
		}
	}
	shot("album")
	for i, stamp := range a.stamps {
		if stamp.time.Text() != view.MessageTime(msgs[i].At) || !stamp.ticks.Visible() || stamp.status != model.StatusSent {
			t.Fatalf("wrong tile metadata at %d", i)
		}
	}
	first := a.tiles[0].(*mediaPart)
	if first.sizeBadge == nil || first.sizeBadge.Text() != "823 KB" || first.ov.root.HAlign() != gtk.AlignStart {
		t.Fatal("missing file size or misplaced download action")
	}
	gen := first.gen
	msgs[0].Status = model.StatusRead
	bind()
	if a.stamps[0].status != model.StatusRead || a.stamps[1].status != model.StatusSent || first.gen != gen {
		t.Fatal("receipt update reloaded a picture or affected a neighbour")
	}
	md := *msgs[0].Media
	md.State, md.Progress = model.MediaDownloading, 25
	msgs[0].Media = &md
	bind()
	if first.ov.root.HAlign() != gtk.AlignCenter || first.ov.root.VAlign() != gtk.AlignCenter || !first.ov.busy.Visible() {
		t.Fatal("downloading tile should centre its cancel control")
	}
	v := videoMsg("v", "", false, model.MediaRemote)
	v.At, v.Media.Width, v.Media.Height, v.Media.Duration = start, 576, 1024, 26*time.Second
	v.Media.ThumbPath = absTestdata(t, "progressive.jpg")
	w.bind(msgRow(v), false)
	if len(a.stamps) != 0 || w.body.Visible() {
		t.Fatal("stale tile footer")
	}
	shot("video")
	w.bind(msgRow(model.Message{Kind: model.KindText, Text: "A message", ID: "text"}), false)
	if !w.body.Visible() {
		t.Fatal("text footer never returned")
	}
	w.release()
}

func TestAlbumGrid(t *testing.T) {
	testUI(t)
	registerMediaForTest(t)
	registerMessageMenuCore()
	stubPopups(t)
	c := mediaContext(&stubBackend{})
	w := newTimelineRow(c)
	var msgs []model.Message
	for i, name := range []string{"still.webp", "progressive.jpg", "alpha.png"} {
		m := readyImage(name, absTestdata(t, name), 680, 460)
		m.Media.AlbumID = "parent"
		m.FromMe = true
		m.At = time.Now()
		m.Status = model.StatusSent
		if i == 2 {
			m.Text = "test"
		}
		msgs = append(msgs, m)
	}
	row := view.AlbumRows(view.BuildRows(msgs, time.Now()))[1]
	w.bind(row, false)
	win := showInWindow(t, w.root)
	appCSS(t, win) // the bubble has padding
	win.SetDefaultSize(650, 490)
	a := w.parts.slots[SlotContent].parts["media.album"].(*albumPart)
	if len(a.tiles) != 3 || w.text.Text() != "test" {
		t.Fatalf("album: %d, caption %q", len(a.tiles), w.text.Text())
	}
	pumpUntil(t, "all album tiles", func() bool {
		for _, tile := range a.tiles {
			p := tile.(*mediaPart)
			if p.shown == nil || !p.root.Mapped() {
				return false
			}
		}
		return true
	})
	for i, tile := range a.tiles {
		root := gtk.BaseWidget(tile.Root())
		x, y, ok := pointIn(root, w.bubble, float64(root.Width())/2, float64(root.Height())/2)
		m := w.albumItemAt(x, y)
		if !ok || m == nil || m.ID != msgs[i].ID {
			t.Fatalf("wrong target for tile %d", i)
		}
		// A right click on its right edge is for this file as well.
		x, y, _ = pointIn(root, w.menu.right.Widget(), float64(root.Width())-1, float64(root.Height())/2)
		w.menu.right.Emit("pressed", 1, x, y)
		if c := w.menu.child; c == nil || c.ID != msgs[i].ID {
			t.Errorf("right click on the edge of tile %d is for %v", i, c)
		}
	}
	changed := msgs[2]
	changed.Status = model.StatusRead
	msgs[2] = changed
	if timelineRowEqual(row, view.AlbumRows(view.BuildRows(msgs, time.Now()))[1]) {
		t.Fatal("child update missed")
	}
	first := a.tiles[0].(*mediaPart)
	gen := first.gen
	msgs[0].Status = model.StatusRead
	w.bind(view.AlbumRows(view.BuildRows(msgs, time.Now()))[1], false)
	if w.status != model.StatusSent {
		t.Fatal("album marked read while one item is still sent")
	}
	msgs[1].Status = model.StatusRead
	w.bind(view.AlbumRows(view.BuildRows(msgs, time.Now()))[1], false)
	if w.status != model.StatusRead || a.tiles[0] != first || first.gen != gen {
		t.Fatal("receipt update missed or caused a reload")
	}
	w.bind(msgRow(msgs[0]), false)
	if len(a.tiles) != 0 || a.root.Visible() {
		t.Fatal("album tiles survived row recycling")
	}
}

type testAlbumSender struct {
	*attachBackend
	sent chan []model.AlbumItem
}

func (s *testAlbumSender) SendAlbum(_ context.Context, _ string, items []model.AlbumItem, _ model.SendOptions) []model.AlbumResult {
	s.sent <- items
	out := make([]model.AlbumResult, len(items))
	for i, it := range items {
		id := it.Attachment.Path
		if model.UploadFrom(it.Context).BeginSend(id) {
			out[i].Message.ID = id
		}
	}
	return out
}

func TestAlbumQueue(t *testing.T) {
	e := newAttachEnv(t, true)
	sender := &testAlbumSender{e.b, make(chan []model.AlbumItem, 2)}
	e.ctl().deps.service = func() model.MediaService { return sender }
	e.v.Open(chatA)
	pumpUntil(t, "loaded", e.v.Loaded)
	files := []batchFile{{item: imageItem("one", false)}, {item: imageItem("two", false), caption: "two"}}
	e.v.ctl.queueUploads(e.ctl(), files, model.SendOptions{})
	e.v.ctl.queueUploads(e.ctl(), files, model.SendOptions{})
	pumpUntil(t, "two batches", func() bool { return len(e.v.ctl.uploads) == 0 })
	if len(sender.sent) != 2 {
		t.Fatal("separate batches combined")
	}
	for range 2 {
		items := <-sender.sent
		if len(items) != 2 || items[0].Attachment.Path != "one" || items[1].Attachment.Caption != "two" {
			t.Fatalf("bad batch %#v", items)
		}
	}
}
