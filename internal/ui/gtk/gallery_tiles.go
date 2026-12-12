package gtkui

import (
	"errors"
	"io/fs"
	"log"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// Gallery tiles and rows: square media tiles (thumbnail, kind icon, play
// glyph + duration, GIF badge), link rows and document rows. Every widget
// is reusable: bind shows a message, unbind cancels its thumbnail and
// clears the picture (list recycling).

// Icons (Material Symbols, 24 px viewBox).
var (
	iconGalleryPlay     = iconDef{24, "M8 5v14l11-7z"}
	iconGalleryImage    = iconDef{24, "M21 19V5c0-1.1-.9-2-2-2H5c-1.1 0-2 .9-2 2v14c0 1.1.9 2 2 2h14c1.1 0 2-.9 2-2zM8.5 13.5l2.5 3.01L14.5 12l4.5 6H5l3.5-4.5z"}
	iconGalleryVideo    = iconDef{24, "M17 10.5V7c0-.55-.45-1-1-1H4c-.55 0-1 .45-1 1v10c0 .55.45 1 1 1h12c.55 0 1-.45 1-1v-3.5l4 4v-11l-4 4z"}
	iconGalleryLink     = iconDef{24, "M3.9 12c0-1.71 1.39-3.1 3.1-3.1h4V7H7c-2.76 0-5 2.24-5 5s2.24 5 5 5h4v-1.9H7c-1.71 0-3.1-1.39-3.1-3.1zM8 13h8v-2H8v2zm9-6h-4v1.9h4c1.71 0 3.1 1.39 3.1 3.1s-1.39 3.1-3.1 3.1h-4V17h4c2.76 0 5-2.24 5-5s-2.24-5-5-5z"}
	iconGalleryDoc      = iconDef{24, "M14 2H6c-1.1 0-1.99.9-1.99 2L4 20c0 1.1.89 2 1.99 2H18c1.1 0 2-.9 2-2V8l-6-6zm2 16H8v-2h8v2zm0-4H8v-2h8v2zm-3-5V3.5L18.5 9H13z"}
	iconGalleryChevronR = iconDef{24, "M10 6L8.59 7.41 13.17 12l-4.58 4.59L10 18l6-6z"}
)

const (
	// galleryTileSide is a media tile (3 per row in the 400 px panel).
	galleryTileSide = 116
	// galleryRowThumb is the thumbnail of a link row.
	galleryRowThumb = 48
)

// galleryThumb shows the thumbnail of m through the shared media loader
// (M4): Media.ThumbPath or the link preview's, else the backend's
// MediaThumbnail when the file is missing or unknown. set runs on the
// main thread (at once on a cache hit). cancel (idempotent) stops it.
func galleryThumb(h *Host, chatID string, m model.Message, side int, set func(gdk.Texturer)) (cancel func()) {
	return startGalleryThumb(h, chatID, m, side, set, nil)
}

// startGalleryThumb is galleryThumb; dropped (optional) runs when the
// loader dropped the request from its full queue (re-request it when the
// widget is mapped again).
func startGalleryThumb(h *Host, chatID string, m model.Message, side int, set func(gdk.Texturer), dropped func()) (cancel func()) {
	j := &galleryThumbJob{h: h, chatID: chatID, m: m, side: side, set: set, dropped: dropped}
	if p := galleryThumbPath(m); p != "" {
		j.load(p)
	} else if m.Media != nil {
		j.ask()
	}
	return j.stop
}

type galleryThumbJob struct {
	h       *Host
	chatID  string
	m       model.Message
	side    int
	set     func(gdk.Texturer)
	dropped func()
	cancels []func()
	stopped bool
	asked   bool // MediaThumbnail was asked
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
}

func (j *galleryThumbJob) load(path string) {
	l := mediaLoaderFor(j.h)
	req := imageRequest{Path: path, W: j.side, H: j.side, Scale: 1, Fit: fitCover}
	if t, ok := l.Cached(req); ok {
		j.set(t.Tex)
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
		case err != nil && !j.asked && j.m.Media != nil && errors.Is(err, fs.ErrNotExist):
			j.ask() // the thumbnail cache was evicted: recreate it
		case err != nil:
			log.Printf("gallery thumbnail %s: %v", j.m.ID, err)
		default:
			j.set(t.Tex)
		}
	}))
}

func (j *galleryThumbJob) ask() {
	j.asked = true
	j.cancels = append(j.cancels, mediaDownloadsFor(j.h).Thumbnail(j.chatID, j.m.ID, func(p string) {
		if !j.stopped && p != "" {
			j.load(p)
		}
	}))
}

// galleryTileTooltip describes a tile (caption, else its kind).
func galleryTileTooltip(m model.Message) string {
	if m.Text != "" {
		return validText(m.Text)
	}
	if m.Kind == model.KindVideo {
		if m.Media != nil && m.Media.GIF {
			return i18n.T("GIF")
		}
		return i18n.T("Video")
	}
	return i18n.T("Photo")
}

// galleryTile is a reusable square media tile (a flat button).
type galleryTile struct {
	h        *Host
	chatID   string
	m        model.Message
	bound    bool
	root     *gtk.Button
	pic      *gtk.Picture
	image    *gtk.DrawingArea // kind icons until the thumbnail shows
	video    *gtk.DrawingArea
	badge    *gtk.Box
	play     *gtk.DrawingArea
	badgeTxt *gtk.Label
	hasThumb bool
	cancel   func()
	retry    bool // the load was dropped: reload when mapped
	activate func(m model.Message)
}

func newGalleryTile(side int, activate func(m model.Message)) *galleryTile {
	t := &galleryTile{activate: activate}
	t.pic = gtk.NewPicture()
	t.pic.SetContentFit(gtk.ContentFitCover)
	t.pic.SetCanShrink(true)
	t.pic.SetSizeRequest(side, side)

	ov := gtk.NewOverlay()
	ov.SetChild(t.pic)
	t.image = newIcon(iconGalleryImage, 32, "gallery-tile-icon")
	t.video = newIcon(iconGalleryVideo, 32, "gallery-tile-icon")
	ov.AddOverlay(t.image)
	ov.AddOverlay(t.video)
	t.badge = gtk.NewBox(gtk.OrientationHorizontal, 2)
	t.badge.AddCSSClass("gallery-badge")
	t.badge.SetHAlign(gtk.AlignStart)
	t.badge.SetVAlign(gtk.AlignEnd)
	t.badge.SetCanTarget(false)
	t.play = newIcon(iconGalleryPlay, 14, "gallery-badge-icon")
	t.badgeTxt = gtk.NewLabel("")
	t.badge.Append(t.play)
	t.badge.Append(t.badgeTxt)
	ov.AddOverlay(t.badge)

	t.root = gtk.NewButton()
	t.root.AddCSSClass("gallery-tile")
	t.root.SetOverflow(gtk.OverflowHidden)
	t.root.SetChild(ov)
	t.root.ConnectClicked(func() {
		if t.bound && t.activate != nil {
			t.activate(t.m)
		}
	})
	t.root.ConnectMap(func() {
		if t.retry && t.bound {
			t.load()
		}
	})
	t.clear()
	return t
}

// bind shows m (a different message, or a changed one, reloads).
func (t *galleryTile) bind(h *Host, chatID string, m model.Message) {
	if t.bound && t.m.ID == m.ID && t.chatID == chatID && galleryThumbPath(t.m) == galleryThumbPath(m) && t.hasThumb {
		t.m = m
		return
	}
	t.unbind()
	t.h, t.chatID, t.m, t.bound = h, chatID, m, true
	t.root.SetVisible(true)
	t.root.SetTooltipText(galleryTileTooltip(m))
	video := m.Kind == model.KindVideo
	t.image.SetVisible(!video)
	t.video.SetVisible(video)
	gif := video && m.Media != nil && m.Media.GIF
	switch {
	case gif:
		t.badgeTxt.SetText(i18n.T("GIF"))
	case video:
		t.badgeTxt.SetText(galleryDuration(m.Media))
	}
	t.badgeTxt.SetVisible(t.badgeTxt.Text() != "")
	t.play.SetVisible(video && !gif)
	t.badge.SetVisible(video)
	t.load()
}

func (t *galleryTile) load() {
	t.retry = false
	if t.cancel != nil {
		t.cancel()
	}
	t.cancel = startGalleryThumb(t.h, t.chatID, t.m, galleryTileSide, t.setThumb, func() {
		if t.root.Mapped() {
			t.load()
			return
		}
		t.retry = true
	})
}

// setThumb shows tex (main thread).
func (t *galleryTile) setThumb(tex gdk.Texturer) {
	if tex == nil {
		return
	}
	t.pic.SetPaintable(texPaintable(tex))
	t.image.SetVisible(false)
	t.video.SetVisible(false)
	t.hasThumb = true
}

// unbind cancels the thumbnail and clears the tile.
func (t *galleryTile) unbind() {
	if t.cancel != nil {
		t.cancel()
		t.cancel = nil
	}
	t.bound, t.retry = false, false
	t.m = model.Message{}
	t.clear()
}

func (t *galleryTile) clear() {
	t.pic.SetPaintable(nil)
	t.hasThumb = false
	t.image.SetVisible(true)
	t.video.SetVisible(false)
	t.badge.SetVisible(false)
}

// galleryRow is a reusable link or document row (a flat button).
type galleryRow struct {
	h        *Host
	chatID   string
	kind     model.GalleryKind
	m        model.Message
	link     string
	bound    bool
	root     *gtk.Button
	thumb    *gtk.Picture // link preview thumbnail
	linkIcon *gtk.DrawingArea
	lead     *gtk.Overlay
	docLead  *gtk.Box
	ext      *gtk.Label
	title    *gtk.Label
	sub      *gtk.Label
	body     *gtk.Label
	spinner  *gtk.Spinner // a document download in flight
	hasThumb bool
	cancel   func()
	activate func(r *galleryRow)
}

func newGalleryRow(kind model.GalleryKind, activate func(r *galleryRow)) *galleryRow {
	r := &galleryRow{kind: kind, activate: activate}
	r.title = gtk.NewLabel("")
	r.title.AddCSSClass("gallery-row-title")
	r.title.SetXAlign(0)
	r.title.SetEllipsize(pango.EllipsizeEnd)
	r.sub = gtk.NewLabel("")
	r.sub.AddCSSClass("gallery-row-subtitle")
	r.sub.SetXAlign(0)
	r.sub.SetEllipsize(pango.EllipsizeEnd)
	r.body = gtk.NewLabel("")
	r.body.AddCSSClass("gallery-row-body")
	r.body.SetXAlign(0)
	r.body.SetWrap(true)
	r.body.SetWrapMode(pango.WrapWordChar)
	r.body.SetLines(2)
	r.body.SetEllipsize(pango.EllipsizeEnd)
	text := gtk.NewBox(gtk.OrientationVertical, 2)
	text.SetHExpand(true)
	text.SetVAlign(gtk.AlignCenter)
	text.Append(r.title)
	text.Append(r.sub)
	text.Append(r.body)

	box := gtk.NewBox(gtk.OrientationHorizontal, 12)
	if kind == model.GalleryLinks {
		r.lead = gtk.NewOverlay()
		r.lead.AddCSSClass("gallery-row-lead")
		r.lead.SetOverflow(gtk.OverflowHidden)
		r.lead.SetVAlign(gtk.AlignStart)
		r.thumb = gtk.NewPicture()
		r.thumb.SetContentFit(gtk.ContentFitCover)
		r.thumb.SetCanShrink(true)
		r.thumb.SetSizeRequest(galleryRowThumb, galleryRowThumb)
		r.lead.SetChild(r.thumb)
		r.linkIcon = newIcon(iconGalleryLink, 24, "gallery-row-icon")
		r.lead.AddOverlay(r.linkIcon)
		box.Append(r.lead)
	} else {
		r.docLead = gtk.NewBox(gtk.OrientationVertical, 0)
		r.docLead.AddCSSClass("gallery-doc-badge")
		r.docLead.SetVAlign(gtk.AlignCenter)
		r.docLead.Append(newIcon(iconGalleryDoc, 24, "gallery-row-icon"))
		r.ext = gtk.NewLabel("")
		r.ext.AddCSSClass("gallery-doc-ext")
		r.docLead.Append(r.ext)
		box.Append(r.docLead)
	}
	box.Append(text)
	r.spinner = gtk.NewSpinner()
	r.spinner.SetVisible(false)
	r.spinner.SetVAlign(gtk.AlignCenter)
	box.Append(r.spinner)

	r.root = gtk.NewButton()
	r.root.AddCSSClass("gallery-row")
	r.root.SetChild(box)
	r.root.ConnectClicked(func() {
		if r.bound && r.activate != nil {
			r.activate(r)
		}
	})
	return r
}

// bind shows m; false (row hidden) when a link row has no openable link.
func (r *galleryRow) bind(h *Host, chatID string, m model.Message) bool {
	r.unbind()
	r.h, r.chatID, r.m = h, chatID, m
	if r.kind == model.GalleryLinks {
		link, host, ok := galleryLink(m)
		if !ok {
			r.root.SetVisible(false)
			return false
		}
		r.link = link
		r.setTexts(galleryLinkTitle(m, link), host, galleryLinkBody(m, link))
		setTooltip(r.root, safeLinkText(link))
		if m.LinkPreview != nil && m.LinkPreview.ThumbPath != "" {
			r.cancel = galleryThumb(h, chatID, m, galleryRowThumb, r.setThumb)
		}
	} else {
		name := galleryDocName(m)
		ext := galleryDocExt(name)
		r.ext.SetText(ext)
		r.ext.SetVisible(ext != "")
		r.setTexts(name, galleryDocSubtitle(m), "")
		r.root.SetTooltipText(name)
	}
	r.bound = true
	r.root.SetVisible(true)
	return true
}

func (r *galleryRow) setTexts(title, sub, body string) {
	r.title.SetText(validText(title))
	r.sub.SetText(validText(sub))
	r.sub.SetVisible(sub != "")
	r.body.SetText(body)
	r.body.SetVisible(body != "")
}

// setThumb shows a link preview thumbnail (main thread).
func (r *galleryRow) setThumb(tex gdk.Texturer) {
	if tex == nil || r.thumb == nil {
		return
	}
	r.thumb.SetPaintable(texPaintable(tex))
	r.linkIcon.SetVisible(false)
	r.hasThumb = true
}

// setBusy shows a document download in flight (text: progress, or "").
func (r *galleryRow) setBusy(busy bool, text string) {
	r.spinner.SetVisible(busy)
	if busy {
		r.spinner.Start()
		if text != "" {
			r.sub.SetText(text)
			r.sub.SetVisible(true)
		}
	} else {
		r.spinner.Stop()
		if r.bound && r.kind == model.GalleryDocs {
			r.sub.SetText(galleryDocSubtitle(r.m))
		}
	}
}

// unbind cancels the thumbnail and clears the row.
func (r *galleryRow) unbind() {
	if r.cancel != nil {
		r.cancel()
		r.cancel = nil
	}
	r.bound, r.link, r.hasThumb = false, "", false
	r.m = model.Message{}
	if r.thumb != nil {
		r.thumb.SetPaintable(nil)
		r.linkIcon.SetVisible(true)
	}
	r.spinner.Stop()
	r.spinner.SetVisible(false)
}
