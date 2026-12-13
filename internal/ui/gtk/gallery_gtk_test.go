// GTK display tests of the chat info gallery (see sidebar_gtk_test.go for
// why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// setupGallery registers the info panel and the gallery on isolated
// registries.
func setupGallery(t *testing.T) {
	t.Helper()
	setupChatInfo(t)
	registerGallery()
}

func galleryOf(u *ui) *galleryInfoSection { return gallerySectionOf(panelOf(u)) }

// stepGalleryPreview waits for the strip's first result and thumbnails.
var stepGalleryPreview = uiStep{"gallery preview", func(u *ui) bool {
	s := galleryOf(u)
	return s != nil && s.loaded && !s.loading && s.thumbsIdle()
}}

// stepGalleryPage opens the page on kind and waits until it settled.
func stepGalleryPage(kind model.GalleryKind) []uiStep {
	return []uiStep{
		{"open page", func(u *ui) bool {
			s := galleryOf(u)
			if s == nil {
				failf("no gallery section")
				return true
			}
			s.openPage(kind)
			return s.page != nil
		}},
		{"page settled", func(u *ui) bool { return galleryOf(u).page.settled(kind) }},
	}
}

func pageOf(u *ui) *galleryPage { return galleryOf(u).page }

// shownIDs are the IDs shown by tab k.
func shownIDs(p *galleryPage, k model.GalleryKind) []string {
	var ids []string
	for _, m := range p.views[k].pager.items {
		ids = append(ids, m.ID)
	}
	return ids
}

// boundTiles are the bound media tiles of tab k's list cells.
func boundTiles(v *galleryTabView) map[string]*galleryTile {
	out := map[string]*galleryTile{}
	for _, c := range v.cells {
		for _, t := range c.tiles {
			if t.bound {
				out[t.m.ID] = t
			}
		}
	}
	return out
}

func TestGallerySectionPreview(t *testing.T) {
	setupGallery(t)
	runUISteps(t, newM5(t), Options{}, steps(
		stepLoaded,
		stepInfo(fake.M5GroupID),
		stepGalleryPreview,
		uiStep{"group strip", func(u *ui) bool {
			p, s := panelOf(u), galleryOf(u)
			if !slices.Contains(p.ids, "media") || len(s.ids) != galleryPreviewCount || !s.strip.Visible() || s.empty.Visible() {
				failf("strip: ids %v", s.ids)
			}
			for _, tl := range s.tiles {
				if !tl.bound || !tl.hasThumb || !tl.root.Visible() {
					failf("tile %s without thumbnail", tl.m.ID)
				}
			}
			// Newest first: the GIF, the video, then the last image.
			if s.ids[0] != "m5-gif" || s.ids[1] != "m5-video" {
				failf("order %v", s.ids)
			}
			if !hasLabel(s.tiles[0].root, "GIF") || !hasLabel(s.tiles[1].root, "0:01") {
				failf("badges %v %v", labels(s.tiles[0].root), labels(s.tiles[1].root))
			}
			expectLabels("strip", p.nav.stack, "Media, links and docs")
			if hasLabel(p.nav.stack, "No media available") {
				failf("empty text with media")
			}
			return true
		}},
		stepInfo(fake.M5ContactID),
		stepGalleryPreview,
		uiStep{"contact without media", func(u *ui) bool {
			s := galleryOf(u)
			if len(s.ids) != 0 || !s.empty.Visible() || s.strip.Visible() {
				failf("contact strip %v", s.ids)
			}
			expectLabels("contact", panelOf(u).nav.stack, "Media, links and docs", "No media available")
			return true
		}},
	)...)
}

func TestGallerySectionWithoutCapability(t *testing.T) {
	setupGallery(t)
	runUISteps(t, bareBackend{newM5(t)}, Options{}, steps(
		stepLoaded,
		stepInfo(fake.M5GroupID),
		uiStep{"absent", func(u *ui) bool {
			p := panelOf(u)
			if galleryOf(u) != nil || slices.Contains(p.ids, "media") || hasLabel(p.nav.stack, "Media, links and docs") {
				failf("gallery shown without MediaGallery: %v", p.ids)
			}
			if newGalleryPage(u.c.Host(), p.chat, model.GalleryMedia) != nil {
				failf("page without MediaGallery")
			}
			return true
		}},
	)...)
}

func TestGalleryTabsLoad(t *testing.T) {
	setupGallery(t)
	runUISteps(t, newM5(t), Options{}, steps(
		stepLoaded,
		stepInfo(fake.M5GroupID),
		stepGalleryPreview,
		stepGalleryPage(model.GalleryMedia),
		uiStep{"media", func(u *ui) bool {
			p := pageOf(u)
			v := p.views[model.GalleryMedia]
			if len(shownIDs(p, model.GalleryMedia)) != fake.M5GalleryMedia || !v.pager.done || v.status() != "items" {
				failf("media %d done %v status %s", len(shownIDs(p, model.GalleryMedia)), v.pager.done, v.status())
			}
			// 1 month header + the rows of v.cols tiles. The columns
			// follow the panel's width, which depends on the window size
			// the compositor grants (a covering panel spans the content
			// area).
			if cols, _ := galleryGridFit(v.width - 2*galleryCellPad); v.width > 0 && v.cols != cols {
				failf("width %d: %d columns, want %d", v.width, v.cols, cols)
			}
			if want := 1 + (fake.M5GalleryMedia+v.cols-1)/v.cols; v.store.NItems() != uint(want) {
				failf("rows %d, want %d (%d columns)", v.store.NItems(), want, v.cols)
			}
			if p.views[model.GalleryLinks].shown || p.views[model.GalleryDocs].shown {
				failf("hidden tabs loaded early")
			}
			if !p.tabs[model.GalleryMedia].Active() {
				failf("media tab not active")
			}
			return true
		}},
		uiStep{"tiles bound", func(u *ui) bool {
			tiles := boundTiles(pageOf(u).views[model.GalleryMedia])
			if len(tiles) != fake.M5GalleryMedia {
				return false
			}
			// Tiles on screen show their thumbnails; off-screen ones (the
			// window the compositor grants may be short) hold none.
			mapped := 0
			for _, tl := range tiles {
				switch {
				case tl.root.Mapped() && !tl.hasThumb:
					return false // wait for thumbnails
				case tl.root.Mapped():
					mapped++
				case tl.hasThumb:
					failf("off-screen tile %s holds its picture", tl.m.ID)
				}
			}
			if mapped == 0 {
				return false
			}
			if !hasLabel(tiles["m5-gif"].root, "GIF") || !hasLabel(tiles["m5-video"].root, "0:01") {
				failf("badges")
			}
			return true
		}},
		uiStep{"links tab", func(u *ui) bool { pageOf(u).tabs[model.GalleryLinks].SetActive(true); return true }},
		uiStep{"links settled", func(u *ui) bool { return pageOf(u).settled(model.GalleryLinks) }},
		uiStep{"links", func(u *ui) bool {
			p := pageOf(u)
			if len(shownIDs(p, model.GalleryLinks)) != fake.M5GalleryLinks || p.stack.VisibleChildName() != "links" {
				failf("links %d", len(shownIDs(p, model.GalleryLinks)))
			}
			return true
		}},
		linksBound(),
		uiStep{"docs tab", func(u *ui) bool { pageOf(u).tabs[model.GalleryDocs].SetActive(true); return true }},
		uiStep{"docs settled", func(u *ui) bool { return pageOf(u).settled(model.GalleryDocs) }},
		uiStep{"docs", func(u *ui) bool {
			p := pageOf(u)
			if len(shownIDs(p, model.GalleryDocs)) != fake.M5GalleryDocs {
				failf("docs %d", len(shownIDs(p, model.GalleryDocs)))
			}
			if p.tabs[model.GalleryMedia].Active() || p.tabs[model.GalleryLinks].Active() {
				failf("tabs not exclusive")
			}
			return hasLabel(p.views[model.GalleryDocs].root, "Parking_Rules.pdf") &&
				hasLabel(p.views[model.GalleryDocs].root, "Emergency_Contacts.pdf")
		}},
	)...)
}

// galleryStub replaces MediaGallery (and MediaThumbnail) of a backend
// with synthetic data: n media messages per kind, optional gating and
// failures. Methods may run on any goroutine.
type galleryStub struct {
	model.Backend
	chatID string
	items  map[model.GalleryKind][]model.Message

	mu        sync.Mutex
	calls     int
	failFirst int           // the first n ChatGallery calls fail
	gate      chan struct{} // non-nil: ChatGallery waits for it (or ctx)
	thumbGate chan struct{} // non-nil: MediaThumbnail waits for it (or ctx)

	thumbActive, thumbPeak atomic.Int32
	thumbCalls             atomic.Int32

	// fetch (optional) answers FetchMedia instead of the embedded backend;
	// fetchCtx (optional) also gets the context (to block until cancelled).
	fetch      func(id string) (model.Media, error)
	fetchCtx   func(ctx context.Context, id string) (model.Media, error)
	fetchMu    sync.Mutex
	fetchedIDs []string
}

// fetches are the message IDs FetchMedia was called with.
func (s *galleryStub) fetches() []string {
	s.fetchMu.Lock()
	defer s.fetchMu.Unlock()
	return slices.Clone(s.fetchedIDs)
}

func newGalleryStub(b model.Backend, chatID string, media, links, docs int) *galleryStub {
	s := &galleryStub{Backend: b, chatID: chatID, items: map[model.GalleryKind][]model.Message{}}
	base := time.Now().Add(-time.Hour)
	for i := range media {
		s.items[model.GalleryMedia] = append(s.items[model.GalleryMedia], model.Message{
			ID: fmt.Sprintf("sm%04d", i), ChatID: chatID, Kind: model.KindImage, At: base.Add(-time.Duration(i) * 24 * time.Hour),
			Media: &model.Media{Mime: "image/png"}})
	}
	for i := range links {
		url := fmt.Sprintf("https://l%d.example/x", i)
		s.items[model.GalleryLinks] = append(s.items[model.GalleryLinks], model.Message{
			ID: fmt.Sprintf("sl%04d", i), ChatID: chatID, Text: url, At: base.Add(-time.Duration(i) * time.Hour),
			Entities: []model.Entity{urlEnt(0, len(url), url)}})
	}
	for i := range docs {
		s.items[model.GalleryDocs] = append(s.items[model.GalleryDocs], model.Message{
			ID: fmt.Sprintf("sd%04d", i), ChatID: chatID, Kind: model.KindDocument, FileName: fmt.Sprintf("d%d.pdf", i),
			At: base.Add(-time.Duration(i) * time.Hour), Media: &model.Media{FileName: fmt.Sprintf("d%d.pdf", i)}})
	}
	return s
}

func (s *galleryStub) ChatGallery(ctx context.Context, chatID string, kind model.GalleryKind, limit int, before *model.Cursor) ([]model.Message, error) {
	s.mu.Lock()
	s.calls++
	fail := s.calls <= s.failFirst
	gate := s.gate
	s.mu.Unlock()
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if fail {
		return nil, errors.New("stub: gallery failed")
	}
	if chatID != s.chatID {
		return nil, nil
	}
	all := s.items[kind]
	start := 0
	if before != nil {
		start = slices.IndexFunc(all, func(m model.Message) bool { return m.ID == before.ID }) + 1
	}
	return slices.Clone(all[start:min(start+limit, len(all))]), nil
}

func (s *galleryStub) MediaThumbnail(ctx context.Context, chatID, messageID string) (string, error) {
	s.thumbCalls.Add(1)
	n := s.thumbActive.Add(1)
	defer s.thumbActive.Add(-1)
	for {
		p := s.thumbPeak.Load()
		if n <= p || s.thumbPeak.CompareAndSwap(p, n) {
			break
		}
	}
	if s.thumbGate != nil {
		select {
		case <-s.thumbGate:
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	return "", nil
}

// FetchMedia, SaveMediaAs, MediaFileName and SendMedia make the stub a
// MediaService (documents open from the embedded backend's files).
func (s *galleryStub) FetchMedia(ctx context.Context, chatID, messageID string) (model.Media, error) {
	if s.fetch != nil || s.fetchCtx != nil {
		s.fetchMu.Lock()
		s.fetchedIDs = append(s.fetchedIDs, messageID)
		s.fetchMu.Unlock()
		if s.fetchCtx != nil {
			return s.fetchCtx(ctx, messageID)
		}
		return s.fetch(messageID)
	}
	if ms, ok := s.Backend.(model.MediaService); ok {
		return ms.FetchMedia(ctx, chatID, messageID)
	}
	return model.Media{}, model.ErrUnsupported
}

func (s *galleryStub) SaveMediaAs(context.Context, string, string, string) error {
	return model.ErrUnsupported
}

func (s *galleryStub) MediaFileName(context.Context, string, string) (string, error) {
	return "", model.ErrUnsupported
}

func (s *galleryStub) SendMedia(context.Context, string, model.Attachment, model.SendOptions) (model.Message, error) {
	return model.Message{}, model.ErrUnsupported
}

func (s *galleryStub) callCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

// scrollToBottom scrolls tab view v to its end. A window that gets no
// frames (occluded on the test display) never lays the pushed page out,
// and the list view keeps its adjustment at 0 × 0 until it does; then
// the test stands in for that layout with a viewport at the bottom and
// the adjustment's "changed" signal, as a real allocation would emit.
func scrollToBottom(v *galleryTabView) {
	adj := v.scroll.VAdjustment()
	if adj.PageSize() > 0 {
		v.geom = nil
		adj.SetValue(adj.Upper())
		return
	}
	v.geom = func() (float64, float64, float64) { return 900, 1000, 100 }
	adj.Emit("changed")
}

// stepScrollToDone pages tab k to the end by scrolling.
func stepScrollToDone(k model.GalleryKind) uiStep {
	return uiStep{"scroll to the end", func(u *ui) bool {
		v := pageOf(u).views[k]
		if v.pager.done && !v.pager.loading {
			return true
		}
		if !v.pager.loading {
			scrollToBottom(v)
			v.maybeMore()
		}
		return false
	}}
}

// TestGalleryPagingRearms: paging waits while the list has no size (not
// laid out yet, or the window gets no frames) and resumes from the
// adjustment's "changed" signal once a layout gives it one, and from
// scrolling past the threshold; it never needs another event.
func TestGalleryPagingRearms(t *testing.T) {
	setupGallery(t)
	stub := newGalleryStub(newM5(t), fake.M5GroupID, 150, 0, 0)
	var v *galleryTabView
	var value, upper, size float64
	runUISteps(t, stub, Options{}, steps(
		stepLoaded,
		stepInfo(fake.M5GroupID),
		stepGalleryPreview,
		stepGalleryPage(model.GalleryMedia),
		uiStep{"no size: waits", func(u *ui) bool {
			v = pageOf(u).views[model.GalleryMedia]
			if len(v.pager.items) != galleryPageSize || v.pager.loading || v.pager.done {
				failf("first page: %d items loading %v", len(v.pager.items), v.pager.loading)
			}
			v.geom = func() (float64, float64, float64) { return value, upper, size }
			v.scroll.VAdjustment().Emit("changed")
			v.maybeMore()
			if v.pager.loading {
				failf("paged without a viewport")
			}
			return true
		}},
		uiStep{"layout re-arms", func(u *ui) bool {
			// A layout (content shorter than the view): "changed" alone
			// pages on.
			value, upper, size = 0, 500, 600
			v.scroll.VAdjustment().Emit("changed")
			if !v.pager.loading {
				failf("allocation did not re-arm paging")
			}
			value, upper, size = 0, 10000, 1000 // the next layout fills the view
			return true
		}},
		uiStep{"second page", func(u *ui) bool { return !v.pager.loading && len(v.pager.items) == 2*galleryPageSize }},
		uiStep{"scroll re-arms", func(u *ui) bool {
			// Scrolled above the threshold: no load; past it: load.
			v.scroll.VAdjustment().Emit("value-changed")
			if v.pager.loading {
				failf("paged above the threshold")
			}
			value = 7000 // 7000+1000 ≥ 0.8×10000
			v.scroll.VAdjustment().Emit("value-changed")
			if !v.pager.loading {
				failf("scrolling past the threshold did not page")
			}
			return true
		}},
		uiStep{"done", func(u *ui) bool { return !v.pager.loading && v.pager.done && len(v.pager.items) == 150 }},
		uiStep{"done stops", func(u *ui) bool {
			v.scroll.VAdjustment().Emit("changed")
			if v.pager.loading {
				failf("paged after done")
			}
			return true
		}},
	)...)
}

func TestGalleryPagingToDone(t *testing.T) {
	setupGallery(t)
	stub := newGalleryStub(newM5(t), fake.M5GroupID, 150, 0, 0)
	runUISteps(t, stub, Options{}, steps(
		stepLoaded,
		stepInfo(fake.M5GroupID),
		stepGalleryPreview,
		stepGalleryPage(model.GalleryMedia),
		stepScrollToDone(model.GalleryMedia),
		uiStep{"all pages", func(u *ui) bool {
			p := pageOf(u)
			v := p.views[model.GalleryMedia]
			if len(v.pager.items) != 150 {
				failf("paged %d", len(v.pager.items))
			}
			// 150 items a day apart: month headers, each label once.
			var seen []string
			for _, k := range v.keys {
				if r := v.byKey[k]; r.Header != "" {
					if slices.Contains(seen, r.Header) {
						failf("month %q twice", r.Header)
					}
					seen = append(seen, r.Header)
				}
			}
			if len(seen) < 5 || int(v.store.NItems()) != len(v.keys) {
				failf("months %v rows %d/%d", seen, v.store.NItems(), len(v.keys))
			}
			p.tabs[model.GalleryDocs].SetActive(true)
			return true
		}},
		uiStep{"docs empty", func(u *ui) bool { return pageOf(u).settled(model.GalleryDocs) }},
		uiStep{"empty text", func(u *ui) bool {
			v := pageOf(u).views[model.GalleryDocs]
			if v.status() != "empty" || !hasLabel(v.root, "No documents") {
				failf("docs status %s", v.status())
			}
			pageOf(u).tabs[model.GalleryLinks].SetActive(true)
			return true
		}},
		uiStep{"links empty", func(u *ui) bool { return pageOf(u).settled(model.GalleryLinks) }},
		uiStep{"links text", func(u *ui) bool {
			if !hasLabel(pageOf(u).views[model.GalleryLinks].root, "No links") {
				failf("no links text")
			}
			return true
		}},
	)...)
}

func TestGalleryVirtualised(t *testing.T) {
	setupGallery(t)
	stub := newGalleryStub(newM5(t), fake.M5GroupID, 5000, 0, 0)
	runUISteps(t, stub, Options{}, steps(
		stepLoaded,
		stepInfo(fake.M5GroupID),
		stepGalleryPreview,
		stepGalleryPage(model.GalleryMedia),
		stepScrollToDone(model.GalleryMedia),
		uiStep{"bounded widgets", func(u *ui) bool {
			v := pageOf(u).views[model.GalleryMedia]
			rows := int(v.store.NItems())
			if len(v.pager.items) != 5000 || rows < 5000/v.cols {
				failf("items %d rows %d (%d columns)", len(v.pager.items), rows, v.cols)
			}
			// Only the rows near the viewport have widgets (GtkListView
			// keeps about 200 items around the visible ones).
			if v.created > 300 || len(v.cells) > 300 {
				failf("%d cells for %d rows", v.created, rows)
			}
			if n := len(boundTiles(v)); n > 300*v.cols {
				failf("%d bound tiles", n)
			}
			return true
		}},
	)...)
}

func TestGalleryErrorRetry(t *testing.T) {
	setupGallery(t)
	stub := newGalleryStub(newM5(t), fake.M5GroupID, 5, 0, 0)
	stub.failFirst = 2 // the strip and the media tab's first page
	runUISteps(t, stub, Options{}, steps(
		stepLoaded,
		stepInfo(fake.M5GroupID),
		uiStep{"strip error", func(u *ui) bool {
			s := galleryOf(u)
			return s != nil && s.failed && s.errBox.Visible()
		}},
		uiStep{"page error", func(u *ui) bool {
			s := galleryOf(u)
			if s.page == nil {
				s.openPage(model.GalleryMedia)
			}
			v := s.page.views[model.GalleryMedia]
			return v.status() == "error" && !v.pager.loading
		}},
		uiStep{"retry", func(u *ui) bool {
			s := galleryOf(u)
			s.load()
			s.page.views[model.GalleryMedia].load()
			return true
		}},
		uiStep{"recovered", func(u *ui) bool {
			s := galleryOf(u)
			v := s.page.views[model.GalleryMedia]
			return s.loaded && !s.errBox.Visible() && len(s.ids) == 3 && v.status() == "items" && len(v.pager.items) == 5
		}},
		uiStep{"later page error", func(u *ui) bool {
			v := pageOf(u).views[model.GalleryMedia]
			v.pager.done = false
			stub.mu.Lock()
			stub.failFirst = stub.calls + 1
			stub.mu.Unlock()
			v.load()
			return true
		}},
		uiStep{"inline retry", func(u *ui) bool {
			v := pageOf(u).views[model.GalleryMedia]
			if v.pager.loading {
				return false
			}
			if !v.moreError.Visible() || v.status() != "items" {
				failf("inline error %v status %s", v.moreError.Visible(), v.status())
			}
			v.maybeMore() // no automatic retry while the error shows
			if v.pager.loading {
				failf("auto retry")
			}
			return true
		}},
	)...)
}

func TestGalleryCloseCancels(t *testing.T) {
	setupGallery(t)
	stub := newGalleryStub(newM5(t), fake.M5GroupID, 40, 0, 0)
	stub.thumbGate = make(chan struct{})
	var page *galleryPage
	var view *galleryTabView
	runUISteps(t, stub, Options{}, steps(
		stepLoaded,
		stepInfo(fake.M5GroupID),
		uiStep{"preview", func(u *ui) bool { s := galleryOf(u); return s != nil && s.loaded }},
		stepGalleryPage(model.GalleryMedia)[0],
		uiStep{"thumbnails asked", func(u *ui) bool {
			page = pageOf(u)
			view = page.views[model.GalleryMedia]
			return len(view.pager.items) == 40 && len(boundTiles(view)) > 0 && stub.thumbActive.Load() > 0
		}},
		uiStep{"close during loads", func(u *ui) bool {
			stub.mu.Lock()
			stub.gate = make(chan struct{})
			stub.mu.Unlock()
			view.pager.done = false
			view.load() // a page load in flight when the panel closes
			u.c.Host().CloseSidePanel(chatInfoPanelID)
			return true
		}},
		uiStep{"cancelled", func(u *ui) bool {
			if !page.closed || page.ctx.Err() == nil {
				failf("page not closed")
			}
			if n := len(boundTiles(view)); n != 0 {
				failf("%d tiles still bound", n)
			}
			if g := galleryHubs[u.c.Host()]; g != nil {
				failf("hub kept %d sections %d pages", len(g.sections), len(g.pages))
			}
			close(stub.gate)
			close(stub.thumbGate)
			return true
		}},
		uiStep{"settled", func(u *ui) bool { return mediaDownloadsFor(u.c.Host()).Settled() && mediaLoaderFor(u.c.Host()).Idle() }},
		uiStep{"nothing after close", func(u *ui) bool {
			if len(view.pager.items) != 40 || len(boundTiles(view)) != 0 {
				failf("after close: items %d", len(view.pager.items))
			}
			tiles := 0 // tile widgets the cells ever had (columns follow the width)
			for _, c := range view.cells {
				tiles += len(c.tiles)
			}
			if n := stub.thumbCalls.Load(); int(n) > max(tiles, view.created*galleryGridColumns)+galleryPreviewCount {
				failf("%d thumbnail calls for %d cells", n, view.created)
			}
			return true
		}},
	)...)
}

func TestGalleryDeleteRemovesTile(t *testing.T) {
	setupGallery(t)
	fb := newM5(t)
	runUISteps(t, fb, Options{}, steps(
		stepLoaded,
		stepInfo(fake.M5GroupID),
		stepGalleryPreview,
		stepGalleryPage(model.GalleryMedia),
		uiStep{"delete", func(u *ui) bool {
			go func() {
				if err := fb.DeleteForMe(context.Background(), fake.M5GroupID, []string{"m5-gif", "m5-media-00"}); err != nil {
					failf("delete: %v", err)
				}
			}()
			return true
		}},
		uiStep{"removed", func(u *ui) bool {
			p, s := pageOf(u), galleryOf(u)
			v := p.views[model.GalleryMedia]
			ids := shownIDs(p, model.GalleryMedia)
			if slices.Contains(ids, "m5-gif") || slices.Contains(ids, "m5-media-00") {
				return false
			}
			if len(ids) != fake.M5GalleryMedia-2 || boundTiles(v)["m5-gif"] != nil {
				failf("left %d", len(ids))
			}
			return !s.loading && !slices.Contains(s.ids, "m5-gif") && len(s.ids) == galleryPreviewCount
		}},
		uiStep{"all removed", func(u *ui) bool {
			v := pageOf(u).views[model.GalleryMedia]
			onGalleryEvent(u.c.Host(), model.Event{Type: model.EventMessageDeleted, ChatID: fake.M5GroupID,
				MessageIDs: shownIDs(pageOf(u), model.GalleryMedia)})
			if len(v.pager.items) != 0 || v.store.NItems() != 0 || v.status() != "empty" {
				failf("after removing all: %d items %d rows %s", len(v.pager.items), v.store.NItems(), v.status())
			}
			// Events of other chats or without IDs change nothing.
			onGalleryEvent(u.c.Host(), model.Event{Type: model.EventMessageRemoved, ChatID: fake.M5GroupID})
			onGalleryEvent(u.c.Host(), model.Event{Type: model.EventNewMessage})
			onGalleryEvent(u.c.Host(), model.Event{Type: model.EventMediaProgress, ChatID: fake.M5GroupID})
			return true
		}},
	)...)
}

func TestGalleryLiveMessage(t *testing.T) {
	setupGallery(t)
	runUISteps(t, newM5(t), Options{}, steps(
		stepLoaded,
		stepInfo(fake.M5GroupID),
		stepGalleryPreview,
		stepGalleryPage(model.GalleryMedia),
		uiStep{"new image and doc", func(u *ui) bool {
			h := u.c.Host()
			now := time.Now()
			img := model.Message{ID: "live-img", ChatID: fake.M5GroupID, Kind: model.KindImage, At: now, Media: &model.Media{}}
			doc := model.Message{ID: "live-doc", Kind: model.KindDocument, At: now, FileName: "x.pdf"}
			onGalleryEvent(h, model.Event{Type: model.EventNewMessage, Message: &img})
			onGalleryEvent(h, model.Event{Type: model.EventNewMessage, ChatID: fake.M5GroupID, Message: &doc})
			onGalleryEvent(h, model.Event{Type: model.EventNewMessage, Message: &img}) // duplicate
			other := img
			other.ID, other.ChatID = "other", "x@g.us"
			onGalleryEvent(h, model.Event{Type: model.EventNewMessage, Message: &other})
			p := pageOf(u)
			ids := shownIDs(p, model.GalleryMedia)
			if ids[0] != "live-img" || slices.Contains(ids, "other") || len(ids) != fake.M5GalleryMedia+1 {
				failf("live image not on top: %v", ids)
			}
			if r := p.views[model.GalleryMedia].byKey[p.views[model.GalleryMedia].keys[0]]; r.Header != "This month" {
				failf("first row %+v", r)
			}
			// Docs was never shown: the first load will include it.
			if len(p.views[model.GalleryDocs].pager.items) != 0 {
				failf("docs inserted before load")
			}
			return true
		}},
		uiStep{"strip reloads once", func(u *ui) bool {
			s := galleryOf(u)
			return !s.loading && !s.queued && len(s.ids) == galleryPreviewCount && s.ids[0] == "m5-gif"
		}},
		uiStep{"unknown key", func(u *ui) bool {
			// A list key without a row hides its cell (no stale content).
			pageOf(u).views[model.GalleryMedia].store.Splice(0, 0, []string{"bogus"})
			return true
		}},
		uiStep{"cell hidden", func(u *ui) bool {
			v := pageOf(u).views[model.GalleryMedia]
			if v.missing == 0 {
				return false
			}
			hidden := 0
			for _, c := range v.cells {
				if !c.root.Visible() {
					hidden++
				}
			}
			if hidden != 1 {
				failf("%d hidden cells", hidden)
			}
			v.store.Remove(0)
			return true
		}},
		uiStep{"month boundary", func(u *ui) bool {
			// A layout from another month is relabelled when shown again.
			v := pageOf(u).views[model.GalleryMedia]
			v.month--
			v.relabel()
			if v.month != galleryMonthKey(time.Now()) {
				failf("not relabelled")
			}
			return true
		}},
	)...)
}

func TestGalleryMessageUpdate(t *testing.T) {
	setupGallery(t)
	runUISteps(t, newM5(t), Options{}, steps(
		stepLoaded,
		stepInfo(fake.M5GroupID),
		stepGalleryPreview,
		stepGalleryPage(model.GalleryLinks),
		uiStep{"link removed by an edit", func(u *ui) bool {
			h := u.c.Host()
			p := pageOf(u)
			edited := model.Message{ID: "m5-link-1", ChatID: fake.M5GroupID, Text: "Lost cat poster (found!)", At: time.Now().Add(-time.Hour)}
			onGalleryEvent(h, model.Event{Type: model.EventMessageUpdate, ChatID: fake.M5GroupID, Message: &edited})
			if slices.Contains(shownIDs(p, model.GalleryLinks), "m5-link-1") {
				failf("edited link kept")
			}
			// An edit adding a link to a shown text joins the tab at its place.
			msg, _ := h.Message(fake.M5GroupID, "m5-g-last")
			url := "https://new.example/x"
			msg.Text = "see " + url
			msg.Entities = []model.Entity{urlEnt(4, len(url), url)}
			onGalleryEvent(h, model.Event{Type: model.EventMessageUpdate, ChatID: fake.M5GroupID, Message: &msg})
			ids := shownIDs(p, model.GalleryLinks)
			if ids[0] != "m5-g-last" || len(ids) != fake.M5GalleryLinks {
				failf("added link %v", ids)
			}
			// An edit of a shown link bumps its revision (rebinds the row).
			msg.Text = "see again " + url
			msg.Entities = []model.Entity{urlEnt(10, len(url), url)}
			onGalleryEvent(h, model.Event{Type: model.EventMessageUpdate, ChatID: fake.M5GroupID, Message: &msg})
			if p.views[model.GalleryLinks].rev["m5-g-last"] != 1 {
				failf("revision %d", p.views[model.GalleryLinks].rev["m5-g-last"])
			}
			// ID-only updates re-read the message from the chat view.
			onGalleryEvent(h, model.Event{Type: model.EventMessageUpdate, ChatID: fake.M5GroupID, MessageIDs: []string{"m5-link-3", "unknown"}})
			return true
		}},
		uiStep{"thumbnail ready", func(u *ui) bool {
			p := pageOf(u)
			p.tabs[model.GalleryMedia].SetActive(true)
			v := p.views[model.GalleryMedia]
			if !v.shown {
				return false
			}
			if !p.settled(model.GalleryMedia) {
				return false
			}
			m := v.pager.items[3]
			md := *m.Media
			md.ThumbPath = m.Media.ThumbPath + ".new"
			onGalleryEvent(u.c.Host(), model.Event{Type: model.EventMediaProgress, ChatID: fake.M5GroupID, MessageIDs: []string{m.ID}, Media: &md})
			if v.pager.items[3].Media.ThumbPath != md.ThumbPath || v.rev[m.ID] != 1 {
				failf("thumbnail not applied")
			}
			// The same path again changes nothing.
			onGalleryEvent(u.c.Host(), model.Event{Type: model.EventMediaProgress, ChatID: fake.M5GroupID, MessageIDs: []string{m.ID}, Media: &md})
			if v.rev[m.ID] != 1 {
				failf("unchanged thumbnail rebound")
			}
			return true
		}},
	)...)
}

func TestGalleryActivate(t *testing.T) {
	setupGallery(t)
	var opened, launched []string
	prevURI, prevLaunch := galleryOpenURI, launchFileFn
	galleryOpenURI = func(link string) { opened = append(opened, link) }
	// Documents go through checkAndLaunch, which ends in launchFileFn.
	launchFileFn = func(_ *gtk.Window, path string, done func(error)) {
		launched = append(launched, path)
		done(nil)
	}
	t.Cleanup(func() { galleryOpenURI, launchFileFn = prevURI, prevLaunch })
	runUISteps(t, newM5(t), Options{}, steps(
		stepLoaded,
		stepInfo(fake.M5GroupID),
		stepGalleryPreview,
		uiStep{"strip tile opens the viewer", func(u *ui) bool {
			tl := galleryOf(u).tiles[2]
			tl.root.Emit("clicked")
			lb := lightboxSlotOf(u.c.Host()).cur
			if lb == nil || lb.closed || lb.msg.ID != tl.m.ID || lb.chat.ID != fake.M5GroupID {
				failf("strip tile did not open the viewer")
				return true
			}
			lb.close()
			return true
		}},
		stepGalleryPage(model.GalleryLinks),
		uiStep{"link", func(u *ui) bool {
			r := pageOf(u).views[model.GalleryLinks].rowFor["m5-link-1"]
			if r == nil {
				return false
			}
			r.root.Emit("clicked")
			if !slices.Equal(opened, []string{"https://example.com/lost/miso"}) {
				failf("opened %v", opened)
			}
			pageOf(u).tabs[model.GalleryDocs].SetActive(true)
			return true
		}},
		uiStep{"docs settled", func(u *ui) bool { return pageOf(u).settled(model.GalleryDocs) }},
		uiStep{"doc twice", func(u *ui) bool {
			r := pageOf(u).views[model.GalleryDocs].rowFor["m5-doc-2"]
			if r == nil {
				return false
			}
			r.root.Emit("clicked")
			busy := r.spinner.Visible()
			r.root.Emit("clicked") // ignored while in flight
			if !busy && len(launched) == 0 {
				failf("no feedback while downloading")
			}
			return true
		}},
		uiStep{"launched once", func(u *ui) bool {
			if len(launched) > 1 {
				failf("launched %v", launched)
			}
			return len(launched) == 1 && !pageOf(u).views[model.GalleryDocs].rowFor["m5-doc-2"].spinner.Visible()
		}},
		uiStep{"progress", func(u *ui) bool {
			p := pageOf(u)
			p.docBusy["m5-doc-1"] = ""
			md := model.Media{State: model.MediaDownloading, Progress: 40}
			onGalleryEvent(u.c.Host(), model.Event{Type: model.EventMediaProgress, ChatID: fake.M5GroupID, MessageIDs: []string{"m5-doc-1"}, Media: &md})
			if r := p.views[model.GalleryDocs].rowFor["m5-doc-1"]; r != nil && r.sub.Text() != "Downloading… 40%" {
				failf("progress %q", r.sub.Text())
			}
			md.Progress = 0
			p.mediaChanged("m5-doc-1", &md)
			if p.docBusy["m5-doc-1"] != "Downloading…" {
				failf("progress text %q", p.docBusy["m5-doc-1"])
			}
			delete(p.docBusy, "m5-doc-1")
			p.views[model.GalleryDocs].refreshBusy("m5-doc-1")
			return true
		}},
		uiStep{"media tile", func(u *ui) bool {
			if toast(u) == "Couldn't find this message in the chat" {
				failf("jump failed")
			}
			pageOf(u).tabs[model.GalleryMedia].SetActive(true)
			return true
		}},
		uiStep{"media settled", func(u *ui) bool { return pageOf(u).settled(model.GalleryMedia) }},
		uiStep{"tile opens the viewer", func(u *ui) bool {
			tl := boundTiles(pageOf(u).views[model.GalleryMedia])["m5-media-03"]
			if tl == nil {
				return false
			}
			jumps := u.c.Host().jumps
			tl.root.Emit("clicked")
			lb := lightboxSlotOf(u.c.Host()).cur
			if lb == nil || lb.closed || lb.msg.ID != "m5-media-03" || u.c.Host().jumps != jumps {
				failf("tile did not open the viewer (or jumped)")
			}
			return true
		}},
		uiStep{"viewer can step through the chat's media", func(u *ui) bool {
			lb := lightboxSlotOf(u.c.Host()).cur
			return lb.gal != nil && lb.nav.HasOlder() && lb.nav.HasNewer()
		}},
		uiStep{"go to message", func(u *ui) bool {
			h := u.c.Host()
			lb := lightboxSlotOf(h).cur
			jumps := h.jumps
			over := u.panel.overlaid()
			if !lb.gotoMsg.Visible() || lb.gotoMsg.TooltipText() != "Go to message" {
				failf("no Go to message button")
			}
			lb.gotoMsg.Emit("clicked")
			if !lb.closed || h.jumps != jumps+1 {
				failf("go to message: closed %v, jumps %d", lb.closed, h.jumps-jumps)
			}
			lb.goToMessage() // closed: nothing
			if h.jumps != jumps+1 {
				failf("closed lightbox jumped")
			}
			// A panel over the chat closes so the message shows; one
			// beside it stays.
			if open := h.SidePanelID() == chatInfoPanelID; open == over {
				failf("overlaid %v, panel open %v", over, open)
			}
			jumpToMediaMessage(h, fake.M5GroupID, "no-such-message")
			jumpToMediaMessage(nil, fake.M5GroupID, "x")
			return true
		}},
		uiStep{"not found toast", func(u *ui) bool { return toast(u) == "Couldn't find this message in the chat" }},
	)...)
}

// galleryOnly adds only MediaGallery to a backend (no MediaService).
type galleryOnly struct {
	model.Backend
	g model.MediaGallery
}

func (b galleryOnly) ChatGallery(ctx context.Context, chatID string, kind model.GalleryKind, limit int, before *model.Cursor) ([]model.Message, error) {
	return b.g.ChatGallery(ctx, chatID, kind, limit, before)
}

func TestGalleryDocWithoutMediaService(t *testing.T) {
	setupGallery(t)
	fb := newM5(t)
	b := galleryOnly{Backend: bareBackend{fb}, g: fb}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(fake.M5GroupID),
		uiStep{"open info", func(u *ui) bool {
			chat, _ := u.c.Host().OpenChat()
			openChatInfo(u.c.Host(), chat)
			return true
		}},
		uiStep{"loaded", func(u *ui) bool { p := panelOf(u); return p != nil && p.loaded }},
		stepGalleryPreview,
		uiStep{"strip thumbs from ThumbPath", func(u *ui) bool {
			for _, tl := range galleryOf(u).tiles {
				if !tl.hasThumb {
					return false
				}
			}
			return true
		}},
		stepGalleryPage(model.GalleryDocs),
		uiStep{"doc toast", func(u *ui) bool {
			r := pageOf(u).views[model.GalleryDocs].rowFor["m5-doc-0"]
			if r == nil {
				return false
			}
			r.root.Emit("clicked")
			if toast(u) != "Download not available" {
				failf("toast %q", toast(u))
			}
			return true
		}},
	)...)
}

func TestGalleryBackRow(t *testing.T) {
	setupGallery(t)
	runUISteps(t, newM5(t), Options{}, steps(
		stepLoaded,
		stepInfo(fake.M5GroupID),
		stepGalleryPreview,
		uiStep{"head opens", func(u *ui) bool {
			galleryOf(u).head.Emit("clicked")
			p := panelOf(u)
			if p.nav.depth() != 1 || galleryOf(u).page == nil || p.nav.title[0] != "Media, links and docs" {
				failf("depth %d", p.nav.depth())
			}
			return true
		}},
		uiStep{"page settled", func(u *ui) bool { return pageOf(u).settled(model.GalleryMedia) }},
		uiStep{"back", func(u *ui) bool {
			p := panelOf(u)
			page := galleryOf(u).page
			if !pressShortcut(p.nav.stack, "Escape") {
				failf("escape not handled")
			}
			if p.nav.depth() != 0 || galleryOf(u).page != nil || !page.closed || p.nav.stack.VisibleChildName() != "info" {
				failf("back: depth %d", p.nav.depth())
			}
			if g := galleryHubs[u.c.Host()]; g == nil || len(g.pages) != 0 || len(g.sections) != 1 {
				failf("hub after back")
			}
			if u.c.Host().SidePanelID() != chatInfoPanelID {
				failf("panel closed by back")
			}
			page.close() // idempotent
			page.newMessage(model.Message{ID: "x", Kind: model.KindImage})
			page.update(model.Message{ID: "x", Kind: model.KindImage})
			page.mediaChanged("x", &model.Media{})
			page.remove([]string{"x"})
			page.show(model.GalleryLinks)
			page.openDoc(model.Message{ID: "x"})
			return true
		}},
		uiStep{"start tab fallback", func(u *ui) bool {
			p := newGalleryPage(u.c.Host(), panelOf(u).chat, model.GalleryKind(42))
			if p == nil || p.current != model.GalleryMedia {
				failf("fallback tab")
			}
			p.close()
			if newGalleryPage(nil, model.Chat{}, model.GalleryMedia) != nil {
				failf("nil host")
			}
			if s := newGallerySection(nil, model.Chat{}, nil); s != nil {
				failf("nil host section")
			}
			return true
		}},
	)...)
}

// linksBound waits until the rows of two links have been bound. Rows
// below a short window (the compositor may grant less than the list) are
// bound once scrolled to: the step scrolls down a page while waiting.
func linksBound() uiStep {
	seen := map[string]bool{}
	return uiStep{"links bound", func(u *ui) bool {
		v := pageOf(u).views[model.GalleryLinks]
		for _, l := range []string{"Recycling schedule 2026", "council.example.gov"} {
			seen[l] = seen[l] || hasLabel(v.root, l)
		}
		if seen["Recycling schedule 2026"] && seen["council.example.gov"] {
			return true
		}
		a := v.scroll.VAdjustment()
		a.SetValue(min(a.Value()+a.PageSize()/2, a.Upper()-a.PageSize()))
		return false
	}}
}
