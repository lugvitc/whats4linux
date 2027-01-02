package gtkui

import (
	"context"
	"errors"
	"io/fs"
	"log"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Image bubbles (MediaContent.tsx type "image"): the picture in its
// reserved box (view.MediaBox), the thumbnail until the file is ready,
// the download state on top and, on hover, the download corner button.

func init() { registerImagePart() }

// registerImagePart registers the image bubble part (init; tests call it
// after isolateExtensions).
func registerImagePart() {
	registerBubblePart(BubblePartSpec{
		ID: "media.album", Slot: SlotContent, Kinds: []model.MessageKind{kindAlbum},
		Caption: CaptionBelow, BubbleClass: "photo", New: newAlbumPart,
	})
	registerBubblePart(BubblePartSpec{
		ID: "media.image", Slot: SlotContent, Kinds: []model.MessageKind{model.KindImage},
		Caption: CaptionBelow, BubbleClass: "photo", New: newImagePart,
	})
}

func newImagePart(h *Host) BubblePart {
	p := newMediaPart(h, model.KindImage, fitCover, false)
	p.pic.SetAlternativeText(i18n.T("Photo"))
	setActivatorLabel(p.act, i18n.T("Photo"))
	p.corner = gtk.NewButton()
	p.corner.SetChild(newIcon(iconMediaDownload, 20, "media-overlay-icon"))
	p.corner.AddCSSClass("media-download-corner")
	p.corner.SetTooltipText(i18n.T("Download image"))
	p.corner.SetFocusOnClick(false) // hover-revealed: a click must not pin it (Tab still reaches it)
	p.corner.SetHAlign(gtk.AlignEnd)
	p.corner.SetVAlign(gtk.AlignStart)
	p.corner.ConnectClicked(func() {
		if p.bound {
			saveMediaToDownloads(p.h, p.chat, p.msg)
		}
	})
	p.root.AddOverlay(p.corner)
	p.root.SetMeasureOverlay(p.corner, false)
	return p
}

// mediaPart is the picture-based part shared by images and stickers.
type mediaPart struct {
	h    *Host
	kind model.MessageKind
	fit  fitMode
	anim bool

	root   *gtk.Overlay
	frame  *gtk.Box // reserves the box; gray until a picture shows
	pic    *gtk.Picture
	ov     *mediaOverlay
	meta   *gtk.Box    // bottom gradient for uncaptioned photos
	corner *gtk.Button // images: hover "download" (save) button
	act    *gtk.Button // keyboard/AT activation (see newMediaActivator)

	// binding
	bound        bool
	gen          uint64 // bumps on every Bind/Unbind: stale callbacks compare it
	chat         model.Chat
	msg          model.Message
	boxW, boxH   int
	sizeBadge    *gtk.Label
	tileDownload bool
	shown        *cachedTexture // what pic shows (nil: placeholder)
	shownFull    bool           // shown is the final picture (not a thumbnail)
	fullDone     bool           // the full picture is shown or failed for good
	thumbDone    bool           // the thumbnail lookup finished (found or not)
	thumbAsked   bool           // MediaThumbnail was asked (a missing ThumbPath file)
	fullKey      textureKey     // key of the full picture shown (valid with shownFull)
	retryLoad    bool           // load when mapped (bound off screen, a load dropped from the full queue, or parked)
	tickets      []func()
	autoStop     func()

	// Sticker hooks: animate a full texture, stop on unbind, replay on
	// click (true: the click was handled).
	onTexture       func(t *cachedTexture)
	onUnbind        func()
	onActivateReady func() bool
}

func newMediaPart(h *Host, kind model.MessageKind, fit fitMode, anim bool) *mediaPart {
	p := &mediaPart{h: h, kind: kind, fit: fit, anim: anim}
	p.frame = newDesignBox()
	p.frame.AddCSSClass("media-placeholder")
	p.pic = gtk.NewPicture()
	p.pic.SetCanShrink(true)
	p.pic.AddCSSClass("media-picture")
	if fit == fitCover {
		p.pic.SetContentFit(gtk.ContentFitCover)
	} else {
		p.pic.SetContentFit(gtk.ContentFitContain)
	}
	p.ov = newMediaOverlay(p.download, p.cancel)

	p.root = gtk.NewOverlay()
	p.root.AddCSSClass("media-frame")
	p.root.SetOverflow(gtk.OverflowHidden)
	p.root.SetHAlign(gtk.AlignStart)
	p.root.SetChild(p.frame)
	p.act = newMediaActivator(p.pic, p.activate)
	for _, w := range []gtk.Widgetter{p.pic, p.act, p.ov.Root()} {
		p.root.AddOverlay(w)
		p.root.SetMeasureOverlay(w, false)
	}

	click := gtk.NewGestureClick()
	click.ConnectReleased(func(n int, _, _ float64) {
		if n == 1 {
			p.activate()
		}
	})
	p.pic.AddController(click)
	pointerCursor(p.pic)
	// Keyboard and AT: the activator button (newMediaActivator).
	p.root.ConnectMap(p.mapped)
	p.root.ConnectUnmap(p.unmapped)
	return p
}

// Root is the part's widget.
func (p *mediaPart) Root() gtk.Widgetter { return p.root }

// An unmeasured gradient keeps metadata legible without changing the crop.
func newMediaMeta(root *gtk.Overlay) *gtk.Box {
	meta := gtk.NewBox(gtk.OrientationHorizontal, 0)
	meta.AddCSSClass("photo-meta")
	meta.SetVAlign(gtk.AlignEnd)
	meta.SetCanTarget(false)
	space := gtk.NewBox(gtk.OrientationHorizontal, 0)
	space.SetHExpand(true)
	space.SetCanTarget(false)
	meta.Append(space)
	root.AddOverlay(meta)
	return meta
}

// Leave clicks to the photo except when the failed tick can retry.
func (p *mediaPart) photoFooter() *gtk.Box {
	if p.meta == nil {
		p.meta = newMediaMeta(p.root)
	}
	p.meta.SetCanTarget(p.msg.Status == model.StatusFailed || p.msg.Status == model.StatusUnconfirmed)
	p.meta.SetVisible(true)
	return p.meta
}

// media is the bound message's media (nil when unbound).
func (p *mediaPart) media() *model.Media {
	if !p.bound {
		return nil
	}
	return p.msg.Media
}

// Bind shows b.Msg; a message without Media falls back to the placeholder
// text (false).
func (p *mediaPart) sameBinding(prev, next BubbleBinding) bool {
	return prev.Host == next.Host &&
		prev.Chat.ID == next.Chat.ID &&
		prev.Msg.ID == next.Msg.ID &&
		prev.Msg.ChatID == next.Msg.ChatID &&
		prev.Msg.Kind == next.Msg.Kind &&
		prev.Msg.Deleted == next.Msg.Deleted &&
		prev.Msg.ViewOnce == next.Msg.ViewOnce &&
		prev.tileW == next.tileW && prev.tileH == next.tileH &&
		prev.Msg.Media != nil && prev.Msg.Media == next.Msg.Media
}

func (p *mediaPart) Bind(b BubbleBinding) bool {
	p.Unbind()
	if p.meta != nil {
		p.meta.SetVisible(false)
	}
	md := b.Msg.Media
	if md == nil {
		return false
	}
	p.bound, p.chat, p.msg = true, b.Chat, b.Msg
	if p.chat.ID == "" {
		p.chat.ID = b.Msg.ChatID
	}
	p.boxW, p.boxH = view.MediaBoxIn(b.mediaW, p.kind, md.GIF, md.Width, md.Height)
	if b.tileW > 0 {
		p.boxW, p.boxH = b.tileW, b.tileH
	}
	p.bindDownload(b.tileW > 0, md.Size)
	// The row keeps its height when pixels arrive. The frame is made for
	// boxW×boxH and gets narrower, at that ratio, in a chat too narrow for it.
	setDesignBox(p.frame, p.boxW, p.boxH, designBoxMinWidth)
	setDesignWidth(p.root, p.boxW)
	p.ov.follow(uploadOf(p.h, p.msg.ID), p.showState)
	p.showState()
	if p.corner != nil {
		p.corner.SetVisible(mediaSaver != nil && md.State != model.MediaExpired && p.ov.job == nil)
	}
	p.act.SetSensitive(md.State != model.MediaExpired) // nothing to activate
	setPointerCursor(p.pic, md.State != model.MediaExpired)
	trackPart(p.h, p, true)
	mediaDownloadsFor(p.h).Hold(p.chat.ID, p.msg.ID)
	if p.root.Mapped() {
		p.load()
		p.mapped()
	} else {
		p.retryLoad = true // loaded when it comes on screen (mapped)
	}
	return true
}

// Unbind cancels every ticket and the auto-download timer and drops the
// picture.
func (p *mediaPart) Unbind() {
	p.gen++
	for _, c := range p.tickets {
		c()
	}
	p.tickets = nil
	p.stopAuto()
	if p.onUnbind != nil {
		p.onUnbind()
	}
	if p.bound {
		trackPart(p.h, p, false)
		mediaDownloadsFor(p.h).Release(p.chat.ID, p.msg.ID)
	}
	p.ov.follow(nil, nil)
	p.bound, p.msg, p.chat = false, model.Message{}, model.Chat{}
	p.show(nil, false)
	p.fullDone, p.thumbDone, p.thumbAsked, p.retryLoad = false, false, false, false
}

func (p *mediaPart) bindDownload(tile bool, size int64) {
	show := p.kind == model.KindImage && size > 0 && p.boxW >= 160
	if p.sizeBadge != nil && (!show || tile != p.tileDownload) {
		p.ov.download.RemoveCSSClass("album-download")
		p.ov.download.RemoveCSSClass("photo-download")
		p.ov.download.SetChild(newIcon(iconMediaDownload, 24, "media-overlay-icon"))
		p.sizeBadge = nil
	}
	p.tileDownload = tile && show
	if !show {
		return
	}
	if p.sizeBadge == nil {
		icon, gap, class := 20, 7, "photo-download"
		if tile {
			icon, gap, class = 16, 3, "album-download"
		}
		badge := gtk.NewBox(gtk.OrientationHorizontal, gap)
		badge.Append(newIcon(iconMediaDownload, icon, "media-overlay-icon"))
		p.sizeBadge = gtk.NewLabel("")
		badge.Append(p.sizeBadge)
		p.ov.download.SetChild(badge)
		p.ov.download.AddCSSClass(class)
	}
	p.sizeBadge.SetText(view.FormatFileSize(size))
}

// Only album downloads sit in the corner. Standalone photos, progress,
// cancel and retry are centred, even after recycling a row.
func (p *mediaPart) showState() {
	p.ov.Set(p.ov.state(p.media()))
	if p.tileDownload && p.ov.ov == view.OverlayDownload {
		p.ov.root.SetHAlign(gtk.AlignStart)
		p.ov.root.SetVAlign(gtk.AlignEnd)
	} else {
		p.ov.root.SetHAlign(gtk.AlignCenter)
		p.ov.root.SetVAlign(gtk.AlignCenter)
	}
}

// request is the loader request for path in the bound box.
func (p *mediaPart) request(path string, full bool) imageRequest {
	scale := max(p.pic.ScaleFactor(), 1)
	if !full {
		// Thumbnails (~96 px previews) decode at their own size, never
		// upscaled; GtkPicture scales them smoothly into the box.
		return imageRequest{ChatID: p.chat.ID, Path: path, W: p.boxW, H: p.boxH, Scale: scale, Fit: fitContain}
	}
	return imageRequest{ChatID: p.chat.ID, Path: path, W: p.boxW, H: p.boxH, Scale: scale, Fit: p.fit, Anim: p.anim}
}

// load shows the best picture available now and requests the rest. A
// ready file is opened only after FetchMedia confirmed (and touched) it,
// unless its texture is cached; without a MediaService the enricher's path
// is opened as it is.
func (p *mediaPart) load() {
	md := p.msg.Media
	l := mediaLoaderFor(p.h)
	if md.State == model.MediaReady && md.LocalPath != "" {
		req := p.request(md.LocalPath, true)
		if t, ok := l.Cached(req); ok {
			p.fullKey = req.key()
			p.show(&t, true)
			p.fullDone, p.thumbDone = true, true
			return
		}
		p.loadThumb(l)
		d := mediaDownloadsFor(p.h)
		if !d.Available() {
			p.fetch(l, p.request(md.LocalPath, true), true)
			return
		}
		gen := p.gen
		p.tickets = append(p.tickets, d.Fetch(p.chat.ID, p.msg.ID, func(got model.Media, err error) {
			if gen != p.gen {
				return
			}
			if err != nil || got.LocalPath == "" {
				if err != nil && !errors.Is(err, context.Canceled) {
					log.Printf("media %s/%s: %v", p.chat.ID, p.msg.ID, err)
				}
				p.fullDone = true // the state event (if any) rebinds
				return
			}
			p.fetch(l, p.request(got.LocalPath, true), true)
		}))
		return
	}
	p.loadThumb(l)
}

// loadThumb shows the thumbnail (cached texture at once, else decoded).
func (p *mediaPart) loadThumb(l *mediaLoader) {
	md := p.msg.Media
	if md.ThumbPath != "" {
		p.fetchThumbPath(l, md.ThumbPath)
		return
	}
	p.askThumb(l)
}

// askThumb asks the backend for the thumbnail (it creates a missing one
// from the embedded preview).
func (p *mediaPart) askThumb(l *mediaLoader) {
	p.thumbAsked = true
	gen := p.gen
	cancel := mediaDownloadsFor(p.h).Thumbnail(p.chat.ID, p.msg.ID, func(path string) {
		if gen != p.gen {
			return
		}
		if path == "" {
			p.thumbDone = true
			return
		}
		p.fetchThumbPath(l, path)
	})
	p.tickets = append(p.tickets, cancel)
}

func (p *mediaPart) fetchThumbPath(l *mediaLoader, path string) {
	req := p.request(path, false)
	if t, ok := l.Cached(req); ok {
		if !p.shownFull {
			p.show(&t, false)
		}
		p.thumbDone = true
		return
	}
	p.fetch(l, req, false)
}

// fetch loads req and shows it unless the binding changed (or a full
// picture already shows).
func (p *mediaPart) fetch(l *mediaLoader, req imageRequest, full bool) {
	gen := p.gen
	cancel := l.Load(req, func(t cachedTexture, err error) {
		if gen != p.gen {
			return // the row was recycled: drop the stale result
		}
		if errors.Is(err, errLoadDropped) {
			p.loadDropped()
			return
		}
		if err != nil {
			if !full && !p.thumbAsked && errors.Is(err, fs.ErrNotExist) {
				p.askThumb(l) // the thumbnail cache was evicted: recreate it
				return
			}
			log.Printf("media %s/%s: %v", p.chat.ID, p.msg.ID, err)
		}
		if full {
			p.fullDone = true
		} else {
			p.thumbDone = true
		}
		if err != nil {
			return
		}
		if full || !p.shownFull {
			if full {
				p.fullKey = req.key()
			}
			p.show(&t, full)
		}
	})
	p.tickets = append(p.tickets, cancel)
}

// show puts t on the picture (nil: the placeholder).
func (p *mediaPart) show(t *cachedTexture, full bool) {
	p.shown, p.shownFull = t, full && t != nil
	if t == nil || t.Tex == nil {
		p.pic.SetPaintable(nil)
		p.frame.RemoveCSSClass("loaded")
		return
	}
	p.pic.SetPaintable(texPaintable(t.Tex))
	p.frame.AddCSSClass("loaded")
	if full && p.onTexture != nil {
		p.onTexture(t)
	}
}

// settled reports that the part shows its final picture for now: the
// file when ready, else the thumbnail lookup finished.
func (p *mediaPart) settled() bool {
	md := p.media()
	if md == nil {
		return true
	}
	if md.State == model.MediaReady && md.LocalPath != "" {
		return p.fullDone
	}
	return p.thumbDone
}

// loadDropped handles a load dropped from the full queue: reload now if
// the part is on screen, else when it is mapped again.
func (p *mediaPart) loadDropped() {
	if p.root.Mapped() {
		p.reload()
		return
	}
	p.retryLoad = true
}

// reload requests the pictures of the bound message again.
func (p *mediaPart) reload() {
	p.retryLoad = false
	for _, c := range p.tickets {
		c()
	}
	p.tickets = nil
	p.gen++
	p.load()
}

// activationKey reports whether keyval (without Ctrl/Alt) activates.
func activationKey(keyval uint, state gdk.ModifierType) bool {
	if state&(gdk.ControlMask|gdk.AltMask) != 0 {
		return false
	}
	switch keyval {
	case gdk.KEY_Return, gdk.KEY_KP_Enter, gdk.KEY_ISO_Enter, gdk.KEY_space, gdk.KEY_KP_Space:
		return true
	}
	return false
}

// mapped arms the auto-download (R-M4-3) of a remote image or sticker and
// reloads a picture whose load was dropped.
func (p *mediaPart) mapped() {
	if p.bound && p.retryLoad {
		p.reload()
	}
	md := p.media()
	if md == nil || md.State != model.MediaRemote || p.autoStop != nil || !mediaAutoDownload {
		return
	}
	p.autoStop = mediaDownloadsFor(p.h).Auto(p.chat.ID, p.msg.ID)
}

// unmapped stops the auto-download and parks the part: GtkListView keeps
// ~200 rows bound but maps only those on screen, and each bound part
// holding its picture kept every scrolled-past photo's pixels (65 MB for
// 200 photos at scale 1). The texture cache keeps the recent ones, so
// scrolling back shows them at once.
func (p *mediaPart) unmapped() {
	p.stopAuto()
	p.park()
}

// park drops the picture and the pending loads of a bound part (loaded
// again when mapped).
func (p *mediaPart) park() {
	if !p.bound {
		return
	}
	p.gen++
	for _, c := range p.tickets {
		c()
	}
	p.tickets = nil
	if p.onUnbind != nil {
		p.onUnbind() // a sticker lets go of its frames (its playback stays in the Host)
	}
	p.show(nil, false)
	p.fullDone, p.thumbDone, p.thumbAsked = false, false, false
	p.retryLoad = true
	noteHeapDrop()
}

func (p *mediaPart) stopAuto() {
	if p.autoStop != nil {
		p.autoStop()
		p.autoStop = nil
	}
}

// download starts (or retries) the download (overlay button).
func (p *mediaPart) download() {
	md := p.media()
	if md == nil {
		return
	}
	d := mediaDownloadsFor(p.h)
	if md.State == model.MediaFailed {
		d.Retry(p.chat.ID, p.msg.ID)
		return
	}
	d.Start(p.chat.ID, p.msg.ID)
}

// cancel cancels the download (spinner / ring click).
func (p *mediaPart) cancel() {
	if p.bound {
		mediaDownloadsFor(p.h).Cancel(p.chat.ID, p.msg.ID)
	}
}

// activate handles a click on the picture: open a ready picture in the
// viewer, start a download otherwise.
func (p *mediaPart) activate() {
	md := p.media()
	if md == nil {
		return
	}
	switch md.State {
	case model.MediaReady:
		if p.onActivateReady != nil && p.onActivateReady() {
			return
		}
		openMediaViewer(p.h, p.chat, p.msg)
	case model.MediaRemote, model.MediaFailed:
		p.download()
	}
}

// mediaAutoDownload enables R-M4-3's auto-download (screenshot harnesses
// that need the Remote state switch it off).
var mediaAutoDownload = true

// mediaParts tracks the bound parts of a session (screenshot readiness).
type mediaParts map[*mediaPart]struct{}

func trackPart(h *Host, p *mediaPart, bound bool) {
	parts := hostExt(h, "m4.media.parts", func() mediaParts { return mediaParts{} })
	if bound {
		parts[p] = struct{}{}
	} else {
		delete(parts, p)
	}
}

// visiblePartsSettled reports whether every mapped bound part shows its
// final picture.
func visiblePartsSettled(h *Host) bool {
	for p := range hostExt(h, "m4.media.parts", func() mediaParts { return mediaParts{} }) {
		if p.root.Mapped() && !p.settled() {
			return false
		}
	}
	return true
}
