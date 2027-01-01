package gtkui

import (
	"context"
	"errors"
	"log"
	"math"
	"slices"
	"time"

	"github.com/diamondburned/gotk4/pkg/cairo"
	"github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// The story viewer (React Status.tsx StoryViewer): a portrait card with
// progress bars, the sender's name and ×, the update (rich text, picture
// or video) and its caption; the left and right thirds go back and
// forward; Esc, ←, → and Space (pause). Text and image updates advance
// after view.StoryDuration of running time.
//
// A video plays through M4's mediaStream (GtkMediaFile): its thumbnail and
// a play hint show until the stream is prepared, its bar follows the
// playback position and it advances when the stream ends (React waits for
// `ended`). A stream that fails shows "Couldn't load this update" and the
// clock runs on. The stream plays only while the page is mapped and not
// paused, and is released when the update changes or the viewer closes.
//
// An update counts as seen once it is actually displayed (text shown,
// picture decoded, video prepared): markStatusViewed then reports it once
// per session (the backend's "seen" receipt follows the read-receipt
// setting) and the list greys the sender's ring when all are seen.
//
// The viewer is modal: while it is mapped every other child of the window
// overlay is unfocusable (Tab stays inside, as in the lightbox), and a
// capture-phase key controller on the window routes the keys to it
// wherever the focus is, so nothing beneath sees them. Closing gives the
// focus back (to the opening status row when opened from the tab).
// Accepted limitation (M5 review): the window-wide shortcuts (zoom
// Ctrl+=/−/0, theme Ctrl+Shift+D, settings Alt+S) are swallowed too while
// the viewer is open, like any modal; they work again once it closes.
//
// The tick timer exists only while the page is mapped and the player runs
// (not paused, not loading, not a video, not done); closing or unmapping
// removes it.

const (
	storyViewerID = "status-viewer"
	storyTick     = 50 * time.Millisecond
	storyPlaySize = 72

	// storyThumbBox bounds a thumbnail's decode (they are small previews).
	storyThumbBox = 640
	// storyMaxBox bounds a picture's decode box (logical pixels).
	storyMaxBox = 4096
)

// Msgids of the viewer.
const (
	storyLoadFailed  = "Couldn't load this update"
	storyUnsupported = "This status update can't be shown"
	storyCloseTip    = "Close (Esc)"
	storyCloseLabel  = "Close"
	storyViewerLabel = "Status viewer"
)

// storyViewer is one open viewer. Main thread only.
type storyViewer struct {
	storyControls
	h *Host
	g model.StatusGroup
	p *view.StoryPlayer

	root       *gtk.Box
	bars       *storyBars
	name       *gtk.Label
	background *gtk.DrawingArea
	voice      *gtk.Box
	stage      *gtk.Overlay
	text       *gtk.Label   // a text update
	pic        *gtk.Picture // a picture or a video thumbnail
	notice     *gtk.Label   // unsupported update
	failure    *gtk.Label   // media failed to load
	spinner    *gtk.Spinner
	play       *gtk.DrawingArea // play hint over a video thumbnail
	caption    *gtk.Label

	// textArea holds text between the header and the reply row.
	textArea *gtk.ScrolledWindow

	gen       int          // bumps per shown update: late media results are dropped
	tickets   []func()     // cancel the current update's loads
	fullShown bool         // the picture or video (not just its thumbnail) is shown
	video     *mediaStream // the current video update's stream (nil: none)
	videoGIF  bool         // it never has sound
	replaced  *mediaStream // setMuted: shows its last picture until video is ready
	resume    float64      // setMuted: where video goes on (0..1)
	mapped    bool
	closed    bool
	paged     bool // shown with Host.ShowPage: the picture clears once the page has faded out

	keys      *gtk.EventControllerKey // on the window (else the root)
	keysOn    *gtk.Widget             // where keys is attached
	layer     *gtk.Widget             // the full-page layer while trapped
	blocked   []*gtk.Widget           // overlay children made unfocusable
	restore   func()                  // gives the focus back on close (nil: prevFocus)
	prevFocus *gtk.Widget             // the focus before opening

	tick   glib.SourceHandle // 0 = no timer
	inTick bool
	ticks  int              // timer callbacks run (tests: a removed timer never fires)
	last   time.Time        // clock at the previous tick
	now    func() time.Time // clock (tests)
}

// storyViewerHolder keeps the open viewer of a Host (screenshots, tests).
type storyViewerHolder struct{ v *storyViewer }

func storyViewerOf(h *Host) *storyViewer {
	return hostExt(h, "m5.status.viewer", func() *storyViewerHolder { return &storyViewerHolder{} }).v
}

// openStoryViewer shows g's updates from the first unseen one, or replays a viewed group.
// An empty group opens nothing.
func openStoryViewer(h *Host, g model.StatusGroup) *storyViewer {
	if len(g.Updates) == 0 {
		return nil
	}
	v := newStoryViewer(h, g)
	for i := firstUnseenStatus(g, statusViewedOf(h).ids); i > 0; i-- {
		v.p.Next()
	}
	if win := h.Window(); win != nil {
		if f := win.Focus(); f != nil {
			v.prevFocus = gtk.BaseWidget(f)
		}
	}
	hostExt(h, "m5.status.viewer", func() *storyViewerHolder { return &storyViewerHolder{} }).v = v
	h.ShowPage(FullPage{ID: storyViewerID, Body: v.root, Fade: true, OnClose: v.teardown, OnRemoved: v.clearPicture})
	v.paged = h.u != nil
	v.root.GrabFocus()
	v.showItem()
	return v
}

func newStoryViewer(h *Host, g model.StatusGroup) *storyViewer {
	v := &storyViewer{h: h, g: g, p: view.NewStoryPlayer(len(g.Updates)), now: time.Now}

	v.bars = newStoryBars(func() *view.StoryPlayer { return v.p })

	v.name = gtk.NewLabel(g.Name)
	v.name.AddCSSClass("story-name")
	v.name.SetXAlign(0)
	v.name.SetHExpand(true)
	v.text = gtk.NewLabel("")
	v.text.AddCSSClass("story-text")
	v.text.SetWrap(true)
	v.text.SetWrapMode(pango.WrapWordChar)
	v.text.SetJustify(gtk.JustifyCenter)
	v.text.SetMaxWidthChars(36)
	v.text.SetHAlign(gtk.AlignCenter)
	v.text.SetVAlign(gtk.AlignCenter)

	v.pic = gtk.NewPicture()
	v.pic.AddCSSClass("story-picture")
	v.pic.SetContentFit(gtk.ContentFitContain)
	v.pic.SetCanShrink(true)
	v.pic.SetHExpand(true)
	v.pic.SetVExpand(true)

	v.notice = storyCentredLabel(i18n.T(storyUnsupported), "story-notice")
	v.failure = storyCentredLabel(i18n.T(storyLoadFailed), "story-notice")

	content := gtk.NewBox(gtk.OrientationVertical, 0)
	content.SetHExpand(true)
	content.SetVExpand(true)
	content.SetVAlign(gtk.AlignFill)
	// A text update keeps clear of the header and the reply row lying
	// over the card (the area's margins), and scrolls where a short
	// window leaves it less room than it needs.
	v.textArea = gtk.NewScrolledWindow()
	v.textArea.AddCSSClass("story-text-area")
	v.textArea.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	v.textArea.SetChild(v.text)
	tabThrough(v.textArea, v.text) // no Tab stop of its own
	for _, w := range []gtk.Widgetter{v.textArea, v.pic, v.notice} {
		gtk.BaseWidget(w).SetVExpand(true)
		content.Append(w)
	}

	v.spinner = gtk.NewSpinner()
	v.spinner.AddCSSClass("story-spinner")
	v.spinner.SetSizeRequest(32, 32)
	v.spinner.SetHAlign(gtk.AlignCenter)
	v.spinner.SetVAlign(gtk.AlignCenter)
	v.spinner.SetCanTarget(false)

	v.play = gtk.NewDrawingArea()
	v.play.AddCSSClass("story-play")
	v.play.SetContentWidth(storyPlaySize)
	v.play.SetContentHeight(storyPlaySize)
	v.play.SetHAlign(gtk.AlignCenter)
	v.play.SetVAlign(gtk.AlignCenter)
	v.play.SetCanTarget(false)
	v.play.SetDrawFunc(drawStoryPlay)

	v.caption = gtk.NewLabel("")
	v.caption.AddCSSClass("story-caption")
	v.caption.SetWrap(true)
	v.caption.SetJustify(gtk.JustifyCenter)
	v.caption.SetHAlign(gtk.AlignCenter)
	v.caption.SetVAlign(gtk.AlignEnd)
	v.caption.SetCanTarget(false)

	v.failure.SetCanTarget(false)
	v.stage = gtk.NewOverlay()
	v.stage.AddCSSClass("story-stage")
	v.stage.SetVExpand(true)
	v.stage.SetHExpand(true)
	v.stage.SetChild(content)
	v.voice = gtk.NewBox(gtk.OrientationHorizontal, 12)
	v.voice.SetHAlign(gtk.AlignCenter)
	v.voice.SetVAlign(gtk.AlignCenter)
	v.voice.AddCSSClass("story-voice")
	v.voice.Append(newIcon(storySound, 28, ""))
	v.voice.Append(gtk.NewLabel(i18n.T("Voice message")))
	v.stage.AddOverlay(v.voice)
	for _, w := range []gtk.Widgetter{v.spinner, v.play, v.failure} {
		v.stage.AddOverlay(w)
	}
	click := gtk.NewGestureClick()
	click.SetButton(gdk.BUTTON_PRIMARY)
	click.ConnectReleased(func(_ int, x, _ float64) { v.clickAt(x, float64(v.stage.Width())) })
	v.stage.AddController(click)

	v.root = gtk.NewBox(gtk.OrientationVertical, 0)
	v.root.AddCSSClass("story-viewer")
	v.root.SetHExpand(true)
	v.root.SetVExpand(true)
	v.root.SetFocusable(true)
	v.root.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel, gtk.AccessiblePropertyModal},
		[]glib.Value{*glib.NewValue(i18n.T(storyViewerLabel)), *glib.NewValue(true)})
	v.buildCard()

	v.keys = gtk.NewEventControllerKey()
	v.keys.SetPropagationPhase(gtk.PhaseCapture)
	v.keys.ConnectKeyPressed(func(keyval, _ uint, state gdk.ModifierType) bool { return v.windowKey(keyval, state) })
	v.keysOn = &v.root.Widget
	if win := h.Window(); win != nil {
		v.keysOn = &win.Widget
	}
	v.keysOn.AddController(v.keys)
	v.root.ConnectMap(func() {
		v.mapped = true
		v.trap()
		v.root.GrabFocus()
		v.sync()
	})
	v.root.ConnectUnmap(func() { v.mapped = false; v.sync() })
	return v
}

// windowKey sees every key press of the window first (capture phase)
// while the viewer is open: Esc, ←, → and Space act on it; Enter activates the focused
// button inside; every other key stops here.
func (v *storyViewer) windowKey(keyval uint, state gdk.ModifierType) bool {
	if v.closed {
		return false
	}
	if v.confirming {
		return false
	}
	inside := v.focusInside()
	if inside && v.editing() {
		if keyval == gdk.KEY_Escape {
			v.root.GrabFocus()
			return true
		}
		return false
	}
	if v.menu.Active() || v.emoji.Active() || v.remove.Active() || v.viewers.Active() {
		return false
	}
	switch keyval {
	case gdk.KEY_Tab, gdk.KEY_ISO_Left_Tab, gdk.KEY_KP_Tab:
		return true
	case gdk.KEY_Return, gdk.KEY_KP_Enter, gdk.KEY_ISO_Enter:
		return !inside
	}
	if state&(gdk.ControlMask|gdk.AltMask|gdk.SuperMask) == 0 {
		v.key(storyKeyFor(gdk.KeyvalName(keyval)))
	}
	return true
}

// focusInside reports whether the window's focus is in the viewer.
func (v *storyViewer) focusInside() bool {
	win := v.h.Window()
	if win == nil {
		return true
	}
	f := win.Focus()
	if f == nil {
		return false
	}
	w := gtk.BaseWidget(f)
	return pollSameWidget(w, v.root) || w.IsAncestor(v.root)
}

// trap makes every other child of the window overlay unfocusable while
// the viewer shows (the lightbox's pattern), so Tab stays inside.
func (v *storyViewer) trap() {
	p := v.root.Parent()
	if p == nil || v.layer != nil || v.closed {
		return
	}
	v.layer = gtk.BaseWidget(p)
	ov := v.layer.Parent()
	if ov == nil {
		return
	}
	for c := gtk.BaseWidget(ov).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		w := gtk.BaseWidget(c)
		if pollSameWidget(w, v.layer) || !w.CanFocus() {
			continue
		}
		w.SetCanFocus(false)
		v.blocked = append(v.blocked, w)
	}
}

// untrap undoes trap.
func (v *storyViewer) untrap() {
	v.layer = nil
	for _, w := range v.blocked {
		w.SetCanFocus(true)
	}
	v.blocked = nil
}

func storyCentredLabel(text, class string) *gtk.Label {
	l := gtk.NewLabel(text)
	l.AddCSSClass(class)
	l.SetWrap(true)
	l.SetJustify(gtk.JustifyCenter)
	l.SetHAlign(gtk.AlignCenter)
	l.SetVAlign(gtk.AlignCenter)
	return l
}

// drawStoryPlay paints a play hint: a dark disc with a white triangle.
func drawStoryPlay(_ *gtk.DrawingArea, cr *cairo.Context, w, h int) {
	s := float64(min(w, h))
	cx, cy := float64(w)/2, float64(h)/2
	cr.SetSourceRGBA(0, 0, 0, 0.5)
	cr.Arc(cx, cy, s/2, 0, 2*math.Pi)
	cr.Fill()
	cr.SetSourceRGBA(1, 1, 1, 1)
	cr.MoveTo(cx-s*0.14, cy-s*0.22)
	cr.LineTo(cx+s*0.24, cy)
	cr.LineTo(cx-s*0.14, cy+s*0.22)
	cr.ClosePath()
	cr.Fill()
}

// current is the shown update.
func (v *storyViewer) current() model.Message { return v.g.Updates[v.p.Index()] }

// names resolves mentions in captions.
func (v *storyViewer) names(jid string) (string, bool) { return v.h.Name(jid) }

// showItem shows the current update and (re)starts its loads.
func (v *storyViewer) showItem() {
	if v.closed || v.p.Done() {
		return
	}
	v.cancelLoads()
	v.releaseVideo()
	v.gen++
	v.fullShown = false
	m := v.current()
	kind := view.StoryKindOf(m)
	v.updateCard(m, kind)

	v.voice.SetVisible(kind == view.StoryAudio)
	v.text.SetVisible(kind == view.StoryText)
	v.textArea.SetVisible(kind == view.StoryText)
	v.pic.SetPaintable(nil)
	v.pic.SetVisible(kind == view.StoryImage || kind == view.StoryVideo)
	v.notice.SetVisible(kind == view.StoryUnsupported)
	v.failure.SetVisible(false)
	v.play.SetVisible(kind == view.StoryVideo)
	v.setSpinning(false)

	text, spans := storyCaption(m, v.names)
	v.caption.SetVisible(false)
	switch kind {
	case view.StoryText:
		setRichText(v.text, text, spans, textStyle{dark: true, noHyphens: true})
		v.displayed()
	case view.StoryAudio:
		v.setLoading(true)
		v.withFile(m, func(path string) { v.startVideo(path, false) })
	case view.StoryImage, view.StoryVideo:
		if text != "" {
			setRichText(v.caption, text, spans, textStyle{dark: true, noHyphens: true})
			v.caption.SetVisible(true)
		}
		if kind == view.StoryImage {
			v.loadPicture(m)
		} else {
			v.loadVideo(m)
		}
	}
	v.bars.redraw()
	v.sync()
}

// displayed reports the current update as seen: its text shows, its
// picture is decoded or its video is prepared (a thumbnail, a failure or
// an unsupported kind is not a view).
func (v *storyViewer) displayed() {
	if !v.closed && !v.p.Done() {
		markStatusViewed(v.h, v.current())
	}
}

// setSpinning shows the spinner (spinning only while shown).
func (v *storyViewer) setSpinning(on bool) {
	v.spinner.SetVisible(on)
	v.spinner.SetSpinning(on)
}

// setLoading holds the clock while the picture loads.
func (v *storyViewer) setLoading(on bool) {
	v.p.SetLoading(on)
	v.setSpinning(on)
	v.sync()
}

// fail shows "Couldn't load this update"; the clock runs on.
func (v *storyViewer) fail() {
	v.voice.SetVisible(false)
	v.failure.SetVisible(true)
	v.retry.SetVisible(true)
	v.pic.SetVisible(false)
	v.play.SetVisible(false)
	v.setLoading(false)
}

// boxSize is the decode box of a picture: the window, else a default.
func (v *storyViewer) boxSize() (w, h int) {
	w, h = 1280, 800
	if win := v.h.Window(); win != nil && win.Width() > 0 && win.Height() > 0 {
		w, h = win.Width(), win.Height()
	}
	return min(w, storyMaxBox), min(h, storyMaxBox)
}

// loadPicture shows the thumbnail while the file is fetched and the full
// picture decoded; a failure shows the notice and the clock runs on.
func (v *storyViewer) loadPicture(m model.Message) {
	if m.Media == nil {
		v.fail()
		return
	}
	v.setLoading(true)
	v.loadThumb(m)
	gen := v.gen
	w, h := v.boxSize()
	v.withFile(m, func(path string) {
		req := imageRequest{Path: path, W: w, H: h, Scale: max(v.root.ScaleFactor(), 1), Fit: fitContain}
		v.tickets = append(v.tickets, mediaLoaderFor(v.h).Load(req, func(t cachedTexture, err error) {
			if gen != v.gen {
				return
			}
			if err != nil || t.Tex == nil {
				log.Printf("status %s: %v", m.ID, err)
				v.fail()
				return
			}
			v.fullShown = true
			v.pic.SetPaintable(texPaintable(t.Tex))
			v.setLoading(false)
			v.displayed()
		}))
	})
}

// withFile calls open with the path of m's file: FetchMedia always runs
// first (it downloads an evicted file and keeps a used one); without a
// media service only a ready local file opens. A failure shows the notice.
func (v *storyViewer) withFile(m model.Message, open func(path string)) {
	md := m.Media
	gen := v.gen
	d := mediaDownloadsFor(v.h)
	if !d.Available() {
		if md.State == model.MediaReady && md.LocalPath != "" {
			open(md.LocalPath)
		} else {
			v.fail()
		}
		return
	}
	v.tickets = append(v.tickets, d.Fetch(m.ChatID, m.ID, func(got model.Media, err error) {
		if gen != v.gen {
			return
		}
		if err != nil || got.LocalPath == "" {
			if err != nil && !errors.Is(err, context.Canceled) {
				log.Printf("status %s: %v", m.ID, err)
			}
			v.fail()
			return
		}
		open(got.LocalPath)
	}))
}

// loadVideo shows the thumbnail and the play hint while the file is
// fetched and the stream prepares (the clock is held), then plays it.
func (v *storyViewer) loadVideo(m model.Message) {
	if m.Media == nil {
		v.fail()
		return
	}
	v.setLoading(true)
	v.loadThumb(m)
	gif := m.Media.GIF
	v.withFile(m, func(path string) { v.startVideo(path, gif) })
}

// startVideo opens the stream (GIFs muted); the player's clock follows it.
func (v *storyViewer) startVideo(path string, muted bool) {
	s := newPlayerStream(path, muted || v.muted, false)
	if err := s.Error(); err != nil {
		log.Printf("status video %s: %v", path, err)
		s.Release()
		v.fail()
		return
	}
	v.video, v.videoGIF = s, muted
	v.p.SetVideo(true)
	s.OnChange(v.videoChanged)
	v.sync()
	v.videoChanged() // a stream may be ready at once
}

// videoChanged follows the stream: prepared shows its frames, the
// position moves the bar, ended moves on, an error shows the notice and
// hands the update back to the clock.
func (v *storyViewer) videoChanged() {
	s := v.video
	if s == nil || v.closed {
		return
	}
	if err := s.Error(); err != nil {
		log.Printf("status video %s: %v", s.Path(), err)
		v.releaseVideo()
		v.p.SetVideo(false)
		v.fail()
		return
	}
	if s.Prepared() && !v.fullShown {
		v.fullShown = true
		if v.current().Kind == model.KindVideo {
			v.pic.SetPaintable(s.Paintable())
		}
		v.play.SetVisible(false)
		v.setLoading(false)
		v.displayed()
	}
	if s.Ended() {
		v.next()
		return
	}
	if pos, dur := s.Position(); dur > 0 {
		v.p.SetVideoProgress(float64(pos) / float64(dur))
		v.bars.redraw()
	}
}

// releaseVideo stops and frees the current stream.
func (v *storyViewer) releaseVideo() {
	if v.video == nil {
		return
	}
	v.video.Release()
	v.video = nil
	v.replaced.Release()
	v.replaced = nil
	v.pic.SetPaintable(nil)
}

// setMuted mutes or unmutes the videos of this viewer. A stream's sound is
// fixed when it opens, so the current video opens again and goes on where
// it was; until that is ready its last picture stays.
func (v *storyViewer) setMuted(muted bool) {
	v.muted = muted
	old := v.video
	if old == nil || v.videoGIF || v.closed {
		return
	}
	s := newPlayerStream(old.Path(), muted, false)
	if err := s.Error(); err != nil {
		log.Printf("status video %s: %v", s.Path(), err)
		s.Release()
		return
	}
	if v.replaced == nil {
		v.replaced, v.resume = old, 0
		if pos, dur := old.Position(); dur > 0 {
			v.resume = float64(pos) / float64(dur)
		}
		old.OnChange(nil)
		old.Pause()
	} else {
		old.Release() // pressed again before it was ready
	}
	v.video = s
	sought := false
	s.OnChange(func() {
		if s.Error() == nil {
			if !s.Prepared() {
				return
			}
			if !sought {
				sought = true
				s.Seek(v.resume)
			}
			if s.Seeking() {
				return
			}
		}
		v.videoReplaced()
	})
}

// videoReplaced lets the stream opened by setMuted take over.
func (v *storyViewer) videoReplaced() {
	s := v.video
	s.OnChange(v.videoChanged)
	if v.fullShown && v.current().Kind == model.KindVideo {
		v.pic.SetPaintable(s.Paintable())
	}
	v.replaced.Release()
	v.replaced = nil
	v.syncVideo()
	v.videoChanged()
}

// loadThumb shows the update's thumbnail unless the full picture is
// already shown (a missing thumbnail file is recreated once by the
// backend).
func (v *storyViewer) loadThumb(m model.Message) {
	md := m.Media
	if md == nil {
		return
	}
	gen := v.gen
	asked := false
	var load func(path string)
	ask := func() {
		asked = true
		v.tickets = append(v.tickets, mediaDownloadsFor(v.h).Thumbnail(m.ChatID, m.ID, load))
	}
	load = func(path string) {
		if gen != v.gen || path == "" {
			return
		}
		req := imageRequest{Path: path, W: storyThumbBox, H: storyThumbBox, Scale: 1, Fit: fitContain}
		v.tickets = append(v.tickets, mediaLoaderFor(v.h).Load(req, func(t cachedTexture, err error) {
			if gen != v.gen || v.fullShown {
				return
			}
			if err != nil || t.Tex == nil {
				if !asked {
					ask()
				}
				return
			}
			v.pic.SetPaintable(texPaintable(t.Tex))
		}))
	}
	if md.ThumbPath != "" {
		load(md.ThumbPath)
		return
	}
	ask()
}

func (v *storyViewer) cancelLoads() {
	for _, c := range v.tickets {
		c()
	}
	v.tickets = nil
}

// removeUpdates drops revoked updates: the shown one is skipped (the
// next shows), and the viewer closes when nothing is left after it.
func (v *storyViewer) removeUpdates(ids []string) {
	if v.closed {
		return
	}
	for i, g := range v.queue {
		g.Updates = slices.DeleteFunc(slices.Clone(g.Updates), func(m model.Message) bool { return slices.Contains(ids, m.ID) })
		v.queue[i] = g
	}
	ups := slices.Clone(v.g.Updates)
	current := false
	for i := len(ups) - 1; i >= 0; i-- {
		if !slices.Contains(ids, ups[i].ID) {
			continue
		}
		if i == v.p.Index() {
			current = true
		}
		ups = slices.Delete(ups, i, i+1)
		v.p.Remove(i)
	}
	if len(ups) == len(v.g.Updates) {
		return
	}
	v.g.Updates = ups
	switch {
	case v.p.Done():
		if !v.moveGroup(1) {
			v.close()
		}
	case current:
		v.showItem()
	default:
		v.navigation()
		v.bars.redraw()
	}
}

// key runs a keyboard action; it reports whether the key was used.
func (v *storyViewer) key(k storyKey) bool {
	switch k {
	case storyKeyClose:
		v.close()
	case storyKeyPrev:
		v.prev()
	case storyKeyNext:
		v.next()
	case storyKeyPause:
		v.togglePause()
	default:
		return false
	}
	return true
}

// clickAt handles a click on the stage (left third back, right third on).
func (v *storyViewer) clickAt(x, w float64) {
	switch storyZone(x, w) {
	case -1:
		v.prev()
	case 1:
		v.next()
	}
}

func (v *storyViewer) next() {
	if v.closed {
		return
	}
	v.p.Next()
	if v.p.Done() {
		if v.moveGroup(1) {
			return
		}
		v.close()
		return
	}
	v.showItem()
}

func (v *storyViewer) prev() {
	if v.closed {
		return
	}
	if v.p.Index() == 0 && v.moveGroup(-1) {
		return
	}
	i := v.p.Index()
	v.p.Prev()
	if v.p.Index() != i {
		v.showItem()
		return
	}
	v.last = v.now() // restarted: count from now
	if v.video != nil {
		v.video.Seek(0)
		v.sync()
	}
	v.bars.redraw()
}

func (v *storyViewer) togglePause() {
	if v.closed {
		return
	}
	v.p.SetPaused(!v.p.Paused())
	setClass(&v.root.Widget, "paused", v.p.Paused())
	v.sync()
}

// advance applies dt of running time.
func (v *storyViewer) advance(dt time.Duration) {
	if v.closed {
		return
	}
	i := v.p.Index()
	if !v.p.Tick(dt) {
		return
	}
	if v.p.Done() {
		if v.moveGroup(1) {
			return
		}
		v.close()
		return
	}
	if v.p.Index() != i {
		v.showItem()
		return
	}
	v.bars.redraw()
}

// onTick is the timer callback: the real time since the previous tick.
func (v *storyViewer) onTick() {
	now := v.now()
	dt := now.Sub(v.last)
	v.last = now
	v.advance(dt)
}

// sync keeps the timer iff the page is mapped and the player runs, and
// plays the video iff the page is mapped and not paused.
func (v *storyViewer) sync() {
	v.updatePlayback()
	v.syncVideo()
	want := !v.closed && v.mapped && v.p.Running()
	switch {
	case want && v.tick == 0:
		v.last = v.now()
		var id glib.SourceHandle
		id = glib.TimeoutAdd(uint(storyTick/time.Millisecond), func() bool {
			if v.tick != id {
				return false
			}
			v.ticks++
			v.inTick = true
			v.onTick()
			v.inTick = false
			return v.tick == id
		})
		v.tick = id
	case !want && v.tick != 0:
		id := v.tick
		v.tick = 0
		if !v.inTick { // the running callback returns false itself
			glib.SourceRemove(id)
		}
	}
}

func (v *storyViewer) syncVideo() {
	s := v.video
	if s == nil || v.replaced != nil {
		return
	}
	if !v.closed && v.mapped && !v.p.Paused() {
		if !s.Playing() && !s.Ended() {
			claimPlayback(s)
			s.Play()
		}
	} else if s.Playing() {
		s.Pause()
	}
}

// close closes the page (its OnClose tears the viewer down).
func (v *storyViewer) close() {
	if v.closed {
		return
	}
	v.h.ClosePage(storyViewerID)
	v.teardown() // no page host (tests): tear down directly
}

// teardown stops everything (timer, loads, video, spinner), lifts the
// focus trap and the window's key controller, and gives the focus back.
// The shown picture stays while the page fades out (clearPicture, the
// page's OnRemoved); a video's goes with its player, at once. Idempotent.
func (v *storyViewer) teardown() {
	if v.closed {
		return
	}
	v.closed = true
	v.gen++
	v.cancelLoads()
	v.releaseVideo()
	if !v.paged {
		v.clearPicture()
	}
	v.setSpinning(false)
	v.sync()
	v.untrap()
	if v.keys != nil {
		v.keysOn.RemoveController(v.keys)
		v.keys = nil
	}
	switch {
	case v.restore != nil:
		v.restore()
	case v.prevFocus != nil && v.prevFocus.Root() != nil && v.prevFocus.Mapped():
		v.prevFocus.GrabFocus()
	}
	if holder := hostExt(v.h, "m5.status.viewer", func() *storyViewerHolder { return &storyViewerHolder{} }); holder.v == v {
		holder.v = nil
	}
}

// clearPicture drops the shown picture (the page has faded out).
func (v *storyViewer) clearPicture() { v.pic.SetPaintable(nil) }

func paintStatusBackground(cr *cairo.Context, m model.Message) {
	if m.StatusStyle == nil || m.StatusStyle.Background == 0 {
		return
	}
	c := m.StatusStyle.Background
	cr.SetSourceRGB(float64((c>>16)&255)/255, float64((c>>8)&255)/255, float64(c&255)/255)
	cr.Paint()
}
