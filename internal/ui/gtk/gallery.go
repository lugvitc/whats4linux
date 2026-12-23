package gtkui

import (
	"context"
	"errors"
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
	for _, t := range []model.EventType{model.EventNewMessage, model.EventMessageUpdate, model.EventMessageDeleted,
		model.EventMessageRemoved, model.EventMediaProgress} {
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

// onGalleryEvent keeps open strips and pages in step with new, changed,
// revoked and removed messages and with thumbnail and download progress.
func onGalleryEvent(h *Host, ev model.Event) {
	g := galleryHubs[h]
	if g == nil {
		return
	}
	switch ev.Type {
	case model.EventNewMessage, model.EventMessageUpdate:
		var msgs []model.Message
		chatID := ev.ChatID
		if ev.Message != nil {
			msgs = []model.Message{*ev.Message}
			if ev.Message.ChatID != "" {
				chatID = ev.Message.ChatID
			}
		} else if ev.Type == model.EventMessageUpdate {
			for _, id := range ev.MessageIDs { // aux data changed: re-read
				if m, ok := h.Message(chatID, id); ok {
					msgs = append(msgs, m)
				}
			}
		}
		for _, m := range msgs {
			for _, s := range slices.Clone(g.sections) {
				if s.chat.ID == chatID && (inGalleryKind(m, model.GalleryMedia) || s.shows([]string{m.ID})) {
					s.requestReload()
				}
			}
			for _, p := range slices.Clone(g.pages) {
				switch {
				case p.chat.ID != chatID:
				case ev.Type == model.EventNewMessage:
					p.newMessage(m)
				default:
					p.update(m)
				}
			}
		}
	case model.EventMediaProgress:
		if ev.Media == nil || len(ev.MessageIDs) == 0 {
			return
		}
		id := ev.MessageIDs[0]
		for _, s := range slices.Clone(g.sections) {
			if s.chat.ID == ev.ChatID && s.shows([]string{id}) && !s.hasThumb(id) &&
				(ev.Media.ThumbPath != "" || ev.Media.State == model.MediaReady) {
				s.requestReload()
			}
		}
		for _, p := range slices.Clone(g.pages) {
			if p.chat.ID == ev.ChatID {
				p.mediaChanged(id, ev.Media)
			}
		}
	case model.EventMessageDeleted, model.EventMessageRemoved:
		if len(ev.MessageIDs) == 0 {
			return
		}
		for _, s := range slices.Clone(g.sections) {
			if s.chat.ID == ev.ChatID && s.shows(ev.MessageIDs) {
				s.requestReload()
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

	ctx    context.Context
	cancel context.CancelFunc
	gen    int
	// loading: a query is in flight; loaded: a result arrived; failed:
	// the last query failed; queued: a coalesced reload is posted; dirty:
	// reload again when the query in flight returns.
	loading, loaded, failed bool
	queued, dirty           bool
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
	s.ctx, s.cancel = context.WithCancel(ctxOf(h.c))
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

	s.strip = newGalleryStrip()
	s.strip.AddCSSClass("gallery-strip")
	s.strip.SetHAlign(gtk.AlignStart)
	s.strip.SetVisible(false)
	for range galleryPreviewCount {
		t := newGalleryTile(galleryTileSide, func(m model.Message) { openGalleryMedia(s.h, s.chat.ID, m) })
		// The strip sizes its tiles (the picture is still decoded for the
		// largest side): a tile's own minimum must not hold the panel wide.
		t.pic.SetSizeRequest(galleryStripTileMin, galleryStripTileMin)
		t.root.SetVisible(false)
		s.tiles = append(s.tiles, t)
		s.strip.Append(t.root)
	}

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
	for _, t := range s.tiles {
		t.unbind()
	}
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
	if s.dirty { // something changed while the query ran
		s.dirty = false
		s.load()
		return
	}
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
	s.ids = ids
	for i, t := range s.tiles {
		if i < len(msgs) {
			t.bind(s.h, s.chat.ID, msgs[i]) // an unchanged tile keeps its thumbnail
		} else {
			t.unbind()
			t.root.SetVisible(false)
		}
	}
}

// requestReload reloads the strip once per main-loop turn however many
// events asked for it (coalesced), after a query in flight returns.
func (s *galleryInfoSection) requestReload() {
	if s.closed || s.queued || s.h.c.Post == nil {
		return
	}
	s.queued = true
	s.h.c.Post(func() {
		s.queued = false
		switch {
		case s.closed:
		case s.loading:
			s.dirty = true
		default:
			s.load()
		}
	})
}

// hasThumb reports whether the strip shows id with its thumbnail.
func (s *galleryInfoSection) hasThumb(id string) bool {
	for _, t := range s.tiles {
		if t.bound && t.m.ID == id {
			return t.hasThumb
		}
	}
	return false
}

// shows reports whether the strip shows one of ids.
func (s *galleryInfoSection) shows(ids []string) bool {
	return slices.ContainsFunc(s.ids, func(id string) bool { return slices.Contains(ids, id) })
}

// thumbsIdle reports whether the shared loader has no thumbnail work.
func (s *galleryInfoSection) thumbsIdle() bool {
	return mediaLoaderFor(s.h).Idle() && mediaDownloadsFor(s.h).Settled()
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

// openGalleryMedia opens a media tile's message in the media viewer at
// that item, with the chat's media to step through (WhatsApp; the plan's
// "jump to the message" is the viewer's "Go to message"). Without a
// viewer it jumps to the message.
func openGalleryMedia(h *Host, chatID string, m model.Message) {
	if m.Media == nil || !openMediaViewer(h, lightboxChat(h, chatID), m) {
		jumpToMediaMessage(h, chatID, m.ID)
	}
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
