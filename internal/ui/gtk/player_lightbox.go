package gtkui

import (
	"log"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// The lightbox's inline player (Task 6's lightboxPlayer hook): a GtkVideo
// over one mediaStream. Videos claim playback (a playing lightbox video
// pauses a voice note and the other way round); GIFs play muted and
// looping and take a GIF budget slot when one is free (opening the
// lightbox is an explicit request, so a full budget does not stop it).
// Release (the lightbox moved on or closed) frees the stream and the slot.
// A stream error shows "Open externally", which goes through the
// executable guard.

func init() { lightboxPlayer = newLightboxPlayer }

// lightboxControlsH is the strip at the bottom of the video that holds
// GtkVideo's controls: clicks there never count as backdrop clicks.
const lightboxControlsH = 64

type lightboxPlayerView struct {
	h        *Host
	s        *mediaStream
	path     string
	gif      bool
	slot     bool
	released bool
	failed   bool
	hidden   bool                  // a GIF paused because it was not shown (unmapped, or the window suspended)
	suspend  coreglib.SignalHandle // notify::suspended on the window (GIFs; 0 = none)

	root  *gtk.Overlay
	video *gtk.Video
	open  *gtk.Button
}

// newLightboxPlayer plays path (gif: muted, looping); nil when the stream
// fails at once (the lightbox then opens the file externally).
func newLightboxPlayer(h *Host, path string, gif bool) lightboxVideo {
	s := newPlayerStream(path, gif, gif)
	if err := s.Error(); err != nil {
		log.Printf("lightbox player %s: %v", path, err)
		s.Release()
		return nil
	}
	p := &lightboxPlayerView{h: h, s: s, path: path, gif: gif}
	s.exclusive = !gif
	if gif {
		p.slot = gifBudget.Acquire()
	}
	p.video = gtk.NewVideo()
	if ms := s.MediaStream(); ms != nil {
		p.video.SetMediaStream(ms) // never a filename: that would open a second, unreleased stream
	}
	p.video.SetHExpand(true)
	p.video.SetVExpand(true)
	p.video.AddCSSClass("lightbox-player")
	p.open = newOpenExternallyButton(p.openExternally)
	p.open.SetHAlign(gtk.AlignCenter)
	p.open.SetVAlign(gtk.AlignCenter)

	p.root = gtk.NewOverlay()
	p.root.SetHExpand(true)
	p.root.SetVExpand(true)
	p.root.SetChild(p.video)
	p.root.AddOverlay(p.open)
	p.keepCaptionClear()

	// A click on the dark area around the picture closes the lightbox,
	// as on the picture stage (the slot covers the stage).
	click := gtk.NewGestureClick()
	click.SetPropagationPhase(gtk.PhaseCapture)
	click.ConnectPressed(func(n int, x, y float64) {
		if n != 1 || p.released || p.onPicture(x, y) {
			return
		}
		click.SetState(gtk.EventSequenceClaimed)
		if lb := lightboxSlotOf(h).cur; lb != nil {
			lb.close()
		}
	})
	p.root.AddController(click)

	s.OnChange(p.changed)
	if !gif {
		claimPlayback(s)
	} else {
		// A looping GIF nobody can see (the window hidden to the tray, the
		// lightbox page covered) would decode forever: it pauses while
		// unmapped and goes on when shown again. Videos pause through the
		// hide-pause startup and stay paused.
		p.root.ConnectUnmap(p.syncShown)
		p.root.ConnectMap(p.syncShown)
		if w := h.Window(); w != nil {
			p.suspend = w.NotifyProperty("suspended", p.syncShown)
		}
	}
	s.Play()
	return p
}

// syncShown pauses a playing GIF nobody can see (unmapped: hidden to the
// tray or covered; the window suspended: minimised where the compositor
// tells) and resumes one it paused when it is shown again.
func (p *lightboxPlayerView) syncShown() {
	if !p.gif || p.released || p.failed {
		return
	}
	shown := p.root.Mapped() && !windowSuspended(p.h)
	switch {
	case !shown && p.s.Playing():
		p.hidden = true
		p.s.Pause()
	case shown && p.hidden:
		p.hidden = false
		p.s.Play()
	}
}

// keepCaptionClear lifts the video above the lightbox caption so the
// caption never covers GtkVideo's controls.
func (p *lightboxPlayerView) keepCaptionClear() {
	lb := lightboxSlotOf(p.h).cur
	if lb == nil || lb.caption == nil || !lb.caption.Visible() {
		return
	}
	_, nat, _, _ := lb.caption.Measure(gtk.OrientationVertical, -1)
	p.video.SetMarginBottom(nat + lb.caption.MarginBottom() + 8)
}

// onPicture reports whether (x, y) (root coordinates) hits the video's
// picture or its controls strip.
func (p *lightboxPlayerView) onPicture(x, y float64) bool {
	w, h := float64(p.video.Width()), float64(p.video.Height())
	if w <= 0 || h <= 0 {
		return true
	}
	if y > h {
		return false // the caption area under the video
	}
	if y >= h-lightboxControlsH {
		return true
	}
	pw, ph := 0, 0
	if ms := p.s.MediaStream(); ms != nil {
		pb := gtk.BaseMediaStream(ms)
		pw, ph = pb.IntrinsicWidth(), pb.IntrinsicHeight()
	}
	if pw <= 0 || ph <= 0 {
		return true // no frame yet: the whole area counts
	}
	scale := min(w/float64(pw), h/float64(ph))
	dw, dh := float64(pw)*scale, float64(ph)*scale
	left, top := (w-dw)/2, (h-dh)/2
	return x >= left && x <= left+dw && y >= top && y <= top+dh
}

// Widget is what the lightbox shows.
func (p *lightboxPlayerView) Widget() gtk.Widgetter { return p.root }

// TogglePlay pauses, or plays (again from the start when it ended).
func (p *lightboxPlayerView) TogglePlay() {
	if p.released || p.failed {
		return
	}
	s := p.s
	if s.Playing() {
		s.Pause()
		return
	}
	if !p.gif {
		claimPlayback(s)
	}
	if s.Ended() {
		s.Seek(0)
	}
	s.Play()
}

// Release stops the video and frees the stream and the GIF slot.
func (p *lightboxPlayerView) Release() {
	if p.released {
		return
	}
	p.released = true
	if p.suspend != 0 {
		if w := p.h.Window(); w != nil {
			w.HandlerDisconnect(p.suspend)
		}
		p.suspend = 0
	}
	p.video.SetMediaStream(nil)
	p.s.Release()
	if p.slot {
		p.slot = false
		gifBudget.Release()
	}
}

// changed follows the stream: an error switches to "Open externally".
func (p *lightboxPlayerView) changed() {
	if p.released || p.failed {
		return
	}
	if err := p.s.Error(); err != nil {
		log.Printf("lightbox player %s: %v", p.path, err)
		p.failed = true
		p.video.SetMediaStream(nil)
		p.video.SetVisible(false)
		p.s.Release()
		if p.slot {
			p.slot = false
			gifBudget.Release()
		}
		p.open.SetVisible(true)
	}
}

// openExternally opens the file with the desktop's player, guarded.
func (p *lightboxPlayerView) openExternally() {
	if lb := lightboxSlotOf(p.h).cur; lb != nil && !lb.closed {
		lightboxLaunch(p.h, lb.chat, lb.msg, p.path)
	}
}
