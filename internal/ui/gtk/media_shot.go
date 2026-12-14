package gtkui

import (
	"errors"
	"time"

	"github.com/diamondburned/gotk4/pkg/core/glib"
)

// The "media-ready" screenshot action waits (at most 5 s) until no decode
// or download is in flight and every visible media part shows its final
// picture:
//
//	whats4linux --fake m4 --select <M4ChatID> --show media-ready --screenshot out.png

const mediaReadyTimeout = 5 * time.Second

func init() { registerMediaShot() }

// registerMediaShot registers the screenshot action (init; tests call it
// after isolateExtensions).
func registerMediaShot() {
	registerScreenshotAction("media-ready", func(h *Host, done func(error)) {
		waitMediaReady(h, mediaReadyTimeout, done)
	})
}

// mediaReady reports whether h's media is settled.
func mediaReady(h *Host) bool {
	return mediaLoaderFor(h).Idle() && mediaDownloadsFor(h).Settled() && visiblePartsSettled(h)
}

// waitMediaReady polls every 50 ms; done gets an error after timeout. Two
// consecutive ready polls are required, so results posted in between
// (a decode finishing right after a download) are seen.
func waitMediaReady(h *Host, timeout time.Duration, done func(error)) {
	deadline := time.Now().Add(timeout)
	streak := 0
	glib.TimeoutAdd(50, func() bool {
		if mediaReady(h) {
			if streak++; streak >= 2 {
				done(nil)
				return false
			}
			return true
		}
		streak = 0
		if time.Now().After(deadline) {
			done(errors.New("media-ready: media still loading after " + timeout.String()))
			return false
		}
		return true
	})
}
