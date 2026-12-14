// GTK display tests: gallery tiles talk to the backend only while on
// screen (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// blockingFetches makes a stub's FetchMedia block until cancelled and
// records which calls are still in flight.
type blockingFetches struct {
	mu        sync.Mutex
	active    map[string]int
	cancelled int
}

func (b *blockingFetches) fetch(ctx context.Context, id string) (model.Media, error) {
	b.mu.Lock()
	b.active[id]++
	b.mu.Unlock()
	<-ctx.Done()
	b.mu.Lock()
	if b.active[id]--; b.active[id] == 0 {
		delete(b.active, id)
	}
	b.cancelled++
	b.mu.Unlock()
	return model.Media{}, ctx.Err()
}

func (b *blockingFetches) inFlight() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	var ids []string
	for id := range b.active {
		ids = append(ids, id)
	}
	return ids
}

// mappedTiles are the IDs of the bound media tiles on screen in v.
func mappedTiles(v *galleryTabView) []string {
	var ids []string
	for id, t := range boundTiles(v) {
		if t.root.Mapped() {
			ids = append(ids, id)
		}
	}
	return ids
}

// stepOpenMediaPage opens the media page without waiting for downloads to
// settle (they never do here).
var stepOpenMediaPage = []uiStep{
	{"open page", func(u *ui) bool {
		s := galleryOf(u)
		s.openPage(model.GalleryMedia)
		return s.page != nil
	}},
	{"first page bound", func(u *ui) bool {
		v := pageOf(u).views[model.GalleryMedia]
		return v.pager.started && len(mappedTiles(v)) > 0
	}},
}

// TestGalleryDownloadsOnlyOnScreen: GtkListView keeps ~200 rows bound but
// only shows a screenful; only shown tiles may download (review: 450
// bound images started 450 downloads; a real group had 447 images, 42 MB),
// and scrolling away cancels them.
func TestGalleryDownloadsOnlyOnScreen(t *testing.T) {
	setupGallery(t)
	stub := newGalleryStub(newM5(t), fake.M5GroupID, 450, 0, 0)
	bf := &blockingFetches{active: map[string]int{}}
	stub.fetchCtx = bf.fetch
	var shown []string
	settle := func(name string, d time.Duration) uiStep {
		var start time.Time
		return uiStep{name, func(*ui) bool {
			if start.IsZero() {
				start = time.Now()
			}
			return time.Since(start) > d
		}}
	}
	runUISteps(t, stub, Options{}, steps(
		stepLoaded,
		stepInfo(fake.M5GroupID),
		stepOpenMediaPage,
		// The auto-download delay, the strip's release grace (the info
		// page is hidden under the gallery page) and a few frames.
		settle("downloads start", 2500*time.Millisecond),
		uiStep{"only on-screen tiles download", func(u *ui) bool {
			v := pageOf(u).views[model.GalleryMedia]
			shown = mappedTiles(v)
			bound := len(boundTiles(v))
			got := bf.inFlight()
			t.Logf("on screen %d, bound %d, in flight %d, fetches %d", len(shown), bound, len(got), len(stub.fetches()))
			if bound <= len(shown) {
				t.Logf("all %d bound tiles are on screen: the window is too tall to show the bug", bound)
			}
			if len(got) == 0 || len(got) > len(shown)+3 {
				failf("%d downloads in flight, %d tiles on screen, %d bound", len(got), len(shown), bound)
				return true
			}
			for _, id := range got {
				if !slices.Contains(shown, id) {
					failf("off-screen tile %s downloads (on screen %v)", id, shown)
				}
			}
			return true
		}},
		uiStep{"scroll away", func(u *ui) bool {
			v := pageOf(u).views[model.GalleryMedia]
			adj := v.scroll.VAdjustment()
			if adj.Upper() <= adj.PageSize() {
				failf("nothing to scroll (%v / %v)", adj.Upper(), adj.PageSize())
				return true
			}
			adj.SetValue(adj.Upper())
			return true
		}},
		settle("release grace", 2500*time.Millisecond),
		uiStep{"scrolled-away downloads cancelled", func(u *ui) bool {
			v := pageOf(u).views[model.GalleryMedia]
			now := mappedTiles(v)
			for _, id := range bf.inFlight() {
				if !slices.Contains(now, id) {
					failf("%s still downloads off screen", id)
				}
			}
			bf.mu.Lock()
			cancelled := bf.cancelled
			bf.mu.Unlock()
			left := 0
			for _, id := range shown {
				if !slices.Contains(now, id) {
					left++
				}
			}
			if left > 0 && cancelled == 0 {
				failf("nothing cancelled after %d tiles left the screen", left)
			}
			if len(stub.fetches()) > 2*(len(shown)+len(now))+6 {
				failf("%d fetches for %d + %d tiles on screen", len(stub.fetches()), len(shown), len(now))
			}
			return true
		}},
	)...)
}

// TestGalleryFailedNotRetried: a Failed item is not auto-downloaded (a
// click opens the viewer, which retries), and a download that failed is
// not started again when its tile is bound again (relayout).
func TestGalleryFailedNotRetried(t *testing.T) {
	setupGallery(t)
	stub := newGalleryStub(newM5(t), fake.M5GroupID, 2, 0, 0)
	stub.items[model.GalleryMedia][0].Media.State = model.MediaFailed
	stub.fetch = func(string) (model.Media, error) { return model.Media{}, errors.New("stub: network down") }
	failedID, remoteID := stub.items[model.GalleryMedia][0].ID, stub.items[model.GalleryMedia][1].ID
	count := func(id string) (n int) {
		for _, f := range stub.fetches() {
			if f == id {
				n++
			}
		}
		return n
	}
	runUISteps(t, stub, Options{}, steps(
		stepLoaded,
		stepInfo(fake.M5GroupID),
		stepOpenMediaPage,
		uiStep{"settled", func(u *ui) bool { return tilesSettled(pageOf(u).views[model.GalleryMedia], 2) }},
		uiStep{"failed states", func(u *ui) bool {
			tiles := boundTiles(pageOf(u).views[model.GalleryMedia])
			if tiles[failedID].state != galleryThumbFailed || tiles[remoteID].state != galleryThumbFailed {
				failf("states %d %d", tiles[failedID].state, tiles[remoteID].state)
			}
			if count(failedID) != 0 || count(remoteID) == 0 {
				failf("fetches %v", stub.fetches())
			}
			return true
		}},
		uiStep{"relayout", func(u *ui) bool {
			v := pageOf(u).views[model.GalleryMedia]
			before := count(remoteID)
			v.fit(v.width + 400) // more columns: every row is bound again
			v.fit(v.width)
			for _, tl := range boundTiles(v) {
				tl.load() // a forced reload too
			}
			if count(remoteID) != before {
				failf("retried on rebind")
			}
			return true
		}},
		uiStep{"still not retried", func(u *ui) bool {
			v := pageOf(u).views[model.GalleryMedia]
			if !tilesSettled(v, 2) {
				return false
			}
			if count(failedID) != 0 || count(remoteID) != 1 {
				failf("fetches %v", stub.fetches())
			}
			return true
		}},
	)...)
}

// TestGalleryGridResize: the grid fits the list's visible width (a
// classic scrollbar included: the last tile is not clipped) and, once a
// resize settles, decodes the shown pictures again at the new size.
func TestGalleryGridResize(t *testing.T) {
	setupGallery(t)
	var before int
	runUISteps(t, newM5(t), Options{}, steps(
		stepLoaded,
		stepInfo(fake.M5GroupID),
		stepGalleryPage(model.GalleryMedia),
		uiStep{"classic scrollbar", func(u *ui) bool {
			v := pageOf(u).views[model.GalleryMedia]
			before = v.width
			v.scroll.SetOverlayScrolling(false)
			v.scroll.SetSizeRequest(-1, 200) // content taller than the view: the scrollbar shows
			v.scroll.SetVExpand(false)
			return true
		}},
		uiStep{"refit to the narrower view", func(u *ui) bool {
			v := pageOf(u).views[model.GalleryMedia]
			sb := v.scroll.VScrollbar()
			if sb == nil || !gtk.BaseWidget(sb).Mapped() || v.width >= before || v.fitQueued {
				return false
			}
			if m := hMin(v.list); m > v.width {
				failf("rows %d px wider than the %d px view", m, v.width)
			}
			if cols, side := galleryGridFit(v.width - 2*galleryCellPad); v.cols != cols || v.side != side {
				failf("width %d: %d × %d", v.width, v.cols, v.side)
			}
			return true
		}},
		uiStep{"resize", func(u *ui) bool {
			v := pageOf(u).views[model.GalleryMedia]
			// Wider tiles, same columns: the rows stay bound (no relayout),
			// so only the debounced re-decode refreshes the pictures.
			for d := 1; d < 200; d++ {
				cols, side := galleryGridFit(v.width + d - 2*galleryCellPad)
				if cols == v.cols && side > v.side {
					v.fit(v.width + d)
					return true
				}
			}
			failf("no wider width with %d columns", v.cols)
			return true
		}},
		uiStep{"pictures decoded at the new side", func(u *ui) bool {
			v := pageOf(u).views[model.GalleryMedia]
			n := 0
			for _, tl := range boundTiles(v) {
				if !tl.root.Mapped() {
					continue
				}
				if !tl.hasThumb || tl.shown != v.side || tl.state != galleryThumbShown {
					return false
				}
				n++
			}
			return n > 0
		}},
	)...)
}
