package gtkui

import (
	"context"
	"errors"
	"image"
	"log"
	"slices"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// The "Media, links and docs" section of the chat info panel (M5 U2): a
// header row that opens the gallery page and a strip of the newest media
// thumbnails (WhatsApp), or "No media available" (React ChatInfo.tsx).
// It replaces U1's placeholder (section ID "media", order 20).

// galleryLoadTimeout bounds one gallery query.
const galleryLoadTimeout = 30 * time.Second

func init() { registerGallery() }

// registerGallery registers the info section, the event handlers and the
// screenshot actions (init; tests call it after isolateExtensions and
// isolateInfoSections).
func registerGallery() {
	registerInfoSection(infoSectionSpec{ID: infoSecMedia, Order: 20, New: newGallerySection})
	for _, t := range []model.EventType{model.EventNewMessage, model.EventMessageDeleted, model.EventMessageRemoved} {
		registerEventHandler(t, "gallery", onGalleryEvent)
	}
	registerGalleryShots()
}

// galleryHub tracks the live gallery views of one Host (main thread).
type galleryHub struct {
	sections []*galleryInfoSection
	pages    []*galleryPage
}

var galleryHubs = map[*Host]*galleryHub{}

func galleryHubOf(h *Host) *galleryHub {
	g := galleryHubs[h]
	if g == nil {
		g = &galleryHub{}
		galleryHubs[h] = g
	}
	return g
}

// dropGalleryHub forgets h's hub once it holds no views.
func dropGalleryHub(h *Host) {
	if g := galleryHubs[h]; g != nil && len(g.sections) == 0 && len(g.pages) == 0 {
		delete(galleryHubs, h)
	}
}

// onGalleryEvent keeps open strips and pages in step with new, revoked
// and removed messages.
func onGalleryEvent(h *Host, ev model.Event) {
	g := galleryHubs[h]
	if g == nil {
		return
	}
	switch ev.Type {
	case model.EventNewMessage:
		if ev.Message == nil {
			return
		}
		m := *ev.Message
		chatID := m.ChatID
		if chatID == "" {
			chatID = ev.ChatID
		}
		for _, s := range slices.Clone(g.sections) {
			if s.chat.ID == chatID && inGalleryKind(m, model.GalleryMedia) {
				s.load()
			}
		}
		for _, p := range slices.Clone(g.pages) {
			if p.chat.ID == chatID {
				p.newMessage(m)
			}
		}
	case model.EventMessageDeleted, model.EventMessageRemoved:
		if len(ev.MessageIDs) == 0 {
			return
		}
		for _, s := range slices.Clone(g.sections) {
			if s.chat.ID == ev.ChatID && s.shows(ev.MessageIDs) {
				s.load()
			}
		}
		for _, p := range slices.Clone(g.pages) {
			if p.chat.ID == ev.ChatID {
				p.remove(ev.MessageIDs)
			}
		}
	}
}

// galleryInfoSection is the info page block. Main thread only.
type galleryInfoSection struct {
	h    *Host
	chat model.Chat
	nav  infoNav
	gal  model.MediaGallery
	ms   model.MediaService // nil: thumbnails from ThumbPath only

	ctx    context.Context
	cancel context.CancelFunc
	queue  *thumbQueue
	gen    int
	// loading: a query is in flight; loaded: a result arrived; failed:
	// the last query failed.
	loading, loaded, failed bool
	closed                  bool

	root   *gtk.Box
	head   *gtk.Button
	strip  *gtk.Box
	empty  *gtk.Label
	errBox *gtk.Box
	tiles  []*galleryTile
	ids    []string
	page   *galleryPage // the pushed gallery page
}

// newGallerySection builds the section; nil (no block) when the backend
// cannot page a gallery.
func newGallerySection(h *Host, chat model.Chat, nav infoNav) infoSection {
	if h == nil || chat.ID == "" {
		return nil
	}
	gal, ok := h.Backend().(model.MediaGallery)
	if !ok {
		return nil
	}
	s := &galleryInfoSection{h: h, chat: chat, nav: nav, gal: gal}
	s.ms, _ = h.Backend().(model.MediaService)
	s.ctx, s.cancel = context.WithCancel(ctxOf(h.c))
	s.queue = newThumbQueue(s.ctx, h.c.Post, maxThumbWorkers)
	s.build()
	g := galleryHubOf(h)
	g.sections = append(g.sections, s)
	s.load()
	return s
}

func (s *galleryInfoSection) build() {
	label := gtk.NewLabel(i18n.T("Media, links and docs"))
	label.AddCSSClass("info-row-title")
	label.SetXAlign(0)
	label.SetHExpand(true)
	row := gtk.NewBox(gtk.OrientationHorizontal, 12)
	row.Append(newIcon(iconInfoMedia, 20, "info-icon"))
	row.Append(label)
	row.Append(newIcon(iconGalleryChevronR, 20, "info-icon"))
	s.head = gtk.NewButton()
	s.head.AddCSSClass("info-row-button")
	s.head.AddCSSClass("gallery-head")
	s.head.SetChild(row)
	s.head.ConnectClicked(func() { s.openPage(model.GalleryMedia) })

	s.strip = gtk.NewBox(gtk.OrientationHorizontal, 4)
	s.strip.AddCSSClass("gallery-strip")
	s.strip.SetHAlign(gtk.AlignStart)
	s.strip.SetVisible(false)

	s.empty = gtk.NewLabel(i18n.T("No media available"))
	s.empty.AddCSSClass("info-muted")
	s.empty.AddCSSClass("info-media-empty")
	s.empty.SetXAlign(0)
	s.empty.SetVisible(false)

	errLabel := gtk.NewLabel(i18n.T("Couldn't load media"))
	errLabel.AddCSSClass("info-muted")
	errLabel.SetXAlign(0)
	errLabel.SetHExpand(true)
	retry := gtk.NewButtonWithLabel(i18n.T("Retry"))
	retry.AddCSSClass("gallery-retry")
	retry.ConnectClicked(s.load)
	s.errBox = gtk.NewBox(gtk.OrientationHorizontal, 8)
	s.errBox.AddCSSClass("gallery-inline-error")
	s.errBox.Append(errLabel)
	s.errBox.Append(retry)
	s.errBox.SetVisible(false)

	s.root = infoBlock()
	s.root.AddCSSClass("gallery-section")
	s.root.Append(s.head)
	s.root.Append(s.strip)
	s.root.Append(s.empty)
	s.root.Append(s.errBox)
}

func (s *galleryInfoSection) Root() gtk.Widgetter { return s.root }

// Refresh: group/contact details do not change the media.
func (s *galleryInfoSection) Refresh() {}

// Close cancels the strip's work and forgets the section.
func (s *galleryInfoSection) Close() {
	if s.closed {
		return
	}
	s.closed = true
	s.cancel()
	s.queue.close()
	if s.page != nil {
		s.page.close()
		s.page = nil
	}
	g := galleryHubOf(s.h)
	g.sections = slices.DeleteFunc(g.sections, func(o *galleryInfoSection) bool { return o == s })
	dropGalleryHub(s.h)
}

// load queries the newest media off the main thread (a newer load
// supersedes one in flight).
func (s *galleryInfoSection) load() {
	if s.closed || s.h.c.Post == nil {
		return
	}
	s.gen++
	gen := s.gen
	s.loading = true
	gal, id, post := s.gal, s.chat.ID, s.h.c.Post
	ctx, cancel := context.WithTimeout(s.ctx, galleryLoadTimeout)
	go func() {
		defer cancel()
		msgs, err := gal.ChatGallery(ctx, id, model.GalleryMedia, galleryPreviewCount, nil)
		post(func() { s.loadResult(gen, msgs, err) })
	}()
}

func (s *galleryInfoSection) loadResult(gen int, msgs []model.Message, err error) {
	if s.closed || gen != s.gen {
		return
	}
	s.loading = false
	if err != nil {
		if errors.Is(err, context.Canceled) && s.ctx.Err() != nil {
			return
		}
		log.Printf("gallery preview %s: %v", s.chat.ID, err)
		s.failed = true
		if !s.loaded {
			s.errBox.SetVisible(true)
		}
		return
	}
	s.failed = false
	s.loaded = true
	s.errBox.SetVisible(false)
	msgs = msgs[:min(len(msgs), galleryPreviewCount)]
	ids := make([]string, len(msgs))
	for i, m := range msgs {
		ids[i] = m.ID
	}
	s.empty.SetVisible(len(msgs) == 0)
	s.strip.SetVisible(len(msgs) > 0)
	if slices.Equal(ids, s.ids) {
		return // unchanged: keep the decoded thumbnails
	}
	for _, t := range s.tiles {
		s.strip.Remove(t.root)
	}
	s.tiles, s.ids = nil, ids
	for _, m := range msgs {
		t := newGalleryTile(m, galleryTileSide, func() { galleryJump(s.h, s.chat.ID, m.ID) })
		s.tiles = append(s.tiles, t)
		s.strip.Append(t.root)
		queueThumb(s.queue, s.ms, s.chat.ID, m, galleryTileSide, func(img *image.RGBA) { t.setThumb(img) })
	}
}

// shows reports whether the strip shows one of ids.
func (s *galleryInfoSection) shows(ids []string) bool {
	return slices.ContainsFunc(s.ids, func(id string) bool { return slices.Contains(ids, id) })
}

// thumbsIdle reports whether no thumbnail job is queued or running.
func (s *galleryInfoSection) thumbsIdle() bool {
	return s.queue.running == 0 && len(s.queue.pending) == 0
}

// openPage pushes the gallery page on tab kind.
func (s *galleryInfoSection) openPage(kind model.GalleryKind) {
	if s.closed || s.nav == nil {
		return
	}
	p := newGalleryPage(s.h, s.chat, kind)
	if p == nil {
		return
	}
	s.page = p
	s.nav.Push(i18n.T("Media, links and docs"), p.root, func() {
		p.close()
		if s.page == p {
			s.page = nil
		}
	})
}

// galleryJump scrolls the chat to a media message (its bubble opens the
// lightbox, M4); a toast says when it cannot be found.
func galleryJump(h *Host, chatID, id string) {
	h.JumpToMessage(chatID, id, func(found bool) {
		if !found {
			h.Toast(i18n.T("Couldn't find this message in the chat"))
		}
	})
}

// gallerySectionOf is the gallery section of an info panel (nil = none).
func gallerySectionOf(p *chatInfoPanel) *galleryInfoSection {
	if p == nil {
		return nil
	}
	for _, s := range p.sections {
		if g, ok := s.(*galleryInfoSection); ok {
			return g
		}
	}
	return nil
}

// --- screenshot actions ----------------------------------------------

// registerGalleryShots: "m5-gallery-preview" (group info with the strip)
// and "m5-gallery-media|links|docs" (the page on that tab), on the fake
// m5 group (12 media, 5 links, 4 docs).
func registerGalleryShots() {
	registerScreenshotAction("m5-gallery-preview", func(h *Host, done func(error)) {
		shotInfo(h, shotGroupID, infoGroup, func(p *chatInfoPanel) error {
			s := gallerySectionOf(p)
			if s == nil {
				return errors.New("no gallery section")
			}
			return shotUntil(func() bool { return s.loaded && !s.loading && s.thumbsIdle() })
		}, done)
	})
	for _, k := range []struct {
		name string
		kind model.GalleryKind
	}{{"m5-gallery-media", model.GalleryMedia}, {"m5-gallery-links", model.GalleryLinks}, {"m5-gallery-docs", model.GalleryDocs}} {
		registerScreenshotAction(k.name, func(h *Host, done func(error)) {
			shotInfo(h, shotGroupID, infoGroup, func(p *chatInfoPanel) error {
				s := gallerySectionOf(p)
				if s == nil {
					return errors.New("no gallery section")
				}
				if s.page == nil {
					s.openPage(k.kind)
				}
				if s.page == nil {
					return errors.New("gallery page did not open")
				}
				return shotUntil(func() bool { return s.page.settled(k.kind) })
			}, done)
		})
	}
}
