package gtkui

import (
	"context"
	"errors"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	glibv2 "github.com/diamondburned/gotk4/pkg/glib/v2"

	"github.com/lugvitc/whats4linux/internal/imaging"
)

// imageRequest asks the loader for a picture of a file.
type imageRequest struct {
	ChatID string // empty for media outside a chat
	Path   string
	W, H   int // logical box; multiplied by Scale (the widget's scale factor)
	Scale  int
	Fit    fitMode
	Anim   bool // try decodeAnimatedWebP first
}

// key is the texture cache key of r (device pixels).
func (r imageRequest) key() textureKey {
	s := max(r.Scale, 1)
	return textureKey{ChatID: r.ChatID, Path: r.Path, W: r.W * s, H: r.H * s, Fit: r.Fit, Anim: r.Anim}
}

// decodeResult is what a worker hands to the main thread.
type decodeResult struct {
	Img    decodedImage
	Frames []animFrame // nil = still
	Loops  int
}

// decodeRequest decodes k in a worker: an animation when asked for and
// the file is one, else a still. The decode first reserves its estimated
// memory in decodeMemBudget (refused when it can never fit). An animation
// over its limits is retried at half the size (HiDPI boxes: lower-res
// frames that GtkPicture scales up) before falling back to the first
// frame.
func decodeRequest(k textureKey) (decodeResult, error) {
	return decodeRequestCtx(context.Background(), k)
}

// decodeRequestCtx is decodeRequest whose wait for the memory budget ends
// with ctx (the loader cancels it when nobody waits for the picture).
func decodeRequestCtx(ctx context.Context, k textureKey) (decodeResult, error) {
	f, fi, err := openMediaFile(k.Path, defaultLimits.MaxFileBytes)
	if err != nil {
		return decodeResult{}, err
	}
	defer f.Close()
	head, err := readMediaHead(f, fi.Size())
	if err != nil {
		return decodeResult{}, err
	}
	if sniffFormat(head) == formatJPEG {
		r, err := decodeJPEGRequest(ctx, jpegInput{f: f, head: head}, k)
		if !errors.Is(err, imaging.ErrUnsupported) {
			return r, err
		}
		// CMYK/YCCK: image/jpeg on the whole file below.
	}
	data, err := readOpenFile(f, fi, k.Path, defaultLimits.MaxFileBytes)
	if err != nil {
		return decodeResult{}, err
	}
	if k.Anim && isAnimatedWebP(data) {
		if r, ok := decodeAnimRequest(ctx, data, k); ok {
			return r, nil
		}
		if err := ctx.Err(); err != nil {
			return decodeResult{}, err
		}
	}
	cost, err := decodeCost(data, false, defaultLimits, defaultAnimLimits)
	if err != nil {
		return decodeResult{}, err
	}
	if err := decodeMemBudget.acquireCtx(ctx, cost); err != nil {
		return decodeResult{}, err
	}
	defer decodeMemBudget.release(cost)
	img, err := decodeBytes(data, k.W, k.H, k.Fit, defaultLimits)
	if err != nil {
		return decodeResult{}, err
	}
	return decodeResult{Img: img}, nil
}

// decodeJPEGRequest decodes a JPEG streamed from its file (libjpeg reads
// it in 64 KiB chunks) within the decode budget. imaging.ErrUnsupported
// (CMYK/YCCK) asks for the image/jpeg fallback.
func decodeJPEGRequest(ctx context.Context, in jpegInput, k textureKey) (decodeResult, error) {
	cost, err := jpegDecodeCost(in, k)
	if err != nil {
		return decodeResult{}, err
	}
	if err := decodeMemBudget.acquireCtx(ctx, cost); err != nil {
		return decodeResult{}, err
	}
	defer decodeMemBudget.release(cost)
	src, orient, err := decodeJPEGFor(in, k.W, k.H, k.Fit, defaultLimits)
	if err != nil {
		return decodeResult{}, err
	}
	return decodeResult{Img: scaleInto(src, k.W, k.H, k.Fit, orient)}, nil
}

// minAnimBox is the smallest box an animation is retried at.
const minAnimBox = 48

// decodeAnimRequest decodes an animation into k's box, halving the box
// while the frames do not fit the limits; false falls back to a still.
func decodeAnimRequest(ctx context.Context, data []byte, k textureKey) (decodeResult, bool) {
	cost, err := decodeCost(data, true, defaultLimits, defaultAnimLimits)
	if err != nil || decodeMemBudget.acquireCtx(ctx, cost) != nil {
		return decodeResult{}, false
	}
	defer decodeMemBudget.release(cost)
	for w, h := k.W, k.H; ; w, h = w/2, h/2 {
		frames, loops, err := decodeAnimatedWebP(data, w, h, k.Fit, defaultAnimLimits)
		if err == nil {
			return decodeResult{Img: frames[0].Img, Frames: frames, Loops: loops}, true
		}
		if !errors.Is(err, ErrTooLarge) || w/2 < minAnimBox || h/2 < minAnimBox {
			return decodeResult{}, false
		}
	}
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
	evicted bool               // chat left while this job was pending
	stop    context.CancelFunc // ends a running job's wait for the decode budget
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
	decode              func(context.Context, textureKey) (decodeResult, error) // worker goroutine
	prepare             func(*decodeResult)                                     // worker goroutine, optional (copies pixels into GBytes)
	wrap                func(decodeResult) cachedTexture                        // main thread
	post                func(func())

	cache *lru[textureKey, cachedTexture] // main thread only, nil for uncached full-size previews

	// Decode failures by key, valid while the file keeps its size and
	// mtime (guarded by mu): a corrupt file is not decoded again on every
	// rebind. stat nil disables it.
	stat     func(string) (os.FileInfo, error)
	failures *lru[textureKey, decodeFailure]
}

// decodeFailure is a remembered decode error of one file version.
type decodeFailure struct {
	mtime time.Time
	size  int64
	err   error
}

// errLoadDropped is delivered to the waiters of a job dropped from a full
// queue: the picture was not decoded, ask again when shown.
var errLoadDropped = errors.New("media: load dropped from a full queue")

const loaderFailures = 256

func newMediaLoader(post func(func()), decode func(textureKey) (decodeResult, error), wrap func(decodeResult) cachedTexture) *mediaLoader {
	return newMediaLoaderCtx(post, func(_ context.Context, k textureKey) (decodeResult, error) { return decode(k) }, wrap)
}

// newMediaLoaderCtx is newMediaLoader with a cancellable decode.
func newMediaLoaderCtx(post func(func()), decode func(context.Context, textureKey) (decodeResult, error), wrap func(decodeResult) cachedTexture) *mediaLoader {
	return &mediaLoader{
		jobs:       map[textureKey]*loadJob{},
		workers:    loaderWorkers,
		maxPending: loaderMaxPending,
		decode:     decode,
		wrap:       wrap,
		post:       post,
		cache:      newLRU[textureKey, cachedTexture](textureCacheEntries, textureCacheBytes),
		failures:   newLRU[textureKey, decodeFailure](loaderFailures, loaderFailures),
	}
}

// mediaLoaderFor is h's loader (one per logged-in session).
func mediaLoaderFor(h *Host) *mediaLoader {
	return hostExt(h, "m4.media.loader", func() *mediaLoader {
		l := newMediaLoaderCtx(hostPost(h), decodeRequestCtx, wrapTextures)
		l.prepare = prepareDecodeBytes
		l.stat = os.Stat
		return l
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
	if l.cache == nil {
		return cachedTexture{}, false
	}
	return l.cache.Get(r.key())
}

// adopt lets requests for the file to be served at once with what is
// cached of the file from (main thread).
func (l *mediaLoader) adopt(chatID, from, to string) {
	if l.cache == nil || from == "" || to == "" || from == to {
		return
	}
	type entry struct {
		k textureKey
		*lruItem[textureKey, cachedTexture]
	}
	var found []entry
	for k, it := range l.cache.items {
		if k.ChatID == chatID && k.Path == from {
			k.Path = to
			found = append(found, entry{k, it})
		}
	}
	for _, e := range found {
		l.cache.Add(e.k, e.val, e.cost)
	}
}

// dropChat removes the outgoing chat's cached pixels on the main thread.
// A still-visible widget may keep a reference or finish a pending request,
// but a late result must not repopulate the cache after the switch.
func (l *mediaLoader) dropChat(chatID string) {
	if chatID == "" || l.cache == nil {
		return
	}
	for k := range l.cache.items {
		if k.ChatID == chatID {
			l.cache.Remove(k)
		}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for k, j := range l.jobs {
		if k.ChatID == chatID {
			j.evicted = true
		}
	}
}

// Load delivers the texture for r to cb on the main thread. A cached
// texture is delivered at once (before Load returns). cancel (idempotent)
// stops cb from running; a queued job nobody waits for any more is
// dropped; a running one stops waiting for the decode budget, and its
// result (if it was already decoding) is neither delivered nor cached.
func (l *mediaLoader) Load(r imageRequest, cb func(t cachedTexture, err error)) (cancel func()) {
	k := r.key()
	if t, ok := l.Cached(r); ok {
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
			l.dropLocked(oldest)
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

// dropLocked tells a dropped job's waiters (on the main thread) that it
// was not decoded. Caller holds mu.
func (l *mediaLoader) dropLocked(j *loadJob) {
	if len(j.waiters) == 0 {
		return
	}
	l.posted++
	l.post(func() { l.finish(j, decodeResult{}, errLoadDropped) })
}

func (l *mediaLoader) cancel(j *loadJob, id uint64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if j.waiters == nil {
		return
	}
	delete(j.waiters, id)
	if len(j.waiters) > 0 || l.jobs[j.key] != j {
		return
	}
	if j.running {
		// Nobody waits any more: stop waiting for the decode budget (a
		// decode already under way finishes; its result is not cached).
		// A new request for the picture starts a new job.
		j.stop()
		delete(l.jobs, j.key)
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
		ctx, stop := context.WithCancel(context.Background())
		j.running, j.stop = true, stop
		l.running++
		go l.work(ctx, j)
	}
}

func (l *mediaLoader) work(ctx context.Context, j *loadJob) {
	res, err := l.decodeRemembered(ctx, j.key)
	j.stop()
	if err == nil && l.prepare != nil {
		l.prepare(&res)
	}
	l.mu.Lock()
	l.running--
	l.posted++
	l.kickLocked()
	l.mu.Unlock()
	l.post(func() { l.finish(j, res, err) })
}

// decodeRemembered is decode with the failure cache: a file version that
// failed to decode (unsupported, too large) fails again without decoding.
func (l *mediaLoader) decodeRemembered(ctx context.Context, k textureKey) (decodeResult, error) {
	var fi os.FileInfo
	if l.stat != nil {
		fi, _ = l.stat(k.Path)
	}
	if fi != nil {
		l.mu.Lock()
		f, ok := l.failures.Get(k)
		l.mu.Unlock()
		if ok && f.mtime.Equal(fi.ModTime()) && f.size == fi.Size() {
			return decodeResult{}, f.err
		}
	}
	res, err := l.decode(ctx, k)
	if err != nil && fi != nil && (errors.Is(err, ErrUnsupportedImage) || errors.Is(err, ErrTooLarge)) {
		l.mu.Lock()
		l.failures.Add(k, decodeFailure{mtime: fi.ModTime(), size: fi.Size(), err: err}, 1)
		l.mu.Unlock()
	}
	return res, err
}

// finish runs on the main thread: wrap, cache, deliver to live waiters.
// A result nobody waits for any more (every ticket cancelled while it
// decoded) is neither wrapped nor cached: holding it would pin up to a
// full picture's pixels for a texture nobody may ask for again.
func (l *mediaLoader) finish(j *loadJob, res decodeResult, err error) {
	l.mu.Lock()
	l.posted--
	if l.jobs[j.key] == j {
		delete(l.jobs, j.key)
	}
	waiters := j.waiters
	j.waiters = nil
	l.mu.Unlock()
	if len(waiters) == 0 {
		return
	}
	var t cachedTexture
	if err == nil {
		t = l.wrap(res)
		if l.cache != nil && !j.evicted {
			l.cache.Add(j.key, t, t.Cost)
		}
		noteHeapDrop() // a decode's work buffers were freed; the cache may have evicted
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

// prepareDecodeBytes copies decoded pixels into C memory (GBytes) on a
// worker goroutine so wrapTextures on the main thread does no memcpy.
func prepareDecodeBytes(d *decodeResult) {
	if len(d.Frames) > 0 {
		for i := range d.Frames {
			d.Frames[i].Img.prepareBytes()
		}
		d.Img = d.Frames[0].Img
		return
	}
	d.Img.prepareBytes()
}

// memoryTexture makes a texture of premultiplied RGBA pixels. When a
// worker already copied the pixels into C memory via prepareBytes, this
// wraps the ready GBytes with no copy on the main thread; otherwise it
// copies into C memory (g_bytes_new) so the Go buffer is garbage right
// away and the pictures GTK holds stay out of the Go heap.
func memoryTexture(img decodedImage) gdk.Texturer {
	if img.W <= 0 || img.H <= 0 || img.Stride <= 0 {
		return nil
	}
	b := img.bytes
	if b == nil {
		if len(img.Pix) < img.Stride*img.H || len(img.Pix) == 0 {
			return nil
		}
		b = glibv2.NewBytes(img.Pix)
	}
	return gdk.NewMemoryTexture(img.W, img.H, gdk.MemoryR8G8B8A8Premultiplied,
		b, uint(img.Stride))
}
