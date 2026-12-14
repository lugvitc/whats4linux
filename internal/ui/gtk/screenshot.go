package gtkui

import (
	"fmt"
	"log"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

const (
	screenshotTicks   = 3
	screenshotSettle  = 250 // ms after the last tick
	screenshotTimeout = 20 * time.Second
)

// ready reports whether the UI reached the state the screenshot should show.
func (u *ui) ready() bool {
	switch u.opts.Page {
	case PageLogin:
		// The QR code must be on screen (or the chat list loaded) first.
		if !u.chatsLoaded && !u.gotQR {
			return false
		}
	case PageMain:
		if !u.chatsLoaded {
			return false
		}
	default:
		if !u.chatsLoaded && !u.gotQR {
			return false
		}
	}
	if u.opts.SelectChat != "" && (u.chatView.ChatID() != u.opts.SelectChat || !u.chatView.Loaded()) {
		return false
	}
	return u.showReady()
}

// showReady runs the Options.Show screenshot action once the base state
// is on screen and reports whether it has finished (done called).
func (u *ui) showReady() bool {
	if u.opts.Show == "" {
		return true
	}
	if !u.showStarted {
		u.showStarted = true
		fn := extensions.shots[u.opts.Show]
		if fn == nil {
			u.showDone, u.showErr = true, fmt.Errorf("unknown screenshot action %q", u.opts.Show)
			return true
		}
		once := false
		done := func(err error) {
			if once {
				return
			}
			once = true
			u.showDone, u.showErr = true, err
		}
		if !safeCall(fmt.Sprintf("screenshot action %q", u.opts.Show), func() { fn(u.c.host(), done) }) {
			done(fmt.Errorf("screenshot action %q panicked", u.opts.Show))
		}
	}
	return u.showDone
}

// startScreenshot waits for readiness, then 3 frame-clock ticks, then 250 ms,
// then captures and quits.
func (u *ui) startScreenshot() {
	deadline := time.Now().Add(screenshotTimeout)
	ticks := 0
	u.pages.AddTickCallback(func(gtk.Widgetter, gdk.FrameClocker) bool {
		if !u.ready() {
			if time.Now().After(deadline) {
				u.finishScreenshot(fmt.Errorf("timed out after %v waiting for the UI (page=%q select=%q)",
					screenshotTimeout, u.opts.Page, u.opts.SelectChat))
				return false
			}
			return true
		}
		if u.showErr != nil {
			u.finishScreenshot(fmt.Errorf("--show %s: %w", u.opts.Show, u.showErr))
			return false
		}
		ticks++
		if ticks < screenshotTicks {
			return true
		}
		coreglib.TimeoutAdd(screenshotSettle, func() {
			u.finishScreenshot(u.capture(u.opts.Screenshot))
		})
		return false
	})
}

func (u *ui) finishScreenshot(err error) {
	if err != nil {
		log.Printf("screenshot: %v", err)
		*u.exit = 1
	} else {
		log.Printf("screenshot: wrote %s", u.opts.Screenshot)
	}
	u.app.Quit()
}

// capture renders the window content (pages, full pages; the toast is
// hidden) to a Width×Height PNG.
//
// gotk4 (v0.3.1 and v0.4.x alike) wraps GskRenderNode (a non-GObject
// fundamental type) as a GObject, so Snapshot.ToNode()/Renderer.RenderTexture
// cannot be used from Go;
// the WidgetPaintable → snapshot → RenderTexture → SaveToPNG pipeline runs in C.
func (u *ui) capture(path string) error {
	return saveWidgetPNG(u.surface, u.opts.Width, u.opts.Height, path)
}
