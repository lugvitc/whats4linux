package gtkui

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/diamondburned/gotk4/pkg/core/glib"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// Download coordinator (R-M4-3): images, stickers and GIFs auto-download
// when bound and visible for 200 ms; everything else on click. Every
// backend call runs off the main thread; results come back through post.

const (
	autoDownloadDelay = 200 * time.Millisecond
	thumbMemoEntries  = 512
	// fetchedTTL is how long a FetchMedia result counts as fresh: the
	// backend evicts no file used in the last 10 minutes, so a path
	// FetchMedia returned (and touched) this recently is safe to open
	// without asking again.
	fetchedTTL     = time.Minute
	fetchedEntries = 512
	// releaseGrace is how long an auto-started download survives after
	// its last bubble was unbound (a progress rebind binds it again at
	// once; a row scrolled away does not).
	releaseGrace = time.Second
)

// mediaKey names one message's media.
type mediaKey struct{ chat, msg string }

// mediaService type-asserts the backend; false hides download/save UI.
func mediaService(h *Host) (model.MediaService, bool) {
	svc, ok := h.Backend().(model.MediaService)
	return svc, ok && svc != nil
}

// download is one FetchMedia this coordinator owns.
type download struct {
	cancel  context.CancelFunc
	user    bool                                // an explicit retry: errors toast
	auto    bool                                // started by Auto and not joined by a click
	waiters map[uint64]func(model.Media, error) // Fetch callbacks
}

// fetched is a recent FetchMedia result.
type fetched struct {
	md model.Media
	at time.Time
}

// thumbWait is a thumbnail lookup in flight and its callbacks.
type thumbWait struct {
	cbs map[uint64]func(string)
}

// mediaDownloads coordinates media downloads and thumbnail lookups of one
// session. Its methods run on the main thread; the mutex guards the
// in-flight state the worker goroutines report into.
type mediaDownloads struct {
	mu       sync.Mutex
	inflight map[mediaKey]*download
	stopped  map[mediaKey]bool // explicit stops survive row recycling until a click or logout
	holds    map[mediaKey]int  // bound bubbles per message (main thread)
	thumbs   map[mediaKey]*thumbWait
	posted   int // results posted, not yet applied
	nextID   uint64
	memo     *lru[mediaKey, string]  // thumbnail paths ("" = none); main thread
	recent   *lru[mediaKey, fetched] // fresh FetchMedia results; main thread
	now      func() time.Time

	svc    model.MediaService // nil: every call is a no-op
	ctx    context.Context
	post   func(func())
	after  func(d time.Duration, f func()) (stop func()) // main-thread timer
	update func(chatID, id string, f func(model.Message) model.Message) bool
	toast  func(string)
	local  func(msgID string) *model.Media // of a file being sent; nil = any other message
}

func newMediaDownloads(svc model.MediaService, ctx context.Context, post func(func())) *mediaDownloads {
	if ctx == nil {
		ctx = context.Background()
	}
	return &mediaDownloads{
		inflight: map[mediaKey]*download{},
		stopped:  map[mediaKey]bool{},
		holds:    map[mediaKey]int{},
		thumbs:   map[mediaKey]*thumbWait{},
		memo:     newLRU[mediaKey, string](thumbMemoEntries, thumbMemoEntries),
		recent:   newLRU[mediaKey, fetched](fetchedEntries, fetchedEntries),
		now:      time.Now,
		svc:      svc,
		ctx:      ctx,
		post:     post,
		after:    glibAfter,
		update:   func(string, string, func(model.Message) model.Message) bool { return false },
		toast:    func(string) {},
		local:    func(string) *model.Media { return nil },
	}
}

// mediaDownloadsFor is h's coordinator (one per logged-in session).
func mediaDownloadsFor(h *Host) *mediaDownloads {
	return hostExt(h, "m4.media.downloads", func() *mediaDownloads {
		svc, _ := mediaService(h)
		var ctx context.Context
		if c := h.Context(); c != nil {
			ctx = c.Ctx
		}
		d := newMediaDownloads(svc, ctx, hostPost(h))
		d.update = h.UpdateMessage
		d.toast = h.Toast
		d.local = func(msgID string) *model.Media {
			if j := uploadOf(h, msgID); j != nil {
				return j.msg.Media
			}
			return nil
		}
		return d
	})
}

// glibAfter runs f once on the main loop after delay; stop (idempotent)
// cancels it if it has not run.
func glibAfter(delay time.Duration, f func()) (stop func()) {
	fired := false
	id := glib.TimeoutAdd(uint(delay/time.Millisecond), func() bool {
		fired = true
		f()
		return false
	})
	return func() {
		if !fired {
			fired = true
			glib.SourceRemove(id)
		}
	}
}

// Start runs FetchMedia off the main thread once per message (idempotent
// while one runs); the result is applied with Host.UpdateMessage (Media
// replaced, copy-on-write). Errors other than cancellation leave the state
// to EventMediaProgress; ErrExpired marks the media expired.
func (d *mediaDownloads) Start(chatID, msgID string) { d.start(chatID, msgID, startManual, nil) }

// Retry is Start for an explicit click on a failed item: a failure toasts
// "Couldn't download media".
func (d *mediaDownloads) Retry(chatID, msgID string) { d.start(chatID, msgID, startRetry, nil) }

// startMode is who started a download.
type startMode int

const (
	startManual startMode = iota // a click or a ready file's fetch
	startRetry                   // a click on a failed item: errors toast
	startAuto                    // auto-download: cancelled when no bubble shows it
)

// Available reports whether the backend serves media (else Fetch and
// Start do nothing and parts open the enricher's paths as they are).
func (d *mediaDownloads) Available() bool { return d != nil && d.svc != nil }

// Fetch is Start with a callback: cb gets the FetchMedia result on the
// main thread (unless cancel ran first). The UI goes through FetchMedia
// before it opens a LocalPath, so the backend can re-download an evicted
// file and keeps a used one from eviction; a result from the last minute
// is reused at once (cb runs before Fetch returns), like the file of a
// message still being sent.
func (d *mediaDownloads) Fetch(chatID, msgID string, cb func(model.Media, error)) (cancel func()) {
	k := mediaKey{chatID, msgID}
	if d.Available() {
		if md := d.local(msgID); md != nil {
			cb(*md, nil)
			return func() {}
		}
		if f, ok := d.recent.Get(k); ok && d.now().Sub(f.at) < fetchedTTL {
			cb(f.md, nil)
			return func() {}
		}
	}
	return d.start(chatID, msgID, startManual, cb)
}

func (d *mediaDownloads) start(chatID, msgID string, mode startMode, cb func(model.Media, error)) (cancel func()) {
	if !d.Available() || chatID == "" || msgID == "" {
		return func() {}
	}
	k := mediaKey{chatID, msgID}
	d.mu.Lock()
	if mode == startAuto && d.stopped[k] {
		d.mu.Unlock()
		if cb != nil {
			cb(model.Media{}, context.Canceled)
		}
		return func() {}
	}
	if mode != startAuto {
		delete(d.stopped, k)
	}
	defer d.mu.Unlock()
	dl := d.inflight[k]
	if dl != nil {
		dl.user = dl.user || mode == startRetry
		dl.auto = dl.auto && mode == startAuto
	} else {
		ctx, cancel := context.WithCancel(d.ctx)
		dl = &download{cancel: cancel, user: mode == startRetry, auto: mode == startAuto}
		d.inflight[k] = dl
		d.run(ctx, cancel, k, dl)
	}
	if cb == nil {
		return func() {}
	}
	if dl.waiters == nil {
		dl.waiters = map[uint64]func(model.Media, error){}
	}
	d.nextID++
	id := d.nextID
	dl.waiters[id] = cb
	return func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		delete(dl.waiters, id)
	}
}

// run calls FetchMedia in a goroutine and posts the result.
func (d *mediaDownloads) run(ctx context.Context, cancel context.CancelFunc, k mediaKey, dl *download) {
	chatID, msgID := k.chat, k.msg
	go func() {
		md, err := d.svc.FetchMedia(ctx, chatID, msgID)
		cancel()
		d.mu.Lock()
		d.posted++
		d.mu.Unlock()
		d.post(func() { d.finish(k, dl, md, err) })
	}()
}

// finish applies a FetchMedia result (main thread).
func (d *mediaDownloads) finish(k mediaKey, dl *download, md model.Media, err error) {
	d.mu.Lock()
	d.posted--
	mine := d.inflight[k] == dl
	if mine {
		delete(d.inflight, k)
	}
	user := dl.user
	waiters := dl.waiters
	dl.waiters = nil
	d.mu.Unlock()
	defer deliverFetch(waiters, md, err)
	switch {
	case err == nil:
		d.recent.Add(k, fetched{md: md, at: d.now()}, 1)
		// A memoised thumbnail miss predates the file; the backend can
		// generate one from it now.
		if p, ok := d.memo.Peek(k); ok && p == "" {
			d.memo.Remove(k)
		}
		d.setMedia(k, func(old *model.Media) *model.Media {
			if old != nil && *old == md {
				return old // the progress event already applied it: no rebind
			}
			n := md
			return &n
		})
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
	case errors.Is(err, model.ErrExpired):
		d.setMedia(k, func(old *model.Media) *model.Media {
			if old == nil || old.State == model.MediaExpired {
				return old
			}
			n := *old
			n.State, n.Progress, n.LocalPath = model.MediaExpired, 0, ""
			return &n
		})
		if user && mine {
			d.toast(i18n.T("Media expired"))
		}
	case errors.Is(err, model.ErrOffline):
		if user && mine {
			d.toast(i18n.T("You're offline"))
		}
	default:
		if user && mine {
			d.toast(i18n.T("Couldn't download media"))
		}
	}
}

// deliverFetch runs the Fetch callbacks in registration order.
func deliverFetch(waiters map[uint64]func(model.Media, error), md model.Media, err error) {
	ids := make([]uint64, 0, len(waiters))
	for id := range waiters {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		cb := waiters[id]
		safeCall("media fetch callback", func() { cb(md, err) })
	}
}

// setMedia replaces the loaded message's Media with f(old).
func (d *mediaDownloads) setMedia(k mediaKey, f func(*model.Media) *model.Media) {
	d.update(k.chat, k.msg, func(m model.Message) model.Message {
		m.Media = f(m.Media)
		return m
	})
}

// Cancel cancels the download this coordinator owns for the message.
func (d *mediaDownloads) Cancel(chatID, msgID string) {
	d.stopDownload(chatID, msgID, true)
}

func (d *mediaDownloads) stopDownload(chatID, msgID string, explicit bool) {
	if d == nil {
		return
	}
	d.mu.Lock()
	k := mediaKey{chatID, msgID}
	if explicit {
		d.stopped[k] = true
	}
	dl := d.inflight[k]
	delete(d.inflight, k)
	d.mu.Unlock()
	if dl != nil {
		dl.cancel()
	}
	d.recent.Remove(k)
}

// CancelAll cancels every download and forgets the holds (logout).
func (d *mediaDownloads) CancelAll() {
	if d == nil {
		return
	}
	d.mu.Lock()
	clear(d.stopped)
	all := d.inflight
	d.inflight = map[mediaKey]*download{}
	d.mu.Unlock()
	for _, dl := range all {
		dl.cancel()
	}
	d.recent.Clear()
	clear(d.holds) // the old account's rows
}

// Downloading reports whether this coordinator runs a download for the
// message.
func (d *mediaDownloads) Downloading(chatID, msgID string) bool {
	if d == nil {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.inflight[mediaKey{chatID, msgID}] != nil
}

// Auto starts the download after the auto-download delay (R-M4-3) unless
// cancel runs first.
func (d *mediaDownloads) Auto(chatID, msgID string) (cancel func()) {
	if !d.Available() {
		return func() {}
	}
	return d.after(autoDownloadDelay, func() { d.start(chatID, msgID, startAuto, nil) })
}

// AutoFetch is Auto with a callback (gallery tiles without a thumbnail):
// after the auto-download delay it joins or starts the download (an auto
// one unless a click started it) and cb gets the FetchMedia result on the
// main thread. A result from the last minute is delivered at once.
// cancel (idempotent) stops the timer or drops the callback; an auto
// download nobody waits for or holds is then cancelled by Release. Without
// a MediaService nothing happens (cb is never called).
func (d *mediaDownloads) AutoFetch(chatID, msgID string, cb func(model.Media, error)) (cancel func()) {
	if !d.Available() {
		return func() {}
	}
	k := mediaKey{chatID, msgID}
	if f, ok := d.recent.Get(k); ok && d.now().Sub(f.at) < fetchedTTL {
		cb(f.md, nil)
		return func() {}
	}
	var drop func()
	stopped := false
	stopTimer := d.after(autoDownloadDelay, func() {
		if !stopped {
			drop = d.start(chatID, msgID, startAuto, cb)
		}
	})
	return func() {
		if stopped {
			return
		}
		stopped = true
		stopTimer()
		if drop != nil {
			drop()
		}
	}
}

// Hold records that a bubble shows the message (Bind).
func (d *mediaDownloads) Hold(chatID, msgID string) {
	if d != nil {
		d.holds[mediaKey{chatID, msgID}]++
	}
}

// Held reports whether a bubble shows the message (main thread).
func (d *mediaDownloads) Held(chatID, msgID string) bool {
	return d != nil && d.holds[mediaKey{chatID, msgID}] > 0
}

// Release undoes Hold (Unbind). When no bubble shows the message for
// releaseGrace, an auto-started download nobody else waits for is
// cancelled (fast scrolling past remote images does not keep them
// downloading).
func (d *mediaDownloads) Release(chatID, msgID string) {
	if d == nil {
		return
	}
	k := mediaKey{chatID, msgID}
	if d.holds[k] <= 1 {
		delete(d.holds, k)
		d.after(releaseGrace, func() { d.dropUnheld(k) })
		return
	}
	d.holds[k]--
}

// dropUnheld cancels k's auto download when nothing holds it.
func (d *mediaDownloads) dropUnheld(k mediaKey) {
	if d.holds[k] > 0 {
		return
	}
	d.mu.Lock()
	dl := d.inflight[k]
	drop := dl != nil && dl.auto && !dl.user && len(dl.waiters) == 0
	if drop {
		delete(d.inflight, k)
	}
	d.mu.Unlock()
	if drop {
		dl.cancel()
	}
}

// Thumbnail runs MediaThumbnail off the main thread, memoised per message
// (misses too; 512 entries); cb gets the path ("" = none) on the main
// thread unless cancelled. A memoised answer is delivered at once.
func (d *mediaDownloads) Thumbnail(chatID, msgID string, cb func(path string)) (cancel func()) {
	if !d.Available() {
		cb("")
		return func() {}
	}
	if md := d.local(msgID); md != nil {
		cb(md.ThumbPath)
		return func() {}
	}
	k := mediaKey{chatID, msgID}
	if p, ok := d.memo.Get(k); ok {
		cb(p)
		return func() {}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.nextID++
	id := d.nextID
	w := d.thumbs[k]
	if w == nil {
		w = &thumbWait{cbs: map[uint64]func(string){}}
		d.thumbs[k] = w
		go func() {
			p, err := d.svc.MediaThumbnail(d.ctx, chatID, msgID)
			d.mu.Lock()
			d.posted++
			d.mu.Unlock()
			d.post(func() { d.finishThumb(k, w, p, err) })
		}()
	}
	w.cbs[id] = cb
	return func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		delete(w.cbs, id)
	}
}

func (d *mediaDownloads) finishThumb(k mediaKey, w *thumbWait, path string, err error) {
	d.mu.Lock()
	d.posted--
	if d.thumbs[k] == w {
		delete(d.thumbs, k)
	}
	cbs := w.cbs
	w.cbs = map[uint64]func(string){}
	d.mu.Unlock()
	if err != nil {
		path = ""
	}
	if err == nil || !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
		d.memo.Add(k, path, 1)
	}
	ids := make([]uint64, 0, len(cbs))
	for id := range cbs {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		cb := cbs[id]
		safeCall("media thumbnail callback", func() { cb(path) })
	}
}

// Settled reports that nothing is in flight (screenshot readiness).
func (d *mediaDownloads) Settled() bool {
	if d == nil {
		return true
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.inflight) == 0 && len(d.thumbs) == 0 && d.posted == 0
}
