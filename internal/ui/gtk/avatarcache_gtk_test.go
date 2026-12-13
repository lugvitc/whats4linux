//go:build !race

package gtkui

import (
	"image/color"
	"testing"
)

// Once an avatar's texture exists (its pixels copied into C memory), the
// cache entry lets go of the decoded Go pixels; the cache keeps counting
// the picture's bytes (now the texture's).
func TestAvatarEntryDropsGoPixelsForTexture(t *testing.T) {
	testUI(t)
	c := newAvatarCache(8, 1<<20, 1)
	p := writePNG(t, 64, 64, func(int, int) color.Color { return color.White })
	e, err := c.get(p, 32)
	if err != nil {
		t.Fatal(err)
	}
	if len(e.img.Pix) == 0 {
		t.Fatal("no pixels decoded")
	}
	tex := e.texture()
	if tex == nil {
		t.Fatal("no texture")
	}
	if e.img.Pix != nil {
		t.Error("the entry keeps its Go pixels next to the texture")
	}
	if e.texture() != tex {
		t.Error("the texture is not shared")
	}
	if got, want := c.cost(), int64(32*32*4); got != want {
		t.Errorf("cache cost %d, want %d (the texture's bytes)", got, want)
	}
}
