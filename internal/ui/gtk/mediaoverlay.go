package gtkui

import (
	"math"

	"github.com/diamondburned/gotk4/pkg/cairo"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Icons from MediaContent.tsx.
var (
	iconMediaDownload = iconDef{24, "M19 9h-4V3H9v6H5l7 7 7-7zM5 18v2h14v-2H5z"}
	// Material "refresh" (WhatsApp Web's retry arrow).
	iconMediaRetry = iconDef{24, "M17.65 6.35A7.958 7.958 0 0 0 12 4c-4.42 0-7.99 3.58-7.99 8s3.57 8 7.99 8c3.73 0 6.84-2.55 7.73-6h-2.08A5.99 5.99 0 0 1 12 18c-3.31 0-6-2.69-6-6s2.69-6 6-6c1.66 0 3.14.69 4.22 1.78L13 11h7V4l-2.35 2.35z"}
)

const progressRingSize = 44

// mediaOverlay shares a single cancel button and progress ring across
// transfers. Until progress arrives, only the arc rotates around the cross.
type mediaOverlay struct {
	root     *gtk.Box
	download *gtk.Button
	retry    *gtk.Button
	busy     *gtk.Button
	ring     *gtk.DrawingArea
	expired  *gtk.Label
	discard  *gtk.Button // beside retry for a file that was not sent (made on demand)

	job      *uploadJob // the message is a file on its way: shows that instead of a download
	changed  func()     // the job's state changed
	ov       view.MediaOverlay
	progress int
}

func newMediaOverlay(onDownload, onCancel func()) *mediaOverlay {
	o := &mediaOverlay{ov: -1}
	o.root = gtk.NewBox(gtk.OrientationHorizontal, 0)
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
	o.retry.ConnectClicked(func() {
		if o.job != nil {
			o.job.retry()
			return
		}
		callIf(onDownload)
	})

	o.ring = gtk.NewDrawingArea()
	o.ring.SetContentWidth(progressRingSize)
	o.ring.SetContentHeight(progressRingSize)
	o.ring.AddCSSClass("media-progress")
	o.ring.SetDrawFunc(func(da *gtk.DrawingArea, cr *cairo.Context, w, h int) {
		progress := o.progress
		if o.indeterminate() {
			progress = 25 // fixed-length arc while waiting for progress
		}
		drawProgressRing(cr, w, h, progress)
	})
	// The cross remains visible even while the server has not supplied a size.
	stack := gtk.NewOverlay()
	stack.SetChild(o.ring)
	stack.AddOverlay(newIcon(iconSidePanelClose, 20, "media-overlay-icon"))
	o.busy = gtk.NewButton()
	o.busy.SetChild(stack)
	o.busy.AddCSSClass("media-busy")
	o.busy.SetTooltipText(i18n.T("Cancel download"))
	o.busy.ConnectClicked(func() { // focusable: Enter/Space cancel too
		if o.job != nil {
			o.job.stop()
			return
		}
		callIf(onCancel)
	})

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

func (o *mediaOverlay) indeterminate() bool {
	return o.ov == view.OverlaySpinner || (o.ov == view.OverlayProgress && o.progress == 0)
}

// follow makes the overlay show how j is doing (nil: the download state
// again). changed renders it; the caller does so first.
func (o *mediaOverlay) follow(j *uploadJob, changed func()) {
	if o.job == j {
		return
	}
	if o.job != nil {
		delete(o.job.bound, o)
	}
	if j != nil {
		j.bound[o] = true
	}
	o.job, o.changed = j, changed
	o.ov = -1 // other labels
}

func (o *mediaOverlay) refresh() { callIf(o.changed) }

// state is what to show over md.
func (o *mediaOverlay) state(md *model.Media) (view.MediaOverlay, int) {
	if o.job != nil {
		return o.job.overlay()
	}
	return view.MediaOverlayOf(md)
}

// uploading reports that the ring or the buttons of a file on its way
// show; what else is in their place hides meanwhile.
func (o *mediaOverlay) uploading() bool { return o.job != nil && o.ov != view.OverlayNone }

// showDiscard shows the button that drops a file that was not sent.
func (o *mediaOverlay) showDiscard(show bool) {
	if o.discard == nil {
		if !show {
			return
		}
		o.discard = gtk.NewButton()
		o.discard.SetChild(newIcon(iconSidePanelClose, 24, "media-overlay-icon"))
		o.discard.AddCSSClass("media-overlay-button")
		o.discard.AddCSSClass("media-discard")
		label := i18n.T("Discard attachment")
		o.discard.SetTooltipText(label)
		setAccessibleLabel(o.discard, label)
		o.discard.ConnectClicked(func() {
			if o.job != nil {
				o.job.stop()
			}
		})
		o.root.Append(o.discard)
	}
	o.discard.SetVisible(show)
}

// Set shows the state; nothing changes when it is already shown.
func (o *mediaOverlay) Set(ov view.MediaOverlay, progress int) {
	if ov == o.ov && progress == o.progress {
		return
	}
	busy := ov == view.OverlayProgress || ov == view.OverlaySpinner
	o.ov, o.progress = ov, progress
	o.download.SetVisible(ov == view.OverlayDownload)
	o.retry.SetVisible(ov == view.OverlayRetry)
	o.busy.SetVisible(busy)
	setClass(&o.ring.Widget, "indeterminate", o.indeterminate())
	o.expired.SetVisible(ov == view.OverlayExpired)
	o.showDiscard(o.job != nil && ov == view.OverlayRetry)
	o.root.SetVisible(ov != view.OverlayNone)
	if busy {
		o.ring.QueueDraw()
	}
	// The focusable busy button carries the progress for screen readers.
	if ov == view.OverlayProgress && o.job != nil {
		label := i18n.Tf("Cancel upload, %d %%", progress)
		o.busy.SetTooltipText(label)
		setAccessibleLabel(o.busy, label)
		setAccessibleValue(o.ring, progress, label)
		return
	}
	if label := busyLabel(ov, progress); label != "" {
		setAccessibleLabel(o.busy, label)
		if ov == view.OverlayProgress {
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

func drawProgressRing(cr *cairo.Context, w, h, progress int) {
	cx, cy := float64(w)/2, float64(h)/2
	r := math.Min(cx, cy)
	cr.SetLineWidth(3)
	cr.SetSourceRGBA(1, 1, 1, 0.3)
	cr.Arc(cx, cy, r-5, 0, 2*math.Pi)
	cr.Stroke()
	cr.SetSourceRGBA(1, 1, 1, 1)
	start := -math.Pi / 2
	cr.Arc(cx, cy, r-5, start, start+2*math.Pi*float64(clampInt(progress, 0, 100))/100)
	cr.Stroke()
}
