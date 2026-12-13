package gtkui

import (
	"image/color"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// WhatsApp avatars are 640×640 JPEGs shown at 28-48 px: they decode at
// the device-pixel size shown (a 640×640 RGBA is 1.6 MB; every bound chat
// row and every group sender bubble held its own copy).
func TestDecodeAvatarAtDisplaySize(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.jpg")
	if err := os.WriteFile(p, quadrantJPEG(t, 640, 640), 0o600); err != nil {
		t.Fatal(err)
	}
	var img decodedImage
	var err error
	n := allocated(func() { img, err = decodeAvatar(p, 96) })
	if err != nil {
		t.Fatal(err)
	}
	if img.W != 96 || img.H != 96 {
		t.Fatalf("decoded %d×%d, want 96×96", img.W, img.H)
	}
	if n > 512<<10 {
		t.Errorf("decoding a 640×640 avatar for 96 px allocated %d KiB", n>>10)
	}
	if got := px(img, 24, 24); !near(got, [4]byte{220, 20, 20, 255}, 12) {
		t.Errorf("top-left %v, want red", got)
	}
}

func TestAvatarCacheShares(t *testing.T) {
	c := newAvatarCache(8, 1<<20, 2)
	dir := t.TempDir()
	p := writePNG(t, 64, 64, func(int, int) color.Color { return color.White })
	a, err := c.get(p, 32)
	if err != nil {
		t.Fatal(err)
	}
	b, err := c.get(p, 32)
	if err != nil || a != b {
		t.Fatalf("same picture and size decoded twice (%v)", err)
	}
	if d, _ := c.get(p, 48); d == a || d.img.W != 48 {
		t.Fatal("another size shares the entry")
	}
	// A changed file (new picture) is decoded again.
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(p, later, later); err != nil {
		t.Fatal(err)
	}
	if e, _ := c.get(p, 32); e == a {
		t.Fatal("a changed file kept the old picture")
	}
	// Errors are not cached.
	if _, err := c.get(filepath.Join(dir, "missing.png"), 32); err == nil {
		t.Fatal("missing file")
	}
	if _, err := c.get(dir, 32); err == nil {
		t.Fatal("directory")
	}
	if _, err := c.get(p, 0); err == nil {
		t.Fatal("zero size")
	}
}

func TestAvatarCacheBounds(t *testing.T) {
	c := newAvatarCache(2, 1<<20, 1)
	var paths []string
	for range 3 {
		paths = append(paths, writePNG(t, 16, 16, func(int, int) color.Color { return color.Black }))
	}
	first, _ := c.get(paths[0], 16)
	c.get(paths[1], 16)
	c.get(paths[2], 16)
	if c.len() != 2 {
		t.Fatalf("%d entries, cap 2", c.len())
	}
	if again, _ := c.get(paths[0], 16); again == first {
		t.Fatal("the oldest entry was not evicted")
	}
	// Cost cap: a picture larger than the whole cache is not kept.
	small := newAvatarCache(8, 100, 1)
	if _, err := small.get(paths[0], 16); err != nil || small.len() != 0 {
		t.Fatalf("over-cost entry cached: %d %v", small.len(), err)
	}
}

func TestAvatarCacheConcurrent(t *testing.T) {
	c := newAvatarCache(16, 1<<20, 2)
	p := writePNG(t, 64, 64, func(int, int) color.Color { return color.White })
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			if e, err := c.get(p, 24); err != nil || e.img.W != 24 {
				t.Errorf("concurrent get: %v", err)
			}
		})
	}
	wg.Wait()
	if c.len() != 1 {
		t.Fatalf("%d entries for one picture", c.len())
	}
}
