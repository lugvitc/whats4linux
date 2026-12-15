package gtkui

import (
	"math"

	"github.com/diamondburned/gotk4/pkg/cairo"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Icons from MediaContent.tsx.
var (
	iconMediaDownload = iconDef{24, "M19 9h-4V3H9v6H5l7 7 7-7zM5 18v2h14v-2H5z"}
	// Material "refresh" (WhatsApp Web's retry arrow).
	iconMediaRetry = iconDef{24, "M17.65 6.35A7.958 7.958 0 0 0 12 4c-4.42 0-7.99 3.58-7.99 8s3.57 8 7.99 8c3.73 0 6.84-2.55 7.73-6h-2.08A5.99 5.99 0 0 1 12 18c-3.31 0-6-2.69-6-6s2.69-6 6-6c1.66 0 3.14.69 4.22 1.78L13 11h7V4l-2.35 2.35z"}
)

const progressRingSize = 44

// mediaOverlay draws the download state on top of media: the download
// button (React's 24 px arrow in a black/50 circle), a GtkSpinner that
// only spins while shown, a progress ring (redrawn only when the value
// changes), a retry button and the "Media expired" label. A click on the
// download or retry button calls onDownload; on the spinner or the ring
// onCancel.
type mediaOverlay struct {
	root     *gtk.Box
	download *gtk.Button
	retry    *gtk.Button
	busy     *gtk.Button // spinner or ring; activating it cancels
	spinner  *gtk.Spinner
	ring     *gtk.DrawingArea
	expired  *gtk.Label

	upload   bool // use upload labels on the shared progress control
	ov       view.MediaOverlay
	progress int
}

func newMediaOverlay(onDownload, onCancel func()) *mediaOverlay {
	o := &mediaOverlay{ov: -1}
	o.root = gtk.NewBox(gtk.OrientationVertical, 0)
	o.root.AddCSSClass("media-overlay")
	o.root.SetHAlign(gtk.AlignCenter)
	o.root.SetVAlign(gtk.AlignCenter)

	o.download = gtk.NewButton()
	o.download.SetChild(newIcon(iconMediaDownload, 24, "media-overlay-icon"))
	o.download.AddCSSClass("media-overlay-button")
	o.download.SetTooltipText(i18n.T("Download"))
	o.download.ConnectClicked(func() { callIf(onDownload) })

	o.retry = gtk.NewButton()
	o.retry.SetChild(newIcon(iconMediaRetry, 24, "media-overlay-icon"))
	o.retry.AddCSSClass("media-overlay-button")
	o.retry.AddCSSClass("media-retry")
	o.retry.SetTooltipText(i18n.T("Retry"))
	o.retry.ConnectClicked(func() { callIf(onDownload) })

	o.spinner = gtk.NewSpinner()
	o.spinner.SetSizeRequest(progressRingSize, progressRingSize)
	o.ring = gtk.NewDrawingArea()
	o.ring.SetContentWidth(progressRingSize)
	o.ring.SetContentHeight(progressRingSize)
	o.ring.AddCSSClass("media-progress")
	o.ring.SetDrawFunc(func(da *gtk.DrawingArea, cr *cairo.Context, w, h int) {
		drawProgressRing(cr, w, h, o.progress)
	})
	// The cross remains visible even while the server has not supplied a size.
	stack := gtk.NewOverlay()
	stack.SetChild(o.ring)
	o.spinner.SetCanTarget(false)
	stack.AddOverlay(o.spinner)
	o.busy = gtk.NewButton()
	o.busy.SetChild(stack)
	o.busy.AddCSSClass("media-busy")
	o.busy.SetTooltipText(i18n.T("Cancel download"))
	o.busy.ConnectClicked(func() { callIf(onCancel) }) // focusable: Enter/Space cancel too

	o.expired = gtk.NewLabel(i18n.T("Media expired"))
	o.expired.AddCSSClass("media-expired")

	for _, w := range []gtk.Widgetter{o.download, o.retry, o.busy, o.expired} {
		gtk.BaseWidget(w).SetVisible(false)
		o.root.Append(w)
	}
	o.root.SetVisible(false)
	return o
}

func callIf(f func()) {
	if f != nil {
		f()
	}
}

// Root is the overlay widget.
func (o *mediaOverlay) Root() gtk.Widgetter { return o.root }

// Set shows the state; nothing changes when it is already shown.
func (o *mediaOverlay) Set(ov view.MediaOverlay, progress int) {
	if ov == o.ov && progress == o.progress {
		return
	}
	redraw := (ov == view.OverlayProgress || ov == view.OverlaySpinner) && progress != o.progress
	o.ov, o.progress = ov, progress
	o.download.SetVisible(ov == view.OverlayDownload)
	o.retry.SetVisible(ov == view.OverlayRetry)
	o.busy.SetVisible(ov == view.OverlaySpinner || ov == view.OverlayProgress)
	o.spinner.SetVisible(ov == view.OverlaySpinner)
	o.spinner.SetSpinning(ov == view.OverlaySpinner) // no animation while hidden
	o.ring.SetVisible(ov == view.OverlayProgress || ov == view.OverlaySpinner)
	o.expired.SetVisible(ov == view.OverlayExpired)
	o.root.SetVisible(ov != view.OverlayNone)
	if redraw {
		o.ring.QueueDraw()
	}
	// The focusable busy button carries the progress for screen readers.
	if ov == view.OverlayProgress && o.upload {
		label := i18n.Tf("Cancel upload, %d %%", progress)
		o.busy.SetTooltipText(label)
		setAccessibleLabel(o.busy, label)
		setAccessibleValue(o.ring, progress, label)
		return
	}
	if label := busyLabel(ov, progress); label != "" {
		setAccessibleLabel(o.busy, label)
		if redraw {
			setAccessibleValue(o.ring, progress, i18n.Tf("Downloading, %d %%", progress))
		}
	}
}

// busyLabel is the busy button's accessible label ("" when not busy).
func busyLabel(ov view.MediaOverlay, progress int) string {
	switch ov {
	case view.OverlayProgress:
		return i18n.Tf("Cancel download, %d %%", progress)
	case view.OverlaySpinner:
		return i18n.T("Cancel download")
	}
	return ""
}

// drawProgressRing paints a white arc for progress (0..100) over a dark
// disc, with a cancel cross in the middle (WhatsApp Web).
func drawProgressRing(cr *cairo.Context, w, h, progress int) {
	cx, cy := float64(w)/2, float64(h)/2
	r := math.Min(cx, cy)
	cr.SetSourceRGBA(0, 0, 0, 0.5)
	cr.Arc(cx, cy, r, 0, 2*math.Pi)
	cr.Fill()
	cr.SetLineWidth(3)
	cr.SetSourceRGBA(1, 1, 1, 0.3)
	cr.Arc(cx, cy, r-5, 0, 2*math.Pi)
	cr.Stroke()
	cr.SetSourceRGBA(1, 1, 1, 1)
	start := -math.Pi / 2
	cr.Arc(cx, cy, r-5, start, start+2*math.Pi*float64(clampInt(progress, 0, 100))/100)
	cr.Stroke()
	cr.SetLineWidth(2)
	d := r / 4
	cr.MoveTo(cx-d, cy-d)
	cr.LineTo(cx+d, cy+d)
	cr.MoveTo(cx+d, cy-d)
	cr.LineTo(cx-d, cy+d)
	cr.Stroke()
}
