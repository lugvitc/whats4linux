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
	return u.opts.SelectChat == "" || (u.chatView.ChatID() == u.opts.SelectChat && u.chatView.Loaded())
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

// capture renders the window content to a Width×Height PNG.
//
// gotk4 (v0.3.1 and v0.4.x alike) wraps GskRenderNode (a non-GObject
// fundamental type) as a GObject, so Snapshot.ToNode()/Renderer.RenderTexture
// cannot be used from Go;
// the WidgetPaintable → snapshot → RenderTexture → SaveToPNG pipeline runs in C.
func (u *ui) capture(path string) error {
	return saveWidgetPNG(u.pages, u.opts.Width, u.opts.Height, path)
}
