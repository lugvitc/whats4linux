package gtkui

import (
	"errors"
	"time"

	"github.com/diamondburned/gotk4/pkg/core/glib"
)

// Screenshot actions of the lightbox (--show), on the "--fake m4"
// fixtures (the IDs are fake.M4ChatID and its messages; a test keeps them
// in step):
//
//	whats4linux --fake m4 --select 919800040001@s.whatsapp.net --show lightbox --screenshot out.png
//
// lightbox (M4MsgImage), lightbox-zoom (M4MsgImage at 2× centred),
// lightbox-portrait (M4MsgImagePortrait), lightbox-video (M4MsgVideo: its
// poster and play button; it never plays, so the shot is deterministic).
const (
	shotM4ChatID   = "919800040001@s.whatsapp.net"
	shotM4Image    = "m4-image"
	shotM4Portrait = "m4-image-portrait"
	shotM4Video    = "m4-video"
)

func registerLightboxShots() {
	for _, s := range []struct {
		name, msg string
		zoom      float64
	}{
		{"lightbox", shotM4Image, 1},
		{"lightbox-zoom", shotM4Image, 2},
		{"lightbox-portrait", shotM4Portrait, 1},
		{"lightbox-video", shotM4Video, 1},
	} {
		registerScreenshotAction(s.name, func(h *Host, done func(error)) {
			shotLightbox(h, shotM4ChatID, s.msg, s.zoom, done)
		})
	}
}

// shotLightbox opens msgID, waits until it settled, zooms (centred) and
// waits for the layout.
func shotLightbox(h *Host, chatID, msgID string, zoom float64, done func(error)) {
	prev := lightboxPlayer
	lightboxPlayer = nil // posters only: playback is not deterministic
	openLightboxByID(h, chatID, msgID, func(ok bool) {
		lightboxPlayer = prev
		if !ok {
			done(errors.New("lightbox: message " + msgID + " not found"))
			return
		}
		lb := lightboxSlotOf(h).cur
		zoomed := zoom == 1
		waitLightbox(lb, shotWait, func() bool {
			if !lb.settled() || lb.vw == 0 {
				return false
			}
			if !zoomed {
				zoomed = true
				lb.zoomCentre(zoom)
				return false
			}
			return true
		}, done)
	})
}

// waitLightbox polls ready every 50 ms (two consecutive true polls, so a
// layout queued in between is drawn); done gets an error after timeout
// or when the lightbox closes.
func waitLightbox(lb *lightbox, timeout time.Duration, ready func() bool, done func(error)) {
	deadline := time.Now().Add(timeout)
	streak := 0
	glib.TimeoutAdd(50, func() bool {
		switch {
		case lb == nil || lb.closed:
			done(errors.New("lightbox: closed before it settled"))
			return false
		case ready():
			if streak++; streak >= 2 {
				done(nil)
				return false
			}
			return true
		case time.Now().After(deadline):
			done(errors.New("lightbox: still loading after " + timeout.String()))
			return false
		}
		streak = 0
		return true
	})
}
