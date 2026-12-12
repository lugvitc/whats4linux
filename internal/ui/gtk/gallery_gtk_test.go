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

func TestGallerySectionPreview(t *testing.T) {
	setupGallery(t)
	runUISteps(t, newM5(t), Options{}, steps(
		stepLoaded,
		stepInfo(fake.M5GroupID),
		stepGalleryPreview,
		uiStep{"group strip", func(u *ui) bool {
			p, s := panelOf(u), galleryOf(u)
			if !slices.Contains(p.ids, "media") || len(s.tiles) != galleryPreviewCount || !s.strip.Visible() || s.empty.Visible() {
				failf("strip: ids %v tiles %d", p.ids, len(s.tiles))
			}
			for _, tl := range s.tiles {
				if !tl.hasThumb {
					failf("tile %s without thumbnail", tl.m.ID)
				}
			}
			// Newest first: the GIF, the video, then the last image.
			if s.ids[0] != "m5-gif" || s.ids[1] != "m5-video" {
				failf("order %v", s.ids)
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
			if len(s.tiles) != 0 || !s.empty.Visible() || s.strip.Visible() {
				failf("contact strip %d", len(s.tiles))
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

// tabCount is the number of item widgets of tab k.
func tabCount(p *galleryPage, k model.GalleryKind) int { return len(p.views[k].items) }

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
			if tabCount(p, model.GalleryMedia) != fake.M5GalleryMedia || !v.pager.done || v.status() != "items" {
				failf("media %d done %v status %s", tabCount(p, model.GalleryMedia), v.pager.done, v.status())
			}
			if p.views[model.GalleryLinks].shown || p.views[model.GalleryDocs].shown {
				failf("hidden tabs loaded early")
			}
			if !p.tabs[model.GalleryMedia].Active() {
				failf("media tab not active")
			}
			// Every tile has a thumbnail; the video shows a duration badge.
			for id, it := range v.items {
				if !it.tile.hasThumb {
					failf("tile %s without thumbnail", id)
				}
			}
			if !hasLabel(v.items["m5-gif"].tile.root, "GIF") || len(labels(v.items["m5-video"].tile.root)) != 1 {
				failf("badges: gif %q video %q", labels(v.items["m5-gif"].tile.root), labels(v.items["m5-video"].tile.root))
			}
			if p.queue.peak > maxThumbWorkers {
				failf("thumbnail workers %d", p.queue.peak)
			}
			return true
		}},
		uiStep{"links tab", func(u *ui) bool { pageOf(u).tabs[model.GalleryLinks].SetActive(true); return true }},
		uiStep{"links settled", func(u *ui) bool { return pageOf(u).settled(model.GalleryLinks) }},
		uiStep{"links", func(u *ui) bool {
			p := pageOf(u)
			if tabCount(p, model.GalleryLinks) != fake.M5GalleryLinks || p.stack.VisibleChildName() != "links" {
				failf("links %d", tabCount(p, model.GalleryLinks))
			}
			expectLabels("links", p.views[model.GalleryLinks].root, "Recycling schedule 2026", "example.org", "council.example.gov")
			return true
		}},
		uiStep{"docs tab", func(u *ui) bool { pageOf(u).tabs[model.GalleryDocs].SetActive(true); return true }},
		uiStep{"docs settled", func(u *ui) bool { return pageOf(u).settled(model.GalleryDocs) }},
		uiStep{"docs", func(u *ui) bool {
			p := pageOf(u)
			if tabCount(p, model.GalleryDocs) != fake.M5GalleryDocs {
				failf("docs %d", tabCount(p, model.GalleryDocs))
			}
			expectLabels("docs", p.views[model.GalleryDocs].root, "Parking_Rules.pdf", "Emergency_Contacts.pdf")
			if p.tabs[model.GalleryMedia].Active() || p.tabs[model.GalleryLinks].Active() {
				failf("tabs not exclusive")
			}
			return true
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

func TestGalleryPagingToDone(t *testing.T) {
	setupGallery(t)
	stub := newGalleryStub(newM5(t), fake.M5GroupID, 150, 0, 0)
	runUISteps(t, stub, Options{}, steps(
		stepLoaded,
		stepInfo(fake.M5GroupID),
		stepGalleryPreview,
		stepGalleryPage(model.GalleryMedia),
		uiStep{"scroll to the end", func(u *ui) bool {
			v := pageOf(u).views[model.GalleryMedia]
			if v.pager.done {
				return true
			}
			if !v.pager.loading {
				adj := v.scroll.VAdjustment()
				adj.SetValue(adj.Upper())
				v.maybeMore()
			}
			return false
		}},
		uiStep{"all pages", func(u *ui) bool {
			p := pageOf(u)
			v := p.views[model.GalleryMedia]
			if tabCount(p, model.GalleryMedia) != 150 || len(v.pager.items) != 150 {
				failf("paged %d", tabCount(p, model.GalleryMedia))
			}
			// 150 items over 5 months a day apart: month sections, each
			// label once.
			var seen []string
			for _, mo := range v.months {
				if slices.Contains(seen, mo.label) {
					failf("month %q twice", mo.label)
				}
				seen = append(seen, mo.label)
			}
			if len(seen) < 5 {
				failf("months %v", seen)
			}
			// The strip and the page each run at most maxThumbWorkers.
			if stub.thumbPeak.Load() > 2*maxThumbWorkers || p.queue.peak > maxThumbWorkers {
				failf("thumbnail concurrency %d", stub.thumbPeak.Load())
			}
			// Links and docs of the stub are empty.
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
			return s.loaded && !s.errBox.Visible() && len(s.tiles) == 3 && v.status() == "items" && len(v.items) == 5
		}},
		uiStep{"later page error", func(u *ui) bool {
			// A failing next page shows the inline retry, not the error page.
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
		uiStep{"thumbnails busy", func(u *ui) bool {
			page = pageOf(u)
			view = page.views[model.GalleryMedia]
			return len(view.items) == 40 && page.queue.running == maxThumbWorkers
		}},
		uiStep{"bounded", func(u *ui) bool {
			if page.queue.running > maxThumbWorkers || len(page.queue.pending) != 40-maxThumbWorkers {
				failf("running %d pending %d", page.queue.running, len(page.queue.pending))
			}
			// A load in flight when the panel closes.
			stub.mu.Lock()
			stub.gate = make(chan struct{})
			stub.mu.Unlock()
			view.pager.done = false
			view.load()
			u.c.Host().CloseSidePanel(chatInfoPanelID)
			return true
		}},
		uiStep{"cancelled", func(u *ui) bool {
			if !page.closed || page.ctx.Err() == nil || len(page.queue.pending) != 0 {
				failf("page not closed")
			}
			return stub.thumbActive.Load() == 0
		}},
		uiStep{"nothing after close", func(u *ui) bool {
			close(stub.gate)
			close(stub.thumbGate)
			if len(view.items) != 40 || page.queue.peak > maxThumbWorkers || stub.thumbPeak.Load() > maxThumbWorkers+galleryPreviewCount {
				failf("items %d peak %d", len(view.items), stub.thumbPeak.Load())
			}
			if g := galleryHubs[u.c.Host()]; g != nil {
				failf("hub kept %d sections %d pages", len(g.sections), len(g.pages))
			}
			return true
		}},
		uiStep{"settle", func(u *ui) bool {
			if len(view.items) != 40 || stub.thumbCalls.Load() > maxThumbWorkers+galleryPreviewCount {
				failf("after close: items %d thumbnail calls %d", len(view.items), stub.thumbCalls.Load())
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
			if v.items["m5-gif"] != nil || v.items["m5-media-00"] != nil {
				return false
			}
			if len(v.items) != fake.M5GalleryMedia-2 || len(v.pager.items) != fake.M5GalleryMedia-2 {
				failf("left %d", len(v.items))
			}
			return !slices.Contains(s.ids, "m5-gif") && len(s.tiles) == galleryPreviewCount
		}},
		uiStep{"month emptied", func(u *ui) bool {
			// Removing every item of a tab removes its months and shows
			// the empty text.
			v := pageOf(u).views[model.GalleryMedia]
			var ids []string
			for id := range v.items {
				ids = append(ids, id)
			}
			onGalleryEvent(u.c.Host(), model.Event{Type: model.EventMessageDeleted, ChatID: fake.M5GroupID, MessageIDs: ids})
			if len(v.items) != 0 || len(v.months) != 0 || v.status() != "empty" {
				failf("after removing all: %d items %d months %s", len(v.items), len(v.months), v.status())
			}
			// Events of other chats or without IDs change nothing.
			onGalleryEvent(u.c.Host(), model.Event{Type: model.EventMessageRemoved, ChatID: fake.M5GroupID})
			onGalleryEvent(u.c.Host(), model.Event{Type: model.EventNewMessage})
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
			v := p.views[model.GalleryMedia]
			if v.items["live-img"] == nil || v.pager.items[0].ID != "live-img" || v.items["other"] != nil {
				failf("live image not on top")
			}
			if v.months[0].label != "This month" || v.months[0].count < 1 {
				failf("month %q", v.months[0].label)
			}
			// Docs was never shown: the first load will include it.
			if len(p.views[model.GalleryDocs].items) != 0 {
				failf("docs prepended before load")
			}
			return true
		}},
		uiStep{"strip reloads", func(u *ui) bool {
			s := galleryOf(u)
			return !s.loading && len(s.ids) == galleryPreviewCount
		}},
	)...)
}

func TestGalleryActivate(t *testing.T) {
	setupGallery(t)
	var opened, launched []string
	prevURI, prevFile := galleryOpenURI, galleryLaunchFile
	galleryOpenURI = func(link string) { opened = append(opened, link) }
	galleryLaunchFile = func(_ *gtk.Window, path string) { launched = append(launched, path) }
	t.Cleanup(func() { galleryOpenURI, galleryLaunchFile = prevURI, prevFile })
	runUISteps(t, newM5(t), Options{}, steps(
		stepLoaded,
		stepInfo(fake.M5GroupID),
		stepGalleryPreview,
		uiStep{"strip tile jumps", func(u *ui) bool {
			galleryOf(u).tiles[2].root.Emit("clicked")
			return true
		}},
		stepGalleryPage(model.GalleryLinks),
		uiStep{"link", func(u *ui) bool {
			v := pageOf(u).views[model.GalleryLinks]
			v.items["m5-link-1"].row.root.Emit("clicked")
			if !slices.Equal(opened, []string{"https://example.com/lost/miso"}) {
				failf("opened %v", opened)
			}
			pageOf(u).tabs[model.GalleryDocs].SetActive(true)
			return true
		}},
		uiStep{"docs settled", func(u *ui) bool { return pageOf(u).settled(model.GalleryDocs) }},
		uiStep{"doc", func(u *ui) bool {
			pageOf(u).views[model.GalleryDocs].items["m5-doc-2"].row.root.Emit("clicked")
			return true
		}},
		uiStep{"launched", func(u *ui) bool { return len(launched) == 1 }},
		uiStep{"media tile", func(u *ui) bool {
			if toast(u) == "Couldn't find this message in the chat" {
				failf("jump failed")
			}
			pageOf(u).tabs[model.GalleryMedia].SetActive(true)
			return true
		}},
		uiStep{"media settled", func(u *ui) bool { return pageOf(u).settled(model.GalleryMedia) }},
		uiStep{"tile", func(u *ui) bool {
			pageOf(u).views[model.GalleryMedia].items["m5-media-03"].tile.root.Emit("clicked")
			galleryJump(u.c.Host(), fake.M5GroupID, "no-such-message")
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
					failf("no thumb without MediaService")
				}
			}
			return true
		}},
		stepGalleryPage(model.GalleryDocs),
		uiStep{"doc toast", func(u *ui) bool {
			pageOf(u).views[model.GalleryDocs].items["m5-doc-0"].row.root.Emit("clicked")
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
			// The info page is still live and Escape now closes the panel.
			if u.c.Host().SidePanelID() != chatInfoPanelID {
				failf("panel closed by back")
			}
			page.close() // idempotent
			page.newMessage(model.Message{ID: "x", Kind: model.KindImage})
			page.remove([]string{"x"})
			page.show(model.GalleryLinks)
			page.openDoc(model.Message{})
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
