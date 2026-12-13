//go:build !race

package gtkui

import (
	"bytes"
	"image/color"
	"image/png"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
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

// A video poster is the embedded preview (about 100 px): it is decoded at
// its own size and GtkPicture scales it into the box, like an image's
// thumbnail; upscaled into the 330 px box first it took 8× the pixels.
func TestVideoPosterKeepsThumbnailSize(t *testing.T) {
	testUI(t)
	registerMediaForTest(t)
	dir := t.TempDir()
	c := mediaContext(&stubBackend{})
	v := newVideoPart(c.host()).(*videoPart)
	showInWindow(t, v.Root())
	thumb := writeColorPNG(t, dir, "poster.png", 96, 54, color.NRGBA{0, 0, 255, 255})
	m := model.Message{ID: "v", ChatID: "c@s.whatsapp.net", Kind: model.KindVideo,
		Media: &model.Media{Mime: "video/mp4", Width: 1920, Height: 1080, State: model.MediaRemote, ThumbPath: thumb, Duration: 5}}
	if !v.Bind(BubbleBinding{Host: c.host(), Msg: m}) {
		t.Fatal("bind refused")
	}
	pumpUntil(t, "poster", func() bool { return v.thumb != nil && v.thumb.Tex != nil })
	if s := max(v.pic.ScaleFactor(), 1); v.thumb.W > 96*s || v.thumb.H > 54*s {
		t.Errorf("poster decoded at %d×%d from a 96×54 preview", v.thumb.W, v.thumb.H)
	}
	v.Unbind()
}

// Texture pixels live in C memory (a copy): the decoded Go buffer is
// garbage as soon as the texture exists, so cached and shown pictures do
// not count towards the Go heap (whose GC target is twice the live heap).
func TestMemoryTextureOwnsItsPixels(t *testing.T) {
	testUI(t)
	img := decodedImage{W: 64, H: 32, Stride: 256, Pix: make([]byte, 256*32)}
	for i := range img.Pix {
		img.Pix[i] = 0x7f
		if i%4 == 3 {
			img.Pix[i] = 0xff // opaque grey
		}
	}
	var freed atomic.Bool
	runtime.AddCleanup(&img.Pix[0], func(int) { freed.Store(true) }, 0)
	tex := memoryTexture(img)
	if tex == nil {
		t.Fatal("no texture")
	}
	img.Pix = nil
	for i := 0; i < 20 && !freed.Load(); i++ {
		runtime.GC()
		pumpFor(10 * time.Millisecond)
	}
	if !freed.Load() {
		t.Fatal("a live texture keeps its Go pixel buffer")
	}
	var pngData []byte
	gdk.BaseTexture(tex).SaveToPNGBytes().Use(func(b []byte) { pngData = append([]byte(nil), b...) })
	got, err := png.Decode(bytes.NewReader(pngData))
	if err != nil {
		t.Fatal(err)
	}
	if r, g, b, a := got.At(63, 31).RGBA(); r>>8 != 0x7f || g>>8 != 0x7f || b>>8 != 0x7f || a>>8 != 0xff {
		t.Fatalf("texture pixel %x %x %x %x, want opaque 0x7f grey", r>>8, g>>8, b>>8, a>>8)
	}
	runtime.KeepAlive(tex)
}
