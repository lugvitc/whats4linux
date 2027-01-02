package gtkui

import (
	"context"
	"errors"
	"io/fs"
	"log"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Video bubbles (React MediaContent.tsx type "video").
//
// A regular video shows a cropped thumbnail at its preview aspect with a play
// button; a click opens the media viewer (ruling R-M4-6; the lightbox
// downloads and plays it) or, without a viewer, downloads it and opens it
// in the system player.
//
// A GIF (a short muted video) reserves view.MediaBox, auto-downloads when
// visible (R-M4-3) and plays inline, muted, for gifMaxLoops loops while it
// is mapped and one of gifMaxStreams slots is free; then it rests on its
// first frame and a click replays (R-M4-1). Unmapping or recycling the row
// releases the stream and the slot.

func init() { registerVideoPart() }

// registerVideoPart registers the video bubble part (init; tests call it
// after isolateExtensions).
func registerVideoPart() {
	registerBubblePart(BubblePartSpec{
		ID: "media.video", Slot: SlotContent, Kinds: []model.MessageKind{model.KindVideo},
		Caption: CaptionBelow, BubbleClass: "photo", New: newVideoPart,
	})
}

// gifPlayback is a GIF's playing state (parked across a same-message
// rebind).
type gifPlayback struct {
	stream *mediaStream
	slot   bool // holds a gifBudget slot
	loops  gifLoops
	done   bool // played its loops: rests until clicked
	sawEnd bool
}

// gifFirstFrameWindow: a frame captured this early is taken as the
// GIF's first frame (its rest picture).
const gifFirstFrameWindow = 200 * time.Millisecond

func dropGIF(g gifPlayback) {
	g.stream.Release()
	if g.slot {
		gifBudget.Release()
	}
}

type videoPart struct {
	vis viewportWatch // GIFs: replays the visibility check on scroll (R-M4-1)
	h   *Host

	root   *gtk.Overlay
	frame  *gtk.Box
	pic    *gtk.Picture
	act    *gtk.Button // keyboard/AT activation (see newMediaActivator)
	play   *gtk.Box
	meta   *gtk.Box
	length *gtk.Box
	dur    *gtk.Label
	ov     *mediaOverlay
	open   *gtk.Button

	bound      bool
	gen        uint64
	chat       model.Chat
	msg        model.Message
	key        string
	gif        bool
	boxW, boxH int
	thumb      *cachedTexture
	thumbDone  bool
	thumbAsked bool
	tickets    []func()
	autoStop   func()

	// GIF playback
	path   string // the fetched file ("" = not yet)
	failed string // a file that could not play ("" = fine)
	pb     gifPlayback
	keep   *streamKeeper[gifPlayback]

	// A GIF that played its loops holds no stream: it shows restFrame (a
	// still of the stream's first frame, else its last) or the thumbnail.
	// restedKey keeps that across a same-message rebind (a receipt).
	restFrame gdk.Paintabler
	restedKey string
}

func newVideoPart(h *Host) BubblePart {
	v := &videoPart{h: h}
	v.keep = newStreamKeeper(dropGIF)
	v.frame = newDesignBox()
	v.frame.AddCSSClass("media-placeholder")
	v.pic = gtk.NewPicture()
	v.pic.SetCanShrink(true)
	v.pic.SetContentFit(gtk.ContentFitCover)
	v.pic.AddCSSClass("media-picture")

	v.play = gtk.NewBox(gtk.OrientationVertical, 0)
	v.play.AddCSSClass("video-play")
	v.play.Append(newIcon(iconPlay, 28, "video-play-icon"))
	v.play.SetHAlign(gtk.AlignCenter)
	v.play.SetVAlign(gtk.AlignCenter)
	v.play.SetCanTarget(false)

	v.length = gtk.NewBox(gtk.OrientationHorizontal, 3)
	v.length.AddCSSClass("video-duration")
	v.length.SetVAlign(gtk.AlignEnd)
	v.length.SetCanTarget(false)
	v.length.Append(newIcon(iconGalleryVideo, 16, ""))
	v.dur = gtk.NewLabel("")
	v.length.Append(v.dur)

	v.ov = newMediaOverlay(v.download, v.cancel)
	v.open = newOpenExternallyButton(v.openExternally)
	v.open.SetHAlign(gtk.AlignCenter)
	v.open.SetVAlign(gtk.AlignCenter)

	v.root = gtk.NewOverlay()
	v.root.AddCSSClass("media-frame")
	v.root.AddCSSClass("media-video")
	v.root.SetOverflow(gtk.OverflowHidden)
	v.root.SetHAlign(gtk.AlignStart)
	v.root.SetChild(v.frame)
	v.act = newMediaActivator(v.pic, v.activate)
	for _, w := range []gtk.Widgetter{v.pic, v.act, v.play, v.ov.Root(), v.open} {
		v.root.AddOverlay(w)
		v.root.SetMeasureOverlay(w, false)
	}
	v.meta = newMediaMeta(v.root)
	v.meta.Prepend(v.length)
	click := gtk.NewGestureClick()
	click.ConnectReleased(func(n int, _, _ float64) {
		if n == 1 {
			v.activate()
		}
	})
	v.pic.AddController(click)
	pointerCursor(v.pic)
	// Keyboard and AT: the activator button (newMediaActivator).
	v.root.ConnectMap(v.mapped)
	v.root.ConnectUnmap(v.unmapped)
	return v
}

// Root is the part's widget.
func (v *videoPart) Root() gtk.Widgetter { return v.root }

func (v *videoPart) media() *model.Media {
	if !v.bound {
		return nil
	}
	return v.msg.Media
}

// Bind shows b.Msg; a message without Media falls back to the placeholder
// text.
func (v *videoPart) sameBinding(prev, next BubbleBinding) bool {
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

func (v *videoPart) Bind(b BubbleBinding) bool {
	v.Unbind()
	md := b.Msg.Media
	if md == nil {
		v.keep.flush()
		return false
	}
	v.bound, v.chat, v.msg = true, b.Chat, b.Msg
	if v.chat.ID == "" {
		v.chat.ID = b.Msg.ChatID
	}
	v.key = v.chat.ID + "\x00" + stableID(v.h, v.msg.ID)
	v.gif = md.GIF
	v.boxW, v.boxH = view.MediaBoxIn(b.mediaW, model.KindVideo, md.GIF, md.Width, md.Height)
	if b.tileW > 0 {
		v.boxW, v.boxH = b.tileW, b.tileH
	}
	setDesignBox(v.frame, v.boxW, v.boxH, designBoxMinWidth) // narrower, at that ratio, in a narrow chat
	setDesignWidth(v.root, v.boxW)
	if v.restedKey != v.key {
		v.restFrame = nil
	} else {
		v.pb.done = true // played its loops before the rebind
	}
	v.restedKey = ""
	if pb, ok := v.keep.take(v.key); ok {
		if v.gif && md.State == model.MediaReady && md.LocalPath != "" {
			v.pb = pb
			v.path = md.LocalPath // the stream's own is gone once a GIF is sent
			pb.stream.OnChange(v.changed)
			v.pic.SetPaintable(pb.stream.Paintable())
		} else {
			dropGIF(pb)
		}
	}
	v.meta.SetCanTarget(false)
	v.length.SetVisible(md.Duration > 0 && !v.gif)
	v.meta.SetVisible(v.length.Visible())
	if v.length.Visible() {
		v.dur.SetText(view.FormatClock(md.Duration))
		v.dur.SetVisible(true)
	} else {
		v.dur.SetVisible(false)
	}
	if v.gif {
		v.root.AddCSSClass("media-gif")
		v.pic.SetAlternativeText(i18n.T("GIF"))
		setActivatorLabel(v.act, i18n.T("GIF"))
	} else {
		v.root.RemoveCSSClass("media-gif")
		v.pic.SetAlternativeText(i18n.T("Video"))
		setActivatorLabel(v.act, videoAccessibleName(md.Duration))
	}
	v.ov.follow(uploadOf(v.h, v.msg.ID), v.refresh)
	playerPartsFor(v.h).video[v] = struct{}{}
	v.loadThumb()
	if v.pb.done {
		v.showRest()
	}
	if v.gif && md.State == model.MediaReady && v.pb.stream == nil {
		v.fetchGIF()
	}
	v.refresh()
	if v.root.Mapped() {
		v.mapped()
	}
	return true
}

func (v *videoPart) videoFooter() *gtk.Box {
	v.meta.SetCanTarget(v.msg.Status == model.StatusFailed || v.msg.Status == model.StatusUnconfirmed)
	v.meta.SetVisible(true)
	return v.meta
}

// Unbind cancels tickets and the auto-download, parks a playing GIF
// stream (released at the next idle unless the same message is bound
// again) and forgets the binding.
func (v *videoPart) Unbind() {
	v.gen++
	for _, c := range v.tickets {
		c()
	}
	v.tickets = nil
	v.stopAuto()
	v.vis.stop()
	if v.pb.stream != nil {
		v.pb.stream.OnChange(nil)
		v.keep.park(v.key, v.pb)
	} else if v.pb.done && v.bound {
		v.restedKey = v.key
	}
	v.pb = gifPlayback{}
	if v.bound {
		delete(playerPartsFor(v.h).video, v)
	}
	v.ov.follow(nil, nil)
	v.pic.SetPaintable(nil)
	v.frame.RemoveCSSClass("loaded")
	v.bound, v.chat, v.msg, v.key = false, model.Chat{}, model.Message{}, ""
	v.thumb, v.thumbDone, v.thumbAsked = nil, false, false
	v.path, v.failed = "", ""
	if v.restedKey == "" {
		v.restFrame = nil
	}
}

// refresh shows the overlay state for the bound media.
func (v *videoPart) refresh() {
	md := v.media()
	if md == nil {
		return
	}
	ov, progress := v.ov.state(md)
	failed := v.failed != ""
	if !v.gif && md.State == model.MediaRemote {
		ov = view.OverlayNone // the play button downloads (via the viewer)
	}
	if failed {
		ov = view.OverlayNone
	}
	v.ov.Set(ov, progress)
	v.act.SetSensitive(md.State != model.MediaExpired) // nothing to activate
	setPointerCursor(v.pic, md.State != model.MediaExpired)
	v.open.SetVisible(failed)
	v.play.SetVisible(!v.gif && !failed && !v.ov.uploading() && (md.State == model.MediaReady || md.State == model.MediaRemote))
}

// thumbRequest is the loader request for a thumbnail file: decoded at its
// own size (never upscaled; GtkPicture covers the box with it), like an
// image's thumbnail.
func (v *videoPart) thumbRequest(path string) imageRequest {
	return imageRequest{ChatID: v.chat.ID, Path: path, W: v.boxW, H: v.boxH, Scale: max(v.pic.ScaleFactor(), 1), Fit: fitContain}
}

// loadThumb shows the thumbnail (the embedded preview's file, recreated by
// the backend when evicted).
func (v *videoPart) loadThumb() {
	md := v.msg.Media
	if md.ThumbPath != "" {
		v.fetchThumb(md.ThumbPath)
		return
	}
	v.askThumb()
}

func (v *videoPart) askThumb() {
	v.thumbAsked = true
	gen := v.gen
	v.tickets = append(v.tickets, mediaDownloadsFor(v.h).Thumbnail(v.chat.ID, v.msg.ID, func(path string) {
		if gen != v.gen {
			return
		}
		if path == "" {
			v.thumbDone = true
			return
		}
		v.fetchThumb(path)
	}))
}

func (v *videoPart) fetchThumb(path string) {
	l := mediaLoaderFor(v.h)
	req := v.thumbRequest(path)
	if t, ok := l.Cached(req); ok {
		v.showThumb(&t)
		return
	}
	gen := v.gen
	v.tickets = append(v.tickets, l.Load(req, func(t cachedTexture, err error) {
		if gen != v.gen {
			return
		}
		if err != nil {
			if !v.thumbAsked && errors.Is(err, fs.ErrNotExist) {
				v.askThumb()
				return
			}
			log.Printf("video thumbnail %s/%s: %v", v.chat.ID, v.msg.ID, err)
			v.thumbDone = true
			return
		}
		v.showThumb(&t)
	}))
}

func (v *videoPart) showThumb(t *cachedTexture) {
	v.thumb, v.thumbDone = t, true
	if t.Tex == nil {
		return
	}
	v.frame.AddCSSClass("loaded")
	if v.pb.stream == nil && v.restFrame == nil {
		v.pic.SetPaintable(texPaintable(t.Tex))
	}
}

// showRest shows the rest frame or the thumbnail instead of a stream.
func (v *videoPart) showRest() {
	if v.restFrame != nil {
		v.pic.SetPaintable(v.restFrame)
		return
	}
	if v.thumb != nil && v.thumb.Tex != nil {
		v.pic.SetPaintable(texPaintable(v.thumb.Tex))
		return
	}
	v.pic.SetPaintable(nil)
}

// fetchGIF asks FetchMedia for the GIF's file, then starts playing.
func (v *videoPart) fetchGIF() {
	d := mediaDownloadsFor(v.h)
	if !d.Available() {
		v.path = v.msg.Media.LocalPath
		return
	}
	gen := v.gen
	v.tickets = append(v.tickets, d.Fetch(v.chat.ID, v.msg.ID, func(got model.Media, err error) {
		if gen != v.gen {
			return
		}
		if err != nil || got.LocalPath == "" {
			if err != nil && !errors.Is(err, context.Canceled) {
				log.Printf("gif %s/%s: %v", v.chat.ID, v.msg.ID, err)
			}
			return
		}
		v.path = got.LocalPath
		v.startGIF(false)
	}))
}

// startGIF plays the GIF when it is shown in the view (not just mapped:
// the list maps rows past the visible area), unfinished and a slot is
// free (force: a click plays even without a free slot).
func (v *videoPart) startGIF(force bool) {
	if !v.gif || v.path == "" || v.failed != "" || v.pb.stream != nil || (v.pb.done && !force) || !v.root.Mapped() {
		return
	}
	if !force && !shownToUser(v.h, v.root) {
		return
	}
	slot := gifBudget.Acquire()
	if !slot && !force {
		return
	}
	s := newPlayerStream(v.path, true, false)
	v.pb = gifPlayback{stream: s, slot: slot, loops: newGIFLoops(gifMaxLoops)}
	if s.Error() != nil {
		v.changed()
		return
	}
	s.OnChange(v.changed)
	v.pic.SetPaintable(s.Paintable())
	s.Play()
}

// stopGIF releases the stream and the slot; the thumbnail shows again.
func (v *videoPart) stopGIF() {
	if v.pb.stream == nil {
		return
	}
	done := v.pb.done
	dropGIF(v.pb)
	v.pb = gifPlayback{done: done}
	v.showRest()
}

// changed follows the GIF stream: a loop ended replays or rests on the
// first frame; an error shows the fallback.
func (v *videoPart) changed() {
	s := v.pb.stream
	if s == nil {
		return
	}
	if err := s.Error(); err != nil {
		log.Printf("gif %s/%s: %v", v.chat.ID, v.msg.ID, err)
		v.failed = s.Path()
		v.stopGIF()
		v.refresh()
		return
	}
	if v.restFrame == nil && s.Prepared() {
		if pos, _ := s.Position(); pos <= gifFirstFrameWindow {
			v.restFrame = s.CurrentFrame() // the first frame, for the rest
		}
	}
	if !s.Ended() {
		v.pb.sawEnd = false
		return
	}
	if v.pb.sawEnd {
		return
	}
	v.pb.sawEnd = true
	if v.pb.loops.Ended() {
		s.Seek(0)
		s.Play()
		return
	}
	v.rest()
}

// rest ends the GIF's playback: the stream and its slot are released
// (no paused pipeline stays behind) and the first frame (else the last,
// else the thumbnail) shows until a click recreates the stream.
func (v *videoPart) rest() {
	if s := v.pb.stream; s != nil && v.restFrame == nil {
		v.restFrame = s.CurrentFrame()
	}
	v.pb.done = true
	v.stopGIF()
}

// replay restarts a GIF from the start (click).
func (v *videoPart) replay() {
	v.pb.done, v.pb.sawEnd = false, false
	v.pb.loops.Reset()
	s := v.pb.stream
	if s == nil {
		v.startGIF(true)
		return
	}
	if !v.pb.slot {
		v.pb.slot = gifBudget.Acquire()
	}
	s.Seek(0)
	s.Play()
}

// mapped arms the GIF auto-download or starts playing.
func (v *videoPart) mapped() {
	md := v.media()
	if md == nil || !v.gif {
		return
	}
	switch {
	case md.State == model.MediaRemote && v.autoStop == nil && mediaAutoDownload:
		v.autoStop = mediaDownloadsFor(v.h).Auto(v.chat.ID, v.msg.ID)
	case md.State == model.MediaReady:
		if !v.vis.watching() {
			v.vis.watch(v.root, v.scrolled, coverSources(v.h)...)
		}
		v.startGIF(false)
	}
}

// scrolled re-checks a mapped GIF after the view scrolled, a full page
// opened or closed or the window was suspended or shown: one shown takes a
// free slot, one no longer shown releases its stream (and the slot), like
// an unmapped one.
func (v *videoPart) scrolled() {
	md := v.media()
	if md == nil || !v.gif || md.State != model.MediaReady || !v.root.Mapped() {
		return
	}
	if shownToUser(v.h, v.root) {
		v.startGIF(false)
	} else {
		v.stopGIF()
	}
}

// unmapped stops the auto-download timer and releases a GIF stream.
func (v *videoPart) unmapped() {
	v.vis.stop()
	v.stopAuto()
	v.stopGIF()
}

func (v *videoPart) stopAuto() {
	if v.autoStop != nil {
		v.autoStop()
		v.autoStop = nil
	}
}

// download starts (or retries) the download (overlay button).
func (v *videoPart) download() {
	md := v.media()
	if md == nil {
		return
	}
	d := mediaDownloadsFor(v.h)
	if md.State == model.MediaFailed {
		d.Retry(v.chat.ID, v.msg.ID)
		return
	}
	d.Start(v.chat.ID, v.msg.ID)
}

func (v *videoPart) cancel() {
	if v.bound {
		mediaDownloadsFor(v.h).Cancel(v.chat.ID, v.msg.ID)
	}
}

// activate handles a click on the picture.
func (v *videoPart) activate() {
	md := v.media()
	if md == nil {
		return
	}
	if v.failed != "" {
		v.openExternally()
		return
	}
	if v.gif {
		switch md.State {
		case model.MediaReady:
			v.replay()
		case model.MediaRemote, model.MediaFailed:
			v.download()
		}
		return
	}
	switch md.State {
	case model.MediaReady, model.MediaRemote:
		if openMediaViewer(v.h, v.chat, v.msg) {
			return
		}
		v.launch()
	case model.MediaFailed:
		v.download()
	}
}

// launch downloads the video if needed and opens it in the system player
// (no viewer registered). The request survives a rebind of the row: the
// user asked for it.
func (v *videoPart) launch() {
	h, chat, msg := v.h, v.chat, v.msg
	chatID, msgID := chat.ID, msg.ID
	d := mediaDownloadsFor(h)
	if !d.Available() {
		launchMediaFile(h, chat, msg, msg.Media.LocalPath) // refused there: no media service
		return
	}
	d.Fetch(chatID, msgID, func(got model.Media, err error) {
		if err != nil {
			if !errors.Is(err, context.Canceled) {
				log.Printf("video %s/%s: %v", chatID, msgID, err)
			}
			return
		}
		launchMediaFile(h, chat, msg, got.LocalPath)
	})
}

// openExternally launches the file that could not play here.
func (v *videoPart) openExternally() {
	if v.bound && v.failed != "" {
		launchMediaFile(v.h, v.chat, v.msg, v.failed)
	}
}

// restAtStart puts a GIF at rest for good (screenshot action): its first
// frame when it played, else its thumbnail.
func (v *videoPart) restAtStart() {
	if !v.gif || v.failed != "" {
		return
	}
	if v.pb.stream != nil {
		v.rest()
		return
	}
	v.pb.done = true
	v.showRest()
}

// settled reports whether the thumbnail lookup finished.
func (v *videoPart) settled() bool { return !v.bound || v.thumbDone }

// videoAccessibleName is "Video, 0:19" (just "Video" without a duration).
func videoAccessibleName(d time.Duration) string {
	if d <= 0 {
		return i18n.T("Video")
	}
	return i18n.Tf("Video, %s", view.FormatClock(d))
}
