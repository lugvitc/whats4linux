package gtkui

import (
	"fmt"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Progress goes directly to bound widgets, without rebinding the row,
// decoding the preview again, or changing scroll position.
type uploadPart struct {
	root         *gtk.Box
	frame        *gtk.Overlay
	pic          *gtk.Picture
	name, status *gtk.Label
	heading      *gtk.Box
	icon         *mediaIcon
	remove       *gtk.Button
	overlay      *mediaOverlay
	job          *uploadJob
	cancel       func()
	hasPreview   bool
}

func newUploadPart(_ *Host) BubblePart {
	p := &uploadPart{root: gtk.NewBox(gtk.OrientationVertical, 4), frame: gtk.NewOverlay(), pic: gtk.NewPicture()}
	p.name = gtk.NewLabel("")
	p.name.SetEllipsize(pango.EllipsizeMiddle)
	p.name.SetMaxWidthChars(32)
	p.name.SetVAlign(gtk.AlignStart)
	p.heading = gtk.NewBox(gtk.OrientationHorizontal, 4)
	p.heading.SetHAlign(gtk.AlignCenter)
	p.heading.SetVAlign(gtk.AlignStart)
	p.icon = newMediaIcon(16, "")
	p.heading.Append(p.icon.Box)
	p.heading.Append(p.name)
	p.frame.SetChild(p.heading)
	p.frame.AddCSSClass("media-placeholder")
	p.frame.AddCSSClass("media-frame")
	p.frame.SetOverflow(gtk.OverflowHidden)
	p.pic.SetContentFit(gtk.ContentFitContain)
	p.pic.SetCanShrink(true)
	p.frame.AddOverlay(p.pic)
	stop := func() {
		if p.job != nil {
			p.job.stop()
		}
	}
	p.overlay = newMediaOverlay(func() {
		if p.job != nil {
			p.job.retry()
		}
	}, stop)
	p.overlay.upload = true
	p.frame.AddOverlay(p.overlay.Root())
	p.root.Append(p.frame)
	row := gtk.NewBox(gtk.OrientationHorizontal, 6)
	p.status = gtk.NewLabel("")
	p.status.SetHExpand(true)
	p.status.AddCSSClass("bubble-meta")
	row.Append(p.status)
	p.remove = attachRemoveButton(i18n.T("Discard attachment"))
	p.remove.ConnectClicked(stop)
	row.Append(p.remove)
	p.root.Append(row)
	return p
}

func (p *uploadPart) Root() gtk.Widgetter { return p.root }

func (p *uploadPart) Bind(b BubbleBinding) bool {
	p.Unbind()
	if b.Host == nil || b.Host.chat == nil {
		return false
	}
	for _, j := range b.Host.chat.ctl.uploads {
		if j.msg.ID != b.Msg.ID {
			continue
		}
		p.job = j
		j.bound[p] = true
		it := j.item
		p.name.SetText(it.Name)
		p.icon.show(it.Att.Kind)
		p.heading.SetVisible(true)
		p.pic.SetAlternativeText(it.Name)
		h := 88
		if pictureKind(it.Att.Kind) || it.Att.Kind == model.KindVideo {
			h = 196
		}
		p.frame.SetSizeRequest(300, h)
		if pictureKind(it.Att.Kind) && j.preview.Pix == nil {
			req := imageRequest{ChatID: j.msg.ChatID, Path: it.Att.Path, W: 300, H: h, Scale: max(1, p.frame.ScaleFactor()), Fit: fitContain}
			p.cancel = mediaLoaderFor(b.Host).Load(req, func(t cachedTexture, err error) {
				if p.job == j && !p.hasPreview && err == nil && t.Tex != nil {
					p.pic.SetPaintable(texPaintable(t.Tex))
					p.heading.SetVisible(false)
				}
			})
		}
		p.render()
		return true
	}
	return false
}

func (p *uploadPart) render() {
	j := p.job
	if !p.hasPreview && j.preview.Pix != nil {
		p.pic.SetPaintable(texPaintable(memoryTexture(j.preview)))
		p.hasPreview = true
		p.heading.SetVisible(false)
	}
	failed := j.msg.Status == model.StatusFailed
	p.remove.SetVisible(failed)
	size := formatKB(j.item.Size)
	switch {
	case failed:
		p.status.SetText(i18n.T("Not sent"))
		p.overlay.Set(view.OverlayRetry, 0)
	case j.remoteID != "":
		p.status.SetText(i18n.T("Sending…"))
		p.overlay.Set(view.OverlayNone, 0)
	default:
		p.status.SetText(fmt.Sprintf("%d %%  ·  %s", j.progress, size))
		p.overlay.Set(view.OverlayProgress, j.progress)
	}
}

func (p *uploadPart) Unbind() {
	if p.job != nil {
		delete(p.job.bound, p)
		p.job = nil
	}
	if p.cancel != nil {
		p.cancel()
		p.cancel = nil
	}
	p.pic.SetPaintable(nil)
	p.hasPreview = false
}
