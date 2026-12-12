package gtkui

import (
	"context"
	"errors"
	"image"
	"log"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"
	xdraw "golang.org/x/image/draw"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// Gallery tiles and rows: square media tiles (thumbnail, kind icon, play
// glyph + duration, GIF badge), link rows and document rows.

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
	// galleryThumbScale decodes thumbnails at 2× for HiDPI screens.
	galleryThumbScale = 2
)

// galleryDecodeThumb decodes an image file into a centre-cropped square
// of at most side×side pixels. It is the local stand-in for M4 Task 2's
// decoder and texture cache (mediadecode.go / mediacache.go), which can
// replace it here without touching the gallery. Worker goroutines only.
var galleryDecodeThumb = func(path string, side int) (*image.RGBA, error) {
	img, err := decodeAvatar(path) // regular file, ≤ 8 MiB, ≤ 4096 px, square crop
	if err != nil {
		return nil, err
	}
	if side > 0 && img.Bounds().Dx() > side {
		dst := image.NewRGBA(image.Rect(0, 0, side, side))
		xdraw.ApproxBiLinear.Scale(dst, dst.Bounds(), img, img.Bounds(), xdraw.Src, nil)
		img = dst
	}
	return img, nil
}

// errNoThumb: the message has no thumbnail (the tile keeps its icon).
var errNoThumb = errors.New("no thumbnail")

// loadGalleryThumb returns the decoded thumbnail of m: Media.ThumbPath
// (or the link preview's), else MediaService.MediaThumbnail. Worker
// goroutines only.
func loadGalleryThumb(ctx context.Context, ms model.MediaService, chatID string, m model.Message, side int) (*image.RGBA, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	path := ""
	switch {
	case m.Media != nil:
		path = m.Media.ThumbPath
	case m.LinkPreview != nil:
		path = m.LinkPreview.ThumbPath
	}
	if path != "" {
		img, err := galleryDecodeThumb(path, side)
		if err == nil {
			return img, nil
		}
		log.Printf("gallery thumbnail %s: %v", m.ID, err)
	}
	if ms == nil || m.Media == nil {
		return nil, errNoThumb
	}
	p, err := ms.MediaThumbnail(ctx, chatID, m.ID)
	if err != nil {
		return nil, err
	}
	if p == "" || p == path {
		return nil, errNoThumb
	}
	return galleryDecodeThumb(p, side)
}

// queueThumb schedules the thumbnail of m on q; set runs on the main
// thread with the decoded image.
func queueThumb(q *thumbQueue, ms model.MediaService, chatID string, m model.Message, side int, set func(*image.RGBA)) {
	q.add(thumbJob{
		work: func(ctx context.Context) any {
			img, err := loadGalleryThumb(ctx, ms, chatID, m, side*galleryThumbScale)
			if err != nil {
				if !errors.Is(err, errNoThumb) && ctx.Err() == nil {
					log.Printf("gallery thumbnail %s: %v", m.ID, err)
				}
				return nil
			}
			return img
		},
		apply: func(v any) {
			if img, ok := v.(*image.RGBA); ok && img != nil {
				set(img)
			}
		},
	})
}

// galleryTile is a square media tile (a flat button).
type galleryTile struct {
	m        model.Message
	root     *gtk.Button
	pic      *gtk.Picture
	icon     *gtk.DrawingArea
	hasThumb bool
}

func newGalleryTile(m model.Message, side int, activate func()) *galleryTile {
	t := &galleryTile{m: m}
	t.pic = gtk.NewPicture()
	t.pic.SetContentFit(gtk.ContentFitCover)
	t.pic.SetCanShrink(true)
	t.pic.SetSizeRequest(side, side)

	ov := gtk.NewOverlay()
	ov.SetChild(t.pic)
	icon := iconGalleryImage
	if m.Kind == model.KindVideo {
		icon = iconGalleryVideo
	}
	t.icon = newIcon(icon, 32, "gallery-tile-icon")
	ov.AddOverlay(t.icon)
	if m.Kind == model.KindVideo {
		if b := galleryVideoBadge(m.Media); b != nil {
			ov.AddOverlay(b)
		}
	}

	t.root = gtk.NewButton()
	t.root.AddCSSClass("gallery-tile")
	t.root.SetOverflow(gtk.OverflowHidden)
	t.root.SetChild(ov)
	t.root.SetTooltipText(galleryTileTooltip(m))
	t.root.ConnectClicked(activate)
	return t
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

// galleryVideoBadge is the corner badge of a video tile: "GIF", or a
// play glyph with the duration when known.
func galleryVideoBadge(md *model.Media) gtk.Widgetter {
	box := gtk.NewBox(gtk.OrientationHorizontal, 2)
	box.AddCSSClass("gallery-badge")
	box.SetHAlign(gtk.AlignStart)
	box.SetVAlign(gtk.AlignEnd)
	box.SetCanTarget(false)
	if md != nil && md.GIF {
		box.Append(gtk.NewLabel(i18n.T("GIF")))
		return box
	}
	box.Append(newIcon(iconGalleryPlay, 14, "gallery-badge-icon"))
	if md != nil {
		if d := galleryDuration(md.Duration); d != "" {
			box.Append(gtk.NewLabel(d))
		}
	}
	return box
}

// setThumb shows img (main thread).
func (t *galleryTile) setThumb(img *image.RGBA) {
	t.pic.SetPaintable(rgbaTexture(img))
	t.icon.SetVisible(false)
	t.hasThumb = true
}

// galleryRow is a link or document row (a flat button).
type galleryRow struct {
	m         model.Message
	root      *gtk.Button
	thumb     *gtk.Picture     // link preview thumbnail (links only)
	thumbIcon *gtk.DrawingArea // the link icon shown until then
	title     *gtk.Label
	sub       *gtk.Label
	hasThumb  bool
}

func newGalleryRowShell(m model.Message, lead gtk.Widgetter, title, sub, body string, activate func()) *galleryRow {
	r := &galleryRow{m: m}
	r.title = gtk.NewLabel(validText(title))
	r.title.AddCSSClass("gallery-row-title")
	r.title.SetXAlign(0)
	r.title.SetEllipsize(pango.EllipsizeEnd)
	r.sub = gtk.NewLabel(validText(sub))
	r.sub.AddCSSClass("gallery-row-subtitle")
	r.sub.SetXAlign(0)
	r.sub.SetEllipsize(pango.EllipsizeEnd)
	r.sub.SetVisible(sub != "")
	text := gtk.NewBox(gtk.OrientationVertical, 2)
	text.SetHExpand(true)
	text.SetVAlign(gtk.AlignCenter)
	text.Append(r.title)
	text.Append(r.sub)
	if body != "" {
		b := gtk.NewLabel(validText(body))
		b.AddCSSClass("gallery-row-body")
		b.SetXAlign(0)
		b.SetWrap(true)
		b.SetWrapMode(pango.WrapWordChar)
		b.SetLines(2)
		b.SetEllipsize(pango.EllipsizeEnd)
		text.Append(b)
	}
	box := gtk.NewBox(gtk.OrientationHorizontal, 12)
	box.Append(lead)
	box.Append(text)
	r.root = gtk.NewButton()
	r.root.AddCSSClass("gallery-row")
	r.root.SetChild(box)
	r.root.ConnectClicked(activate)
	return r
}

// newGalleryLinkRow: preview thumbnail (or a link icon), title, host and
// the message text.
func newGalleryLinkRow(m model.Message, link, host string, activate func()) *galleryRow {
	lead := gtk.NewOverlay()
	lead.AddCSSClass("gallery-row-lead")
	lead.SetOverflow(gtk.OverflowHidden)
	pic := gtk.NewPicture()
	pic.SetContentFit(gtk.ContentFitCover)
	pic.SetCanShrink(true)
	pic.SetSizeRequest(galleryRowThumb, galleryRowThumb)
	lead.SetChild(pic)
	icon := newIcon(iconGalleryLink, 24, "gallery-row-icon")
	lead.AddOverlay(icon)
	lead.SetVAlign(gtk.AlignStart)
	body := ""
	if t := validText(m.Text); t != link {
		body = t
	}
	r := newGalleryRowShell(m, lead, galleryLinkTitle(m, link), host, body, activate)
	r.thumb, r.thumbIcon = pic, icon
	r.root.SetTooltipText(link)
	return r
}

// setThumb shows a link preview thumbnail (main thread).
func (r *galleryRow) setThumb(img *image.RGBA) {
	if r.thumb == nil {
		return
	}
	r.thumb.SetPaintable(rgbaTexture(img))
	r.thumbIcon.SetVisible(false)
	r.hasThumb = true
}

// newGalleryDocRow: extension badge, file name, "PDF · 1.2 MB · date".
func newGalleryDocRow(m model.Message, activate func()) *galleryRow {
	lead := gtk.NewBox(gtk.OrientationVertical, 0)
	lead.AddCSSClass("gallery-doc-badge")
	lead.SetVAlign(gtk.AlignCenter)
	lead.Append(newIcon(iconGalleryDoc, 24, "gallery-row-icon"))
	name := galleryDocName(m)
	if ext := galleryDocExt(name); ext != "" {
		l := gtk.NewLabel(ext)
		l.AddCSSClass("gallery-doc-ext")
		lead.Append(l)
	}
	r := newGalleryRowShell(m, lead, name, galleryDocSubtitle(m), "", activate)
	r.root.SetTooltipText(name)
	return r
}
