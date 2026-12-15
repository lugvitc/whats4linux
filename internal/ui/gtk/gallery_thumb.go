package gtkui

import (
	"context"
	"errors"
	"io/fs"
	"log"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

// Gallery thumbnails: what a tile or link row shows, tried in order until
// one works (the same sources an image bubble uses, M4):
//
//  1. Media.ThumbPath (or the link preview's): a small file, no FetchMedia;
//  2. a downloaded image, decoded at the tile size (FetchMedia first, so
//     an evicted file is downloaded again and a used one is kept);
//  3. the backend's MediaThumbnail (the embedded preview, or one made
//     from the downloaded file);
//  4. remote images only: the auto-download a bubble would start
//     (R-M4-3), then the downloaded file.
//
// Steps 2-4 ask the backend (disk or network), so they wait until the
// widget is on screen (mapped): GtkListView keeps ~200 rows bound and only
// hides the off-screen ones, and a bound tile must not download (a real
// group had 447 images, 42 MB). They go through the delayed, cancellable
// auto paths (AutoFetch: cancelled with the hold when the tile scrolls
// away). A failed or Failed download is not retried on a rebind; opening
// the item in the viewer retries it.
//
// History-synced media of a real account mostly has no embedded preview
// and no file, so before step 4 every tile stayed a grey placeholder.
// When nothing works the tile shows a final state instead of loading
// forever.

// galleryThumbState is what a tile shows.
type galleryThumbState int

const (
	galleryThumbLoading galleryThumbState = iota // nothing yet
	galleryThumbShown                            // a picture
	galleryThumbNone                             // no preview exists (e.g. a video without one): its kind icon
	galleryThumbFailed                           // reading or downloading failed
	galleryThumbExpired                          // the server no longer has the media
)

// galleryThumb shows the thumbnail of m (links: the preview's). set runs
// on the main thread (at once on a cache hit). cancel (idempotent) stops
// it.
func galleryThumb(h *Host, chatID string, m model.Message, side int, set func(gdk.Texturer)) (cancel func()) {
	return startGalleryThumb(h, chatID, m, side, set, nil, nil, nil).stop
}

// startGalleryThumb is galleryThumb; dropped (optional) runs when the
// loader dropped the request from its full queue (re-request it when the
// widget is mapped again); done (optional) gets the final state when no
// picture could be shown; onScreen (optional, nil = always) reports
// whether the widget is mapped: the backend steps park until resume.
func startGalleryThumb(h *Host, chatID string, m model.Message, side int, set func(gdk.Texturer),
	dropped func(), done func(galleryThumbState), onScreen func() bool) *galleryThumbJob {
	j := &galleryThumbJob{h: h, chatID: chatID, m: m, side: side, set: set, dropped: dropped, done: done, onScreen: onScreen}
	md := m.Media
	image := m.Kind == model.KindImage && md != nil
	if galleryThumbPath(m) != "" {
		j.steps = append(j.steps, func() { j.load(galleryThumbPath(m), false) })
	}
	if image && md.State == model.MediaReady && md.LocalPath != "" {
		j.steps = append(j.steps, j.gated(j.full))
	}
	if md != nil {
		j.steps = append(j.steps, j.gated(j.ask))
	}
	if image && md.State == model.MediaRemote {
		j.steps = append(j.steps, j.gated(j.download))
	}
	j.next()
	return j
}

type galleryThumbJob struct {
	h        *Host
	chatID   string
	m        model.Message
	side     int
	set      func(gdk.Texturer)
	dropped  func()
	done     func(galleryThumbState)
	steps    []func()
	cancels  []func()
	stopped  bool
	finished bool // a picture shows or the final state was reported

	onScreen func() bool
	parked   func() // a backend step waiting for the widget to be mapped
	backend  bool   // a backend step started (stop it when unmapped)
	asked    bool   // MediaThumbnail was asked
	held     bool   // Hold for the download
	err      error  // the last failure
}

func (j *galleryThumbJob) stop() {
	if j.stopped {
		return
	}
	j.stopped = true
	for _, c := range j.cancels {
		c()
	}
	j.cancels = nil
	if j.held {
		j.held = false
		mediaDownloadsFor(j.h).Release(j.chatID, j.m.ID)
	}
}

// next runs the next source, or reports the final state.
func (j *galleryThumbJob) next() {
	if j.stopped {
		return
	}
	if len(j.steps) == 0 {
		j.finished = true
		if j.done != nil {
			j.done(j.final())
		}
		return
	}
	step := j.steps[0]
	j.steps = j.steps[1:]
	step()
}

// gated wraps a backend step: it runs only while the widget is on screen,
// else it parks until resume.
func (j *galleryThumbJob) gated(step func()) func() {
	return func() {
		if j.onScreen != nil && !j.onScreen() {
			j.parked = step
			return
		}
		j.backend = true
		step()
	}
}

// resume runs a parked backend step (the widget was mapped).
func (j *galleryThumbJob) resume() {
	if j == nil || j.stopped || j.parked == nil {
		return
	}
	step := j.parked
	j.parked = nil
	j.backend = true
	step()
}

// busy reports whether a backend step runs (unmapping the widget stops
// the job; mapping it again starts over).
func (j *galleryThumbJob) busy() bool {
	return j != nil && !j.stopped && j.backend && !j.finished
}

// final is the state when no source showed a picture.
func (j *galleryThumbJob) final() galleryThumbState {
	md := j.m.Media
	switch {
	case errors.Is(j.err, model.ErrExpired), md != nil && md.State == model.MediaExpired:
		return galleryThumbExpired
	case j.err != nil, md != nil && md.State == model.MediaFailed:
		return galleryThumbFailed
	}
	return galleryThumbNone
}

func (j *galleryThumbJob) fail(err error) {
	if err != nil {
		j.err = err
	}
	j.next()
}

// full shows the downloaded image, through FetchMedia when the backend
// serves media (an evicted file is downloaded again, as an auto download
// that scrolling away cancels; a cached texture is shown at once).
func (j *galleryThumbJob) full() {
	path := j.m.Media.LocalPath
	if _, ok := mediaLoaderFor(j.h).Cached(j.request(path)); ok {
		j.load(path, true)
		return
	}
	d := mediaDownloadsFor(j.h)
	if !d.Available() {
		j.load(path, true)
		return
	}
	j.autoFetch(d)
}

// autoFetch fetches through the delayed, cancellable auto path, held
// until the job stops.
func (j *galleryThumbJob) autoFetch(d *mediaDownloads) {
	if !j.held {
		d.Hold(j.chatID, j.m.ID)
		j.held = true
	}
	j.cancels = append(j.cancels, d.AutoFetch(j.chatID, j.m.ID, j.fetched))
}

// fetched loads a FetchMedia result (main thread).
func (j *galleryThumbJob) fetched(md model.Media, err error) {
	switch {
	case j.stopped:
	case errors.Is(err, context.Canceled):
		j.fail(nil) // cancelled elsewhere (a click): no picture, no error
	case err != nil:
		log.Printf("gallery media %s: %v", j.m.ID, err)
		galleryFailedOf(j.h).Add(mediaKey{j.chatID, j.m.ID}, struct{}{}, 1)
		j.fail(err)
	case md.LocalPath == "":
		j.fail(errors.New("no file"))
	default:
		galleryFailedOf(j.h).Remove(mediaKey{j.chatID, j.m.ID})
		j.load(md.LocalPath, true)
	}
}

// galleryFailedEntries bounds the remembered failed gallery downloads.
const galleryFailedEntries = 512

// galleryFailedOf remembers the session's failed gallery downloads: a
// tile bound again (relayout, scrolling back) does not retry them; the
// viewer does, on a click.
func galleryFailedOf(h *Host) *lru[mediaKey, struct{}] {
	return hostExt(h, "m5.gallery.failed", func() *lru[mediaKey, struct{}] {
		return newLRU[mediaKey, struct{}](galleryFailedEntries, galleryFailedEntries)
	})
}

func (j *galleryThumbJob) request(path string) imageRequest {
	return imageRequest{ChatID: j.chatID, Path: path, W: j.side, H: j.side, Scale: 1, Fit: fitCover}
}

// show shows a picture: the job is done.
func (j *galleryThumbJob) show(tex gdk.Texturer) {
	j.finished = true
	j.set(tex)
}

// load decodes path at the tile size.
func (j *galleryThumbJob) load(path string, full bool) {
	l := mediaLoaderFor(j.h)
	req := j.request(path)
	if t, ok := l.Cached(req); ok {
		j.show(t.Tex)
		return
	}
	j.cancels = append(j.cancels, l.Load(req, func(t cachedTexture, err error) {
		if j.stopped {
			return
		}
		switch {
		case errors.Is(err, errLoadDropped):
			if j.dropped != nil {
				j.dropped()
			}
		case err != nil && !full && !j.asked && j.m.Media != nil && errors.Is(err, fs.ErrNotExist):
			j.gated(j.ask)() // the thumbnail cache was evicted: recreate it
		case err != nil:
			log.Printf("gallery thumbnail %s: %v", j.m.ID, err)
			j.fail(err)
		default:
			j.show(t.Tex)
		}
	}))
}

// ask asks the backend for the thumbnail (once).
func (j *galleryThumbJob) ask() {
	if j.asked {
		j.next()
		return
	}
	j.asked = true
	d := mediaDownloadsFor(j.h)
	j.cancels = append(j.cancels, d.after(autoDownloadDelay, func() {
		if j.stopped {
			return
		}
		j.cancels = append(j.cancels, d.Thumbnail(j.chatID, j.m.ID, func(p string) {
			switch {
			case j.stopped:
			case p != "":
				j.load(p, false)
			default:
				j.next()
			}
		}))
	}))
}

// download auto-downloads the image (as its bubble would) and shows the
// file; nothing without a MediaService or with auto-download off.
func (j *galleryThumbJob) download() {
	d := mediaDownloadsFor(j.h)
	if _, failed := galleryFailedOf(j.h).Peek(mediaKey{j.chatID, j.m.ID}); failed {
		j.err = errors.New("download failed before")
		j.next()
		return
	}
	if !d.Available() || !mediaAutoDownload {
		j.next()
		return
	}
	j.autoFetch(d)
}
