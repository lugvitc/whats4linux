package gtkui

import (
	"errors"
	"fmt"
	"os"
	"sync"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// Avatar pictures (WhatsApp sends 640×640 JPEGs) are decoded at the
// device-pixel size they are shown at and shared: one entry per file
// version and size, whichever widgets show it (chat rows, the chat header,
// group sender bubbles, member lists). Each widget used to decode its own
// full-size copy (1.6 MB per 640×640 picture).

// avatarKey identifies a decoded avatar: the file version and the size.
type avatarKey struct {
	path  string
	px    int // device pixels a side
	size  int64
	mtime int64
}

// avatarEntry is a decoded avatar. img is set before the entry is
// published (with its pixels already copied into C memory by the worker);
// tex is created from it on the main thread (texture) without copying,
// then drops the reference to img's bytes. The cache counts the picture's
// bytes either way.
type avatarEntry struct {
	img decodedImage
	tex gdk.Texturer
}

// texture is e's picture as a texture, created once and shared (main
// thread only).
func (e *avatarEntry) texture() gdk.Texturer {
	if e.tex == nil {
		if e.tex = memoryTexture(e.img); e.tex != nil {
			e.img.Pix = nil
			e.img.bytes = nil
		}
	}
	return e.tex
}

// avatarCache is a bounded LRU of decoded avatars, safe for concurrent
// use; at most sem decodes run at once.
type avatarCache struct {
	mu  sync.Mutex
	lru *lru[avatarKey, *avatarEntry]
	sem chan struct{}
}

func newAvatarCache(entries int, bytes int64, decoders int) *avatarCache {
	return &avatarCache{lru: newLRU[avatarKey, *avatarEntry](entries, bytes), sem: make(chan struct{}, max(decoders, 1))}
}

// Avatar cache caps: 512 pictures (a 48 px chat-row avatar at scale 2 is
// 36 KiB), 24 MiB of pictures (Go pixels until a texture exists, then the
// texture's C copy).
var avatars = newAvatarCache(512, 24<<20, 4)

// cost is the bytes of the cached pictures.
func (c *avatarCache) cost() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lru.Cost()
}

// len is the number of cached pictures.
func (c *avatarCache) len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lru.Len()
}

// get returns the avatar at path decoded at px×px device pixels (centre
// square), from the cache or decoded now. Worker goroutines only (disk).
func (c *avatarCache) get(path string, px int) (*avatarEntry, error) {
	if px <= 0 || px > maxBoxSide {
		return nil, fmt.Errorf("avatar: size %d", px)
	}
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, errors.New("avatar: not a regular file")
	}
	k := avatarKey{path: path, px: px, size: fi.Size(), mtime: fi.ModTime().UnixNano()}
	if e, ok := c.lookup(k); ok {
		return e, nil
	}
	c.sem <- struct{}{}
	defer func() { <-c.sem }()
	if e, ok := c.lookup(k); ok { // decoded while this one waited
		return e, nil
	}
	img, err := decodeAvatar(path, px)
	if err != nil {
		return nil, err
	}
	cost := img.Bytes()
	img.prepareBytes()
	e := &avatarEntry{img: img}
	c.mu.Lock()
	defer c.mu.Unlock()
	if old, ok := c.lru.Get(k); ok {
		return old, nil
	}
	c.lru.Add(k, e, cost)
	return e, nil
}

func (c *avatarCache) lookup(k avatarKey) (*avatarEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lru.Get(k)
}

// avatarLimits bound an avatar file.
var avatarLimits = decodeLimits{MaxFileBytes: maxAvatarBytes, MaxSourcePixels: maxAvatarSide * maxAvatarSide, MaxSide: maxAvatarSide}

// decodeAvatar decodes the centre square of the image at path into px×px
// device pixels (JPEGs at their DCT-scaled size; see decodeBytes).
func decodeAvatar(path string, px int) (decodedImage, error) {
	data, err := readMediaFile(path, maxAvatarBytes)
	if err != nil {
		return decodedImage{}, err
	}
	return decodeBytes(data, px, px, fitCover, avatarLimits)
}

// avatarPx is the device-pixel side of a size×size avatar shown at scale.
func avatarPx(size, scale int) int { return size * max(scale, 1) }

// widgetScale is w's scale factor (at least 1); a variable for tests.
var widgetScale = func(w gtk.Widgetter) int { return max(gtk.BaseWidget(w).ScaleFactor(), 1) }

// onScaleFactor runs f when w's scale factor changes (the window moved to
// a screen of another scale): avatars decoded at display size reload.
func onScaleFactor(w gtk.Widgetter, f func()) {
	gtk.BaseWidget(w).NotifyProperty("scale-factor", f)
}
