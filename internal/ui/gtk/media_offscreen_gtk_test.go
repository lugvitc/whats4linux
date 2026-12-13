//go:build !race

package gtkui

import (
	"image/color"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

// GtkListView keeps ~200 timeline rows bound but shows (maps) only the
// ones on screen. A bound part that is not on screen holds no picture: it
// loads when mapped and lets go of its pixels when unmapped (the texture
// cache keeps the recent ones, so scrolling back shows them at once).
func TestImagePartPixelsOnlyOnScreen(t *testing.T) {
	testUI(t)
	registerMediaForTest(t)
	dir := t.TempDir()
	c := mediaContext(&stubBackend{})
	p := newImagePart(c.host()).(*mediaPart)
	win := gtk.NewWindow()
	win.SetDefaultSize(400, 400)
	win.SetChild(p.Root())
	t.Cleanup(win.Destroy)

	m := readyImage("a", writeColorPNG(t, dir, "a.png", 64, 48, color.NRGBA{255, 0, 0, 255}), 64, 48)
	// Bound off screen: nothing is loaded.
	if !p.Bind(BubbleBinding{Host: c.host(), Msg: m}) {
		t.Fatal("bind refused")
	}
	if p.shown != nil || len(p.tickets) != 0 {
		t.Fatalf("an unmapped part loads: shown %v, %d tickets", p.shown, len(p.tickets))
	}
	// On screen: it loads.
	win.Present()
	pumpUntil(t, "picture on screen", func() bool { return p.shownFull })
	// Off screen again: the picture and pending loads are dropped.
	win.SetVisible(false)
	pumpUntil(t, "unmapped", func() bool { return !p.root.Mapped() })
	if p.shown != nil || len(p.tickets) != 0 || p.pic.Paintable() != nil {
		t.Fatalf("an unmapped part keeps its picture: shown %v, %d tickets", p.shown, len(p.tickets))
	}
	if !p.bound {
		t.Fatal("unmapping unbound the part")
	}
	// Back on screen: shown again (from the texture cache).
	win.SetVisible(true)
	pumpUntil(t, "picture back", func() bool { return p.shownFull })
	p.Unbind()
}

// Stickers resume from their stored playback when they come back on
// screen (the part drops its frames while off screen).
func TestStickerPartPixelsOnlyOnScreen(t *testing.T) {
	testUI(t)
	registerMediaForTest(t)
	c := mediaContext(&stubBackend{})
	s := newStickerPart(c.host()).(*stickerPart)
	win := showInWindow(t, s.Root())
	m := readyImage("s", absTestdata(t, "anim_lossless.webp"), 96, 96)
	m.Kind = model.KindSticker
	m.Media.Mime = "image/webp"
	s.Bind(BubbleBinding{Host: c.host(), Msg: m})
	pumpUntil(t, "sticker frames", func() bool { return s.tex != nil })
	win.SetVisible(false)
	pumpUntil(t, "unmapped", func() bool { return !s.root.Mapped() })
	if s.tex != nil || s.shown != nil || s.animating() {
		t.Fatal("an unmapped sticker keeps its frames")
	}
	win.SetVisible(true)
	pumpUntil(t, "sticker back", func() bool { return s.tex != nil && s.shownFull })
	s.Unbind()
}

// Gallery tiles too: a tile scrolled off screen lets go of its picture
// and shows it again when it comes back.
func TestGalleryTilePixelsOnlyOnScreen(t *testing.T) {
	testUI(t)
	registerMediaForTest(t)
	dir := t.TempDir()
	c := mediaContext(&stubBackend{})
	tile := newGalleryTile(64, nil)
	win := showInWindow(t, tile.root)
	m := readyImage("g", writeColorPNG(t, dir, "g.png", 64, 48, color.NRGBA{0, 255, 0, 255}), 64, 48)
	tile.bind(c.host(), m.ChatID, m)
	pumpUntil(t, "tile picture", func() bool { return tile.hasThumb })
	win.SetVisible(false)
	pumpUntil(t, "unmapped", func() bool { return !tile.root.Mapped() })
	if tile.hasThumb || tile.pic.Paintable() != nil {
		t.Fatal("an unmapped tile keeps its picture")
	}
	win.SetVisible(true)
	pumpUntil(t, "tile picture back", func() bool { return tile.hasThumb && tile.pic.Paintable() != nil })
	tile.unbind()
}
