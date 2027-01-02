package gtkui

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"math"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// The lightbox stage: loading the shown item (thumbnail at once, then
// the full picture), the zoom/pan layout and its gestures, and videos.
//
// Layout: GtkScrolledWindow (no scrollbars, its size never depends on
// the picture) → GtkFixed → GtkPicture sized to the fitted size × zoom
// and centred while smaller than the viewport. The adjustments are output
// only: they are set from zoomState (wheel and drag pan through Pan), so
// GTK clamping them during a resize never corrupts the zoom.

// lightboxDefaultViewport is assumed before the lightbox is allocated.
const lightboxDefaultW, lightboxDefaultH = 1280, 800

// wheelPanStep is how far one wheel notch pans a zoomed picture.
const wheelPanStep = 60

// scrollUnitPx converts touchpad (surface) scroll deltas to zoom notches.
const scrollUnitPx = 50

// --- loading -----------------------------------------------------------

// load shows the thumbnail and requests the full picture (or prepares
// the video).
func (lb *lightbox) load() {
	md := lb.msg.Media
	lb.loadThumb()
	switch {
	case md == nil:
		lb.fullDone = true
		lb.setStatus(i18n.T("Media unavailable"), false)
	case lb.msg.Kind == model.KindVideo:
		lb.loadVideo()
	case md.State == model.MediaExpired:
		lb.fullDone = true
		lb.setStatus(i18n.T("Media expired"), false)
	default:
		lb.withFile(lb.decodeFull, nil)
	}
}

// reload starts the shown item over (Retry).
func (lb *lightbox) reload() {
	if !lb.closed {
		lb.show(lb.msg)
	}
}

// loadThumb shows the chat's thumbnail (usually already in the shared
// texture cache: the bubble decoded it for the same box).
func (lb *lightbox) loadThumb() {
	md := lb.msg.Media
	switch {
	case md == nil:
		lb.thumbDone = true
	case md.ThumbPath != "":
		lb.fetchThumb(md.ThumbPath, false)
	default:
		lb.askThumb()
	}
}

// askThumb asks the backend for the thumbnail (it recreates a missing
// one from the embedded preview).
func (lb *lightbox) askThumb() {
	gen := lb.gen
	lb.tickets = append(lb.tickets, mediaDownloadsFor(lb.h).Thumbnail(lb.chat.ID, lb.msg.ID, func(path string) {
		if gen != lb.gen {
			return
		}
		if path == "" {
			lb.thumbDone = true
			return
		}
		lb.fetchThumb(path, true)
	}))
}

func (lb *lightbox) fetchThumb(path string, asked bool) {
	md := lb.msg.Media
	bw, bh := view.MediaBox(lb.msg.Kind, md.GIF, md.Width, md.Height)
	req := imageRequest{ChatID: lb.chat.ID, Path: path, W: bw, H: bh, Scale: lb.scale(), Fit: fitContain}
	gen := lb.gen
	lb.tickets = append(lb.tickets, mediaLoaderFor(lb.h).Load(req, func(t cachedTexture, err error) {
		if gen != lb.gen {
			return
		}
		switch {
		case errors.Is(err, errLoadDropped):
			lb.fetchThumb(path, asked)
			return
		case err != nil && !asked && errors.Is(err, fs.ErrNotExist):
			lb.askThumb() // the thumbnail cache was evicted: recreate it
			return
		}
		lb.thumbDone = true
		if err == nil && !lb.full {
			lb.setThumbnail(&t)
		}
	}))
}

// withFile runs f with the shown item's downloaded file. With a media
// service it goes through FetchMedia first (it downloads a remote file,
// re-downloads an evicted one and keeps a used one from eviction);
// progress shows meanwhile. Without one only a ready LocalPath is used
// (for display: launchMediaFile refuses to launch it).
// idle (optional) runs when it ends without a file and without a status
// to show: no media service, or the download was cancelled.
func (lb *lightbox) withFile(f func(path string), idle func()) {
	md := lb.msg.Media
	d := mediaDownloadsFor(lb.h)
	if !d.Available() {
		if md.State == model.MediaReady && md.LocalPath != "" {
			f(md.LocalPath)
		} else {
			lb.fullDone = true
			callIf(idle)
		}
		return
	}
	if md.State != model.MediaReady {
		lb.fetching = true
		lb.startedDL = lb.startedDL || !d.Downloading(lb.chat.ID, lb.msg.ID)
		lb.setBusy(true, md.Progress)
	}
	gen := lb.gen
	lb.tickets = append(lb.tickets, d.Fetch(lb.chat.ID, lb.msg.ID, func(got model.Media, err error) {
		if gen != lb.gen {
			return
		}
		lb.fetching = false
		lb.startedDL = false
		lb.setBusy(false, 0)
		switch {
		case err == nil && got.LocalPath != "":
			n := got
			lb.msg.Media = &n
			lb.nav.Update(lb.msg)
			f(got.LocalPath)
		case errors.Is(err, model.ErrExpired):
			lb.fullDone = true
			lb.setStatus(i18n.T("Media expired"), false)
		case errors.Is(err, context.Canceled):
			lb.fullDone = true
			if idle != nil {
				idle()
			} else {
				lb.setStatus(i18n.T("Download cancelled"), true)
			}
		default:
			if err != nil {
				log.Printf("lightbox %s/%s: %v", lb.chat.ID, lb.msg.ID, err)
			}
			lb.fullDone = true
			lb.setStatus(i18n.T("Couldn't download media"), true)
		}
	}))
}

// decodeFull decodes the full picture off the main thread (shared
// decode budget) into a texture only the lightbox holds.
func (lb *lightbox) decodeFull(path string) {
	if lb.loader == nil {
		return
	}
	vw, vh := lb.viewport()
	bw, bh := lightboxDecodeBox(vw, vh, lb.scale(), lb.z.Scale)
	req := imageRequest{Path: path, W: bw, H: bh, Scale: 1, Fit: fitContain}
	if lb.tex == nil {
		lb.setBusy(true, 0)
	}
	lb.fullPath, lb.fullBox = path, [2]int{bw, bh}
	gen := lb.gen
	lb.tickets = append(lb.tickets, lb.loader.Load(req, func(t cachedTexture, err error) {
		if gen != lb.gen {
			return
		}
		if errors.Is(err, errLoadDropped) {
			lb.decodeFull(path)
			return
		}
		lb.fullDone = true
		lb.setBusy(false, 0)
		if err != nil {
			log.Printf("lightbox %s/%s: %v", lb.chat.ID, lb.msg.ID, err)
			if lb.tex == nil {
				lb.setStatus(i18n.T("Couldn't open this picture"), false)
			}
			return
		}
		// installPicture has already replaced the paintable. Keep only
		// metadata here, so a close can release its pixels without GC.
		if t.W == 0 {
			lb.setStatus(i18n.T("Couldn't open this picture"), false)
			return
		}
		lb.tex, lb.full = &t, true
		lb.layout()
	}))
}

// redecodeGrowth is how much larger the decode box must get (a larger
// window, a higher scale factor or zooming in) before the full picture is
// decoded again: 25 % on a side the last decode filled.
const redecodeGrowth = 1.25

// redecodeShrink is how much larger than needed the shown full picture
// must be (on a side) before it is decoded again at the shown size: after
// zooming out from 2× or more.
const redecodeShrink = 2

// Re-decodes wait for the view to rest: a zoom moves in 25 % steps (keys,
// wheel notches, pinch), so decoding at each step decoded the same
// picture several times. Shrinking waits longer (zooming out and back in
// keeps the large picture).
const (
	redecodeGrowDelay   = 250 * time.Millisecond
	redecodeShrinkDelay = 1500 * time.Millisecond
)

// maybeRedecode schedules a new decode of the shown full picture when the
// viewport or the zoom grew enough that the last decode, limited by its
// box, is now too small, or shrank enough that it is far larger than
// shown. Bounded: the box never exceeds maxLightboxDecode, the current
// picture stays shown meanwhile, and only one decode runs at a time.
func (lb *lightbox) maybeRedecode(vw, vh int) {
	switch lb.redecodeWanted(vw, vh) {
	case redecodeGrow:
		lb.scheduleRedecode(redecodeGrowDelay)
	case redecodeShrinks:
		lb.scheduleRedecode(redecodeShrinkDelay)
	default:
		lb.cancelRedecode()
	}
}

type redecodeKind int

const (
	redecodeNone redecodeKind = iota
	redecodeGrow
	redecodeShrinks
)

// redecodeWanted reports whether the shown full picture should be decoded
// again for a vw×vh viewport at the current zoom.
func (lb *lightbox) redecodeWanted(vw, vh int) redecodeKind {
	t := lb.tex
	if !lb.full || !lb.fullDone || lb.fullPath == "" || t == nil || lb.loader == nil {
		return redecodeNone
	}
	bw, bh := lightboxDecodeBox(vw, vh, lb.scale(), lb.z.Scale)
	old := lb.fullBox
	limitedW, limitedH := t.W >= old[0], t.H >= old[1] // fitContain filled that side
	grewW := float64(bw) >= float64(old[0])*redecodeGrowth
	grewH := float64(bh) >= float64(old[1])*redecodeGrowth
	switch {
	case (limitedW && grewW) || (limitedH && grewH):
		return redecodeGrow
	case t.W >= bw*redecodeShrink || t.H >= bh*redecodeShrink:
		return redecodeShrinks
	}
	return redecodeNone
}

// scheduleRedecode (re)starts the re-decode timer: the last call wins.
func (lb *lightbox) scheduleRedecode(d time.Duration) {
	lb.cancelRedecode()
	lb.redecode = coreglib.TimeoutAdd(uint(d/time.Millisecond), func() bool {
		lb.redecode = 0
		if lb.closed || lb.redecodeWanted(lb.vw, lb.vh) == redecodeNone {
			return false
		}
		lb.fullDone = false
		lb.decodeFull(lb.fullPath)
		return false
	})
}

// cancelRedecode stops a pending re-decode.
func (lb *lightbox) cancelRedecode() {
	if lb.redecode != 0 {
		coreglib.SourceRemove(lb.redecode)
		lb.redecode = 0
	}
}

// setThumbnail shows a shared texture, or detaches the picture on reset.
func (lb *lightbox) setThumbnail(t *cachedTexture) {
	dropped := lb.full
	if t == nil || t.Tex == nil {
		lb.tex, lb.full = nil, false
		lb.pic.SetPaintable(nil)
	} else {
		lb.tex, lb.full = t, false
		lb.pic.SetPaintable(texPaintable(t.Tex))
	}
	if dropped {
		noteHeapDrop()
	}
	lb.layout()
}

// setBusy shows the spinner (it spins only while shown) and the download
// percentage when known (1–99).
func (lb *lightbox) setBusy(on bool, progress int) {
	lb.busy.SetVisible(on)
	switch {
	case on && lb.fetching && progress > 0:
		lb.transfer.Set(view.OverlayProgress, min(progress, 99))
	case on && lb.fetching:
		lb.transfer.Set(view.OverlaySpinner, 0)
	default:
		lb.transfer.Set(view.OverlayNone, 0)
	}
	lb.spinner.SetVisible(!lb.fetching)
	lb.spinner.SetSpinning(on && !lb.fetching)
	text := ""
	if on && progress > 0 && progress < 100 {
		text = fmt.Sprintf("%d %%", progress)
	}
	lb.progress.SetText(text)
	lb.progress.SetVisible(text != "")
}

// setStatus shows a message over the picture, with Retry when retry.
func (lb *lightbox) setStatus(text string, retry bool) {
	lb.statusMsg.SetText(text)
	lb.retry.SetVisible(retry)
	lb.status.SetVisible(true)
}

// --- video -------------------------------------------------------------

// loadVideo shows the poster with a play button; with an inline player
// the video downloads and plays at once (React autoPlay).
func (lb *lightbox) loadVideo() {
	lb.fullDone = true
	if lb.msg.Media.State == model.MediaExpired {
		lb.setStatus(i18n.T("Media expired"), false)
		return
	}
	lb.play.SetVisible(true)
	if lightboxPlayer != nil {
		lb.startVideo()
	}
}

// togglePlay plays or pauses the inline video, or starts it (Space, the
// play button).
func (lb *lightbox) togglePlay() {
	if lb.closed || lb.msg.Kind != model.KindVideo || lb.msg.Media == nil || lb.msg.Media.State == model.MediaExpired {
		return
	}
	if lb.video != nil {
		safeCall("lightbox video toggle", lb.video.TogglePlay)
		return
	}
	lb.startVideo()
}

// startVideo downloads the video if needed, then plays it inline (or
// opens it in the desktop's player when no inline player is set).
func (lb *lightbox) startVideo() {
	if lb.fetching || lb.video != nil {
		return
	}
	lb.setShown(&lb.play.Widget, false)
	lb.status.SetVisible(false)
	gif := lb.msg.Media.GIF
	lb.withFile(func(path string) {
		var v lightboxVideo
		if lightboxPlayer != nil {
			safeCall("lightbox player", func() { v = lightboxPlayer(lb.h, path, gif) })
		}
		if v == nil {
			lb.play.SetVisible(true)
			lightboxLaunch(lb.h, lb.chat, lb.msg, path)
			return
		}
		lb.video = v
		lb.videoSlot.Append(v.Widget())
		lb.videoSlot.SetVisible(true)
		lb.sw.SetVisible(false)
	}, lb.videoIdle)
}

// videoIdle: the video could not be fetched and there is no error to
// show. Without a media service it cannot be played here (say so);
// after a cancelled download the play button comes back to try again.
func (lb *lightbox) videoIdle() {
	if !mediaDownloadsFor(lb.h).Available() {
		lb.setStatus(i18n.T("Media unavailable"), false)
		return
	}
	lb.play.SetVisible(true)
}

// --- layout and zoom -------------------------------------------------

// scale is the window's scale factor.
func (lb *lightbox) scale() int {
	if w := lb.h.Window(); w != nil {
		return max(w.ScaleFactor(), 1)
	}
	return max(lb.root.ScaleFactor(), 1)
}

// viewport is the stage size (the window's, or a default, before the
// lightbox is allocated).
func (lb *lightbox) viewport() (int, int) {
	if w, h := lb.sw.Width(), lb.sw.Height(); w > 0 && h > 0 {
		return w, h
	}
	if win := lb.h.Window(); win != nil && win.Width() > 0 && win.Height() > 0 {
		return win.Width(), win.Height()
	}
	return lightboxDefaultW, lightboxDefaultH
}

// naturalSize is the picture's size in pixels: the media's dimensions
// (swapped when the decoded picture is rotated by EXIF), else the full
// texture's, else the thumbnail's aspect at the largest size.
func (lb *lightbox) naturalSize() (int, int) {
	w, h := 0, 0
	if md := lb.msg.Media; md != nil {
		w, h = md.Width, md.Height
	}
	t := lb.tex
	if t == nil || t.W <= 0 || t.H <= 0 {
		return w, h
	}
	switch {
	case w <= 0 || h <= 0:
		if lb.full {
			return t.W, t.H
		}
		s := float64(maxLightboxDecode) / float64(max(t.W, t.H))
		return int(math.Round(float64(t.W) * s)), int(math.Round(float64(t.H) * s))
	case lb.full && w != h && t.W != t.H && (w > h) != (t.W > t.H):
		return h, w
	}
	return w, h
}

// layout sizes and places the picture for the current viewport and zoom.
func (lb *lightbox) layout() {
	vw, vh := lb.sw.Width(), lb.sw.Height()
	if vw <= 0 || vh <= 0 {
		return // laid out once allocated (adjChanged)
	}
	lb.vw, lb.vh = vw, vh
	lb.maybeRedecode(vw, vh)
	iw, ih := lb.naturalSize()
	lb.fw, lb.fh = fitSize(iw, ih, vw, vh)
	fw, fh := float64(lb.fw), float64(lb.fh)
	lb.z = lb.z.clamped(float64(vw), float64(vh), fw, fh)
	cw, ch := int(math.Round(fw*lb.z.Scale)), int(math.Round(fh*lb.z.Scale))
	lb.pic.SetSizeRequest(cw, ch)
	lb.fixed.Move(lb.pic, zoomPad(float64(cw), float64(vw)), zoomPad(float64(ch), float64(vh)))
	if lb.z.Zoomed() {
		lb.pic.SetCursorFromName("zoom-out")
	} else {
		lb.pic.SetCursorFromName("zoom-in")
	}
	lb.applyScroll()
}

// applyScroll sets the adjustments from the zoom offsets (GTK clamps them
// until the new size is allocated; adjChanged applies them again).
func (lb *lightbox) applyScroll() {
	lb.sw.HAdjustment().SetValue(lb.z.OffX)
	lb.sw.VAdjustment().SetValue(lb.z.OffY)
}

// adjChanged runs when an adjustment's range changes (allocation): a new
// viewport size lays the picture out again (from an idle callback, not
// inside the allocation), and the offsets are applied.
func (lb *lightbox) adjChanged() {
	if lb.closed {
		return
	}
	if lb.sw.Width() != lb.vw || lb.sw.Height() != lb.vh {
		lb.queueLayout()
	}
	lb.applyScroll()
}

// queueLayout lays out once from an idle callback (coalesced).
func (lb *lightbox) queueLayout() {
	if lb.relayout != 0 {
		return
	}
	lb.relayout = coreglib.IdleAdd(func() {
		lb.relayout = 0
		if !lb.closed {
			lb.layout()
		}
	})
}

// geom is the viewport and fitted picture size as floats.
func (lb *lightbox) geom() (vw, vh, iw, ih float64) {
	return float64(lb.vw), float64(lb.vh), float64(lb.fw), float64(lb.fh)
}

// setZoom applies z (pictures only: a video poster does not zoom).
func (lb *lightbox) setZoom(z zoomState) {
	if lb.tex == nil || lb.msg.Kind == model.KindVideo {
		return
	}
	vw, vh, iw, ih := lb.geom()
	lb.z = z.clamped(vw, vh, iw, ih)
	lb.layout()
}

// zoomAt zooms by factor keeping viewport point (px,py) fixed.
func (lb *lightbox) zoomAt(factor, px, py float64) {
	vw, vh, iw, ih := lb.geom()
	lb.setZoom(lb.z.ZoomAt(factor, px, py, vw, vh, iw, ih))
}

// zoomCentre zooms at the viewport centre (keys).
func (lb *lightbox) zoomCentre(factor float64) {
	vw, vh, _, _ := lb.geom()
	lb.zoomAt(factor, vw/2, vh/2)
}

// installGestures: click (picture: toggle zoom; backdrop: close), drag
// (pan when zoomed), Ctrl+scroll (zoom at the pointer) and wheel (pan
// when zoomed), pinch (zoom).
func (lb *lightbox) installGestures() {
	click := gtk.NewGestureClick()
	click.SetButton(gdk.BUTTON_PRIMARY)
	click.ConnectReleased(func(n int, x, y float64) {
		if n == 1 {
			lb.clicked(x, y)
		}
	})
	lb.sw.AddController(click)

	drag := gtk.NewGestureDrag()
	drag.SetButton(gdk.BUTTON_PRIMARY)
	drag.ConnectDragBegin(func(_, _ float64) { lb.dragZ = lb.z })
	drag.ConnectDragUpdate(lb.dragged)
	lb.sw.AddController(drag)

	motion := gtk.NewEventControllerMotion()
	motion.ConnectMotion(func(x, y float64) { lb.px, lb.py = x, y })
	motion.ConnectEnter(func(x, y float64) { lb.px, lb.py = x, y })
	lb.sw.AddController(motion)

	scroll := gtk.NewEventControllerScroll(gtk.EventControllerScrollBothAxes)
	scroll.SetPropagationPhase(gtk.PhaseCapture) // before the scrolled window scrolls
	scroll.ConnectScroll(func(dx, dy float64) bool {
		return lb.scrolled(dx, dy, scroll.CurrentEventState(), scroll.Unit())
	})
	lb.sw.AddController(scroll)

	pinch := gtk.NewGestureZoom()
	pinch.ConnectBegin(func(*gdk.EventSequence) { lb.pinchZ = lb.z })
	pinch.ConnectScaleChanged(func(scale float64) {
		x, y, ok := pinch.BoundingBoxCenter()
		if ok {
			lb.pinched(scale, x, y)
		}
	})
	lb.sw.AddController(pinch)
}

// dragged pans a picture that was zoomed when the drag began by the
// drag's offset (dx,dy).
func (lb *lightbox) dragged(dx, dy float64) {
	if lb.closed || !lb.dragZ.Zoomed() {
		return
	}
	vw, vh, iw, ih := lb.geom()
	lb.z = lb.dragZ.Pan(dx, dy, vw, vh, iw, ih)
	lb.applyScroll()
}

// pinched zooms to the pinch's scale (relative to the zoom when it
// began) at the fingers' centre (x,y).
func (lb *lightbox) pinched(scale, x, y float64) {
	if lb.closed || lb.z.Scale <= 0 || !finite(scale) || scale <= 0 {
		return
	}
	lb.zoomAt(lb.pinchZ.norm().Scale*scale/lb.z.norm().Scale, x, y)
}

// clicked handles a click at viewport point (x,y): on the picture it
// toggles the zoom (React; on a video poster it plays), elsewhere (the
// backdrop) it closes.
func (lb *lightbox) clicked(x, y float64) {
	if lb.closed {
		return
	}
	vw, vh, iw, ih := lb.geom()
	if lb.tex != nil && lb.z.hitImage(x, y, vw, vh, iw, ih) {
		if lb.msg.Kind == model.KindVideo {
			lb.togglePlay()
			return
		}
		lb.setZoom(lb.z.Toggle(x, y, vw, vh, iw, ih))
		return
	}
	lb.close()
}

// scrolled handles a scroll: with Ctrl it zooms at the pointer; while
// zoomed it pans; otherwise it is left alone.
func (lb *lightbox) scrolled(dx, dy float64, state gdk.ModifierType, unit gdk.ScrollUnit) bool {
	if lb.closed || lb.tex == nil || lb.msg.Kind == model.KindVideo {
		return false
	}
	if state&gdk.ControlMask != 0 {
		if unit == gdk.ScrollUnitSurface {
			dy /= scrollUnitPx
		}
		lb.zoomAt(wheelFactor(dy), lb.px, lb.py)
		return true
	}
	if !lb.z.Zoomed() {
		return false
	}
	if unit == gdk.ScrollUnitWheel {
		dx, dy = dx*wheelPanStep, dy*wheelPanStep
	}
	vw, vh, iw, ih := lb.geom()
	lb.z = lb.z.Pan(-dx, -dy, vw, vh, iw, ih)
	lb.applyScroll()
	return true
}
