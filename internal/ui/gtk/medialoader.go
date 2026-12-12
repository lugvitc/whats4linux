package gtkui

import (
	"slices"
	"sync"

	"github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	glibv2 "github.com/diamondburned/gotk4/pkg/glib/v2"
)

// imageRequest asks the loader for a picture of a file.
type imageRequest struct {
	Path  string
	W, H  int // logical box; multiplied by Scale (the widget's scale factor)
	Scale int
	Fit   fitMode
	Anim  bool // try decodeAnimatedWebP first
}

// key is the texture cache key of r (device pixels).
func (r imageRequest) key() textureKey {
	s := max(r.Scale, 1)
	return textureKey{Path: r.Path, W: r.W * s, H: r.H * s, Fit: r.Fit, Anim: r.Anim}
}

// decodeResult is what a worker hands to the main thread.
type decodeResult struct {
	Img    decodedImage
	Frames []animFrame // nil = still
	Loops  int
}

// decodeRequest decodes k in a worker: an animation when asked for and
// the file is one (falling back to its first frame past the limits or on
// a broken frame), else a still.
func decodeRequest(k textureKey) (decodeResult, error) {
	data, err := readMediaFile(k.Path, defaultLimits.MaxFileBytes)
	if err != nil {
		return decodeResult{}, err
	}
	if k.Anim && isAnimatedWebP(data) {
		if frames, loops, err := decodeAnimatedWebP(data, k.W, k.H, k.Fit, defaultAnimLimits); err == nil {
			return decodeResult{Img: frames[0].Img, Frames: frames, Loops: loops}, nil
		}
	}
	img, err := decodeBytes(data, k.W, k.H, k.Fit, defaultLimits)
	if err != nil {
		return decodeResult{}, err
	}
	return decodeResult{Img: img}, nil
}

// Loader sizes.
const (
	loaderWorkers    = 2
	loaderMaxPending = 64
)

// loadJob is one queued or running decode and the callbacks waiting for it.
type loadJob struct {
	key     textureKey
	waiters map[uint64]func(cachedTexture, error)
	running bool
}

// mediaLoader decodes pictures off the main thread: 2 worker goroutines
// (started on demand, none while idle), a LIFO queue (newest request first:
// the rows the user scrolled to), at most 64 pending jobs (the oldest is
// dropped and its callbacks never run), identical requests deduplicated,
// results cached in the texture cache, callbacks on the main thread (via
// post) only while their ticket is live.
type mediaLoader struct {
	mu      sync.Mutex
	stack   []*loadJob              // queued, newest last
	jobs    map[textureKey]*loadJob // queued or running or posted
	running int                     // jobs being decoded
	posted  int                     // results posted, not yet delivered
	nextID  uint64

	workers, maxPending int
	decode              func(textureKey) (decodeResult, error) // worker goroutine
	wrap                func(decodeResult) cachedTexture       // main thread
	post                func(func())

	cache *lru[textureKey, cachedTexture] // main thread only
}

func newMediaLoader(post func(func()), decode func(textureKey) (decodeResult, error), wrap func(decodeResult) cachedTexture) *mediaLoader {
	return &mediaLoader{
		jobs:       map[textureKey]*loadJob{},
		workers:    loaderWorkers,
		maxPending: loaderMaxPending,
		decode:     decode,
		wrap:       wrap,
		post:       post,
		cache:      newLRU[textureKey, cachedTexture](textureCacheEntries, textureCacheBytes),
	}
}

// mediaLoaderFor is h's loader (one per logged-in session).
func mediaLoaderFor(h *Host) *mediaLoader {
	return hostExt(h, "m4.media.loader", func() *mediaLoader {
		return newMediaLoader(hostPost(h), decodeRequest, wrapTextures)
	})
}

// hostPost is h's main-loop poster (GLib idle when h has none).
func hostPost(h *Host) func(func()) {
	if c := h.Context(); c != nil && c.Post != nil {
		return c.Post
	}
	return func(f func()) { glib.IdleAdd(f) }
}

// Cached returns the cached texture for r (main thread).
func (l *mediaLoader) Cached(r imageRequest) (cachedTexture, bool) {
	return l.cache.Get(r.key())
}

// Load delivers the texture for r to cb on the main thread. A cached
// texture is delivered at once (before Load returns). cancel (idempotent)
// stops cb from running; a queued job nobody waits for any more is
// dropped, a running one still fills the cache.
func (l *mediaLoader) Load(r imageRequest, cb func(t cachedTexture, err error)) (cancel func()) {
	k := r.key()
	if t, ok := l.cache.Get(k); ok {
		cb(t, nil)
		return func() {}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.nextID++
	id := l.nextID
	j := l.jobs[k]
	switch {
	case j == nil:
		j = &loadJob{key: k, waiters: map[uint64]func(cachedTexture, error){}}
		l.jobs[k] = j
		l.stack = append(l.stack, j)
		if len(l.stack) > l.maxPending {
			oldest := l.stack[0]
			l.stack = slices.Delete(l.stack, 0, 1)
			delete(l.jobs, oldest.key)
		}
	case !j.running && j.waiters != nil: // queued: move to the top
		if i := slices.Index(l.stack, j); i >= 0 {
			l.stack = append(slices.Delete(l.stack, i, i+1), j)
		}
	}
	if j.waiters == nil { // delivered meanwhile (cannot happen on the main thread)
		j.waiters = map[uint64]func(cachedTexture, error){}
	}
	j.waiters[id] = cb
	l.kickLocked()
	return func() { l.cancel(j, id) }
}

func (l *mediaLoader) cancel(j *loadJob, id uint64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if j.waiters == nil {
		return
	}
	delete(j.waiters, id)
	if len(j.waiters) > 0 || j.running || l.jobs[j.key] != j {
		return
	}
	delete(l.jobs, j.key)
	if i := slices.Index(l.stack, j); i >= 0 {
		l.stack = slices.Delete(l.stack, i, i+1)
	}
}

// kickLocked starts workers for queued jobs (newest first).
func (l *mediaLoader) kickLocked() {
	for l.running < l.workers && len(l.stack) > 0 {
		j := l.stack[len(l.stack)-1]
		l.stack = l.stack[:len(l.stack)-1]
		j.running = true
		l.running++
		go l.work(j)
	}
}

func (l *mediaLoader) work(j *loadJob) {
	res, err := l.decode(j.key)
	l.mu.Lock()
	l.running--
	l.posted++
	l.kickLocked()
	l.mu.Unlock()
	l.post(func() { l.finish(j, res, err) })
}

// finish runs on the main thread: wrap, cache, deliver to live waiters.
func (l *mediaLoader) finish(j *loadJob, res decodeResult, err error) {
	l.mu.Lock()
	l.posted--
	if l.jobs[j.key] == j {
		delete(l.jobs, j.key)
	}
	waiters := j.waiters
	j.waiters = nil
	l.mu.Unlock()
	var t cachedTexture
	if err == nil {
		t = l.wrap(res)
		l.cache.Add(j.key, t, t.Cost)
	}
	ids := make([]uint64, 0, len(waiters))
	for id := range waiters {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		cb := waiters[id]
		safeCall("media load callback", func() { cb(t, err) })
	}
}

// Idle reports that no work is queued, running or waiting for delivery
// (screenshot readiness).
func (l *mediaLoader) Idle() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.stack) == 0 && l.running == 0 && l.posted == 0
}

// wrapTextures turns decoded pixels into GdkMemoryTextures (main thread).
func wrapTextures(d decodeResult) cachedTexture {
	if len(d.Frames) > 0 {
		t := cachedTexture{Loops: d.Loops, W: d.Frames[0].Img.W, H: d.Frames[0].Img.H}
		t.Frames = make([]animatedFrame, len(d.Frames))
		for i, f := range d.Frames {
			t.Frames[i] = animatedFrame{Tex: memoryTexture(f.Img), Delay: f.Delay}
			t.Cost += f.Img.Bytes()
		}
		t.Tex = t.Frames[0].Tex
		return t
	}
	return cachedTexture{Tex: memoryTexture(d.Img), W: d.Img.W, H: d.Img.H, Cost: d.Img.Bytes()}
}

// memoryTexture wraps premultiplied RGBA pixels without copying them (the
// slice is never written again).
func memoryTexture(img decodedImage) gdk.Texturer {
	if img.W <= 0 || img.H <= 0 || len(img.Pix) < img.Stride*img.H || len(img.Pix) == 0 {
		return nil
	}
	return gdk.NewMemoryTexture(img.W, img.H, gdk.MemoryR8G8B8A8Premultiplied,
		glibv2.NewBytesWithGo(img.Pix), uint(img.Stride))
}
