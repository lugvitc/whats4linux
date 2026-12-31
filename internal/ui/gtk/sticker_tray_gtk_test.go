//go:build !race

package gtkui

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/lugvitc/whats4linux/internal/model"
)

type stickerBackend struct {
	*attachBackend
	path string
	fav  chan string
}

func (b *stickerBackend) Stickers(ctx context.Context) ([]model.Sticker, error) {
	var all []model.Sticker
	for i := range 37 {
		all = append(all, model.Sticker{ID: strconv.Itoa(i), LastSent: int64(i), Favorite: i == 2})
	}
	return all, nil
}
func (b *stickerBackend) StickerPath(_ context.Context, id string) (string, error) {
	if id == "1" {
		return "", model.ErrExpired
	}
	return b.path, nil
}
func (b *stickerBackend) SetStickerFavorite(_ context.Context, id string, on bool) error {
	if on {
		b.fav <- id
	}
	return nil
}

func TestStickerTray(t *testing.T) {
	memoryEmojiState(t)
	e := newAttachEnv(t, true, registerEmojiComposer)
	b := &stickerBackend{e.b, absTestdata(t, "anim.webp"), make(chan string, 1)}
	e.c.Backend = b
	win := gtk.BaseWidget(e.v.Root).Root().Cast().(*gtk.Window)
	css := newCSSManager(gtk.BaseWidget(win).Display(), "", "")
	if err := css.start(); err != nil {
		t.Fatal(err)
	}
	defer css.stop()
	win.SetDefaultSize(850, 620)
	e.v.Open(chatA)
	pumpUntil(t, "chat loaded", e.v.Loaded)
	e.v.input.buf.SetText("keep this draft")
	btn := composerEmojiButton(e.h)
	btn.open()
	tray := btn.stickers
	if tray == nil {
		t.Fatal("missing sticker tab")
	}
	pumpUntil(t, "emoji tab", func() bool { return tray.root.Height() >= emojiTrayHeight })
	emojiHeight := tray.root.Height()
	tray.stickers.Emit("clicked")
	pumpUntil(t, "sticker thumbnails", func() bool {
		return len(tray.tiles) > 2 && tray.tiles[0].path != "" && tray.tiles[1].send.HasCSSClass("sticker-unavailable")
	})
	pumpFor(50 * time.Millisecond)
	if tray.root.Height() != emojiHeight || !tray.pages.Visible() {
		t.Fatalf("sticker height %d, emoji height %d, paging visible %v", tray.root.Height(), emojiHeight, tray.pages.Visible())
	}
	if len(tray.tiles) > 21 || !tray.next.Sensitive() || tray.tiles[1].send.Sensitive() {
		t.Fatal("unbounded page or unavailable tile")
	}
	if tray.empty.Visible() || !tray.filters[stickersAll].HasCSSClass("active") {
		t.Fatal("expected the populated All filter")
	}
	tray.next.Emit("clicked")
	if tray.page != 1 {
		t.Fatal("not paged")
	}
	tray.filters[stickersRecent].Emit("clicked")
	if tray.tiles[0].st.ID != "36" {
		t.Fatal("recency order")
	}
	tray.tiles[0].star.Emit("clicked")
	pumpUntil(t, "favorite", func() bool { return len(tray.tiles) != 0 && tray.tiles[0].st.Favorite })
	if <-b.fav != "36" {
		t.Fatal("wrong favorite")
	}
	tray.filters[stickersFavorites].Emit("clicked")
	pumpUntil(t, "favorites", func() bool { return len(tray.tiles) == 2 && tray.tiles[0].path != "" })
	if tray.pages.Visible() {
		t.Fatal("pagination shown for a single page")
	}
	for len(tray.tiles) > 0 {
		n := len(tray.tiles)
		tray.tiles[0].star.Emit("clicked")
		pumpUntil(t, "remove favorite", func() bool { return len(tray.tiles) < n })
	}
	if !tray.empty.Visible() || tray.status.Text() == "" || tray.grid.Visible() || tray.pages.Visible() {
		t.Fatal("expected the empty favorites hint without the grid or pager")
	}
	tray.filters[stickersAll].Emit("clicked")
	pumpUntil(t, "return to all", func() bool { return len(tray.tiles) > 0 && tray.tiles[0].path != "" })
	tray.tiles[0].send.Emit("clicked")
	pumpUntil(t, "sticker delivered", func() bool { return len(e.b.recSender.all()) == 1 && len(e.v.ctl.uploads) == 0 })
	sent := e.b.recSender.all()[0]
	if sent.chatID != chatA.ID || sent.att.Kind != model.KindSticker || sent.att.Path != b.path || sent.att.Caption != "" || e.v.input.text() != "keep this draft" {
		t.Fatalf("sent %+v draft %q", sent, e.v.input.text())
	}
	pumpUntil(t, "picker released", func() bool { return len(tray.tiles) == 0 && tray.all == nil })
}

func TestStickerBatchToggle(t *testing.T) {
	e := newAttachEnv(t, true)
	e.v.Open(chatA)
	pumpUntil(t, "chat loaded", e.v.Loaded)
	it := stagedItem{Att: model.Attachment{Kind: model.KindImage, Path: absTestdata(t, "still.webp"), Mime: "image/webp"}, Name: "sticker.webp"}
	e.v.input.setText("chat draft")
	openAttachmentBatch(e.ctl(), chatA.ID, []stagedItem{it})
	b := attachmentBatchOf(e.h).cur
	if !b.sticker.Visible() || b.sticker.Active() {
		t.Fatal("WebP must start as photo")
	}
	b.input.setText("draft")
	b.sticker.SetActive(true)
	if b.caption.Visible() || b.files[0].item.Att.Kind != model.KindSticker {
		t.Fatal("not a sticker")
	}
	b.sticker.SetActive(false)
	if !b.caption.Visible() || b.input.displayText() != "draft" {
		t.Fatal("lost caption")
	}
	b.sticker.SetActive(true)
	b.sendAll()
	if e.v.input.text() != "chat draft" {
		t.Fatal("sticker consumed the unsent chat draft")
	}
	pumpUntil(t, "sent sticker", func() bool { return len(e.b.recSender.all()) == 1 })
	sent := e.b.recSender.all()[0]
	if sent.att.Kind != model.KindSticker || sent.att.Caption != "" {
		t.Fatal("wrong send", sent)
	}
	pumpFor(20 * time.Millisecond)
}
