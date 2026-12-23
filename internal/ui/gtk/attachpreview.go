package gtkui

import (
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// The attachment preview card above the input row (React ChatInput.tsx
// ImagePreview / FilePreview): pictures show a thumbnail (max-h 160,
// decoded off the main thread by the media loader) with a red ✕ in the
// corner; other files show the file type icon, the name and
// "(size/1024).toFixed(2) KB" with a red ✕. WebP files get the "Send as
// sticker" / "Send as image" toggle. While sending, a spinner and
// "Sending…" replace the actions and the card is inert.

// Preview thumbnail box (React max-h-40; the width is the composer's).
const (
	attachThumbW = 320
	attachThumbH = 160
)

// attachPreview is the "attach.preview" composer accessory.
type attachPreview struct {
	h   *Host
	ctl *attachCtl

	root     *gtk.Box      // the card; hidden while nothing is staged
	card     *composerCard // slides the card in and out
	leaving  bool          // the remove button: the card slides away
	thumbBox *gtk.Overlay
	slot     *gtk.Box // sized to the fitted picture (the picture is not measured)
	picture  *gtk.Picture
	thumbX   *gtk.Button
	fileRow  *gtk.Box
	icon     *mediaIcon
	name     *gtk.Label
	size     *gtk.Label
	toggle   *gtk.Button // Send as sticker / Send as image
	asDoc    *gtk.Button // Send as document (after a refusal)
	remove   *gtk.Button
	busy     *gtk.Box
	spinner  *gtk.Spinner

	shown      string // path whose thumbnail is shown or loading
	thumbOK    bool   // the thumbnail decoded
	cancelLoad func()
}

// newAttachPreview builds the card and its controller for h.
func newAttachPreview(h *Host) ComposerAccessory {
	p := &attachPreview{h: h, cancelLoad: func() {}}
	p.ctl = newAttachCtl(h, hostAttachDeps(h))
	p.ctl.onChange = p.render
	p.ctl.preview = p

	p.root = gtk.NewBox(gtk.OrientationVertical, 4)
	p.root.AddCSSClass("attach-card")
	p.card = newComposerCard(p.root)
	p.card.onHidden = func() {
		if !p.card.open() {
			p.dropThumb() // kept while the card slid away
		}
	}

	p.picture = gtk.NewPicture()
	p.picture.AddCSSClass("attach-thumb")
	p.picture.SetContentFit(gtk.ContentFitContain)
	p.picture.SetCanShrink(true)
	p.picture.SetAlternativeText(i18n.T("Photo"))
	p.thumbX = attachRemoveButton(i18n.T("Remove file"))
	p.thumbX.AddCSSClass("attach-thumb-remove")
	p.thumbX.SetHAlign(gtk.AlignEnd)
	p.thumbX.SetVAlign(gtk.AlignStart)
	p.thumbX.ConnectClicked(p.onRemove)
	p.slot = gtk.NewBox(gtk.OrientationVertical, 0)
	p.thumbBox = gtk.NewOverlay()
	p.thumbBox.SetHAlign(gtk.AlignStart)
	p.thumbBox.SetChild(p.slot)
	p.thumbBox.AddOverlay(p.picture) // overlays are not measured: the slot sets the size
	p.thumbBox.AddOverlay(p.thumbX)

	p.icon = newMediaIcon(18, "attach-name")
	p.name = gtk.NewLabel("")
	p.name.AddCSSClass("attach-name")
	p.name.SetEllipsize(pango.EllipsizeMiddle)
	p.name.SetXAlign(0)
	p.name.SetHExpand(true)
	top := gtk.NewBox(gtk.OrientationHorizontal, 8)
	top.Append(p.icon.Box)
	top.Append(p.name)
	p.size = gtk.NewLabel("")
	p.size.AddCSSClass("attach-meta")
	p.size.SetXAlign(0)
	p.toggle = attachLinkButton(p.onToggle)
	p.asDoc = attachLinkButton(p.onAsDocument)
	p.asDoc.SetLabel(i18n.T("Send as document"))
	links := gtk.NewBox(gtk.OrientationHorizontal, 12)
	links.Append(p.toggle)
	links.Append(p.asDoc)
	meta := gtk.NewBox(gtk.OrientationVertical, 2)
	meta.SetHExpand(true)
	meta.Append(top)
	meta.Append(p.size)
	meta.Append(links)

	p.remove = attachRemoveButton(i18n.T("Remove file"))
	p.remove.SetVAlign(gtk.AlignCenter)
	p.remove.ConnectClicked(p.onRemove)

	p.spinner = gtk.NewSpinner()
	sending := gtk.NewLabel(i18n.T("Sending…"))
	sending.AddCSSClass("attach-meta")
	p.busy = gtk.NewBox(gtk.OrientationHorizontal, 6)
	p.busy.AddCSSClass("attach-busy")
	p.busy.SetVAlign(gtk.AlignCenter)
	p.busy.Append(p.spinner)
	p.busy.Append(sending)

	p.fileRow = gtk.NewBox(gtk.OrientationHorizontal, 8)
	p.fileRow.Append(meta)
	p.fileRow.Append(p.busy)
	p.fileRow.Append(p.remove)

	p.root.Append(p.thumbBox)
	p.root.Append(p.fileRow)
	p.render()
	return p
}

// attachRemoveButton is a red ✕ (React text-red-500 / bg-red-500).
func attachRemoveButton(tooltip string) *gtk.Button {
	b := gtk.NewButtonWithLabel("×")
	b.AddCSSClass("flat")
	b.AddCSSClass("attach-remove")
	b.SetTooltipText(tooltip)
	setAccessibleLabel(b, tooltip) // "×" alone reads as "multiplication sign"
	return b
}

// attachLinkButton is a small green text button (React text-green-600).
func attachLinkButton(f func()) *gtk.Button {
	b := gtk.NewButton()
	b.AddCSSClass("flat")
	b.AddCSSClass("attach-toggle")
	b.SetHAlign(gtk.AlignStart)
	b.ConnectClicked(f)
	return b
}

func (p *attachPreview) Root() gtk.Widgetter { return p.card.rev }

// SetChat follows the composer (leaving a chat drops its staged item).
func (p *attachPreview) SetChat(chat model.Chat) { p.ctl.SetChat(chat.ID) }

// onRemove drops the staged item; its card slides away (other ways out,
// a send or a chat switch, hide it at once).
func (p *attachPreview) onRemove() {
	p.leaving = true
	defer func() { p.leaving = false }()
	p.ctl.Remove(p.ctl.Open())
}

func (p *attachPreview) onToggle() {
	it, sending, _, ok := p.ctl.Staged(p.ctl.Open())
	if !ok || sending || !canToggleSticker(it.Att.Mime) {
		return
	}
	k := model.KindSticker
	if it.Att.Kind == model.KindSticker {
		k = model.KindImage
	}
	p.ctl.SetKind(p.ctl.Open(), k)
}

func (p *attachPreview) onAsDocument() { p.ctl.SetKind(p.ctl.Open(), model.KindDocument) }

// attachThumbSize fits a w×h device-pixel texture into the preview box
// (logical pixels, never upscaled).
func attachThumbSize(w, h, scale int) (int, int) {
	lw, lh := float64(max(w, 1))/float64(max(scale, 1)), float64(max(h, 1))/float64(max(scale, 1))
	f := min(1, attachThumbW/lw, attachThumbH/lh)
	return max(int(lw*f+0.5), 1), max(int(lh*f+0.5), 1)
}

// pictureKind: the card shows a thumbnail for these.
func pictureKind(k model.MessageKind) bool { return k == model.KindImage || k == model.KindSticker }

// render shows the open chat's staged item.
func (p *attachPreview) render() {
	it, sending, suggestDoc, ok := p.ctl.Staged(p.ctl.Open())
	p.spinner.SetSpinning(ok && sending)
	if !ok {
		p.card.hide(p.leaving) // the thumbnail goes once the card is hidden
		return
	}
	if !p.card.open() {
		p.card.show()
	}
	if !pictureKind(it.Att.Kind) || it.Att.Path != p.shown {
		p.dropThumb()
	}
	if pictureKind(it.Att.Kind) && p.shown == "" {
		p.loadThumb(it.Att.Path)
	}
	thumb := pictureKind(it.Att.Kind) && p.thumbOK
	p.thumbBox.SetVisible(thumb)
	p.thumbX.SetVisible(thumb && !sending)
	p.icon.show(it.Att.Kind)
	p.icon.SetVisible(!thumb)
	p.name.SetText(it.Name)
	p.size.SetText(formatKB(it.Size))
	switch {
	case canToggleSticker(it.Att.Mime) && it.Att.Kind == model.KindSticker:
		p.toggle.SetLabel(i18n.T("Send as image"))
		p.toggle.SetVisible(true)
	case canToggleSticker(it.Att.Mime) && it.Att.Kind == model.KindImage:
		p.toggle.SetLabel(i18n.T("Send as sticker"))
		p.toggle.SetVisible(true)
	default:
		p.toggle.SetVisible(false)
	}
	p.asDoc.SetVisible(suggestDoc && it.Att.Kind != model.KindDocument)
	p.remove.SetVisible(!thumb && !sending)
	p.busy.SetVisible(sending)
	p.toggle.SetSensitive(!sending)
	p.asDoc.SetSensitive(!sending)
	p.root.SetSensitive(true)
	if sending {
		p.root.AddCSSClass("sending")
	} else {
		p.root.RemoveCSSClass("sending")
	}
}

// dropThumb forgets the shown thumbnail.
func (p *attachPreview) dropThumb() {
	p.cancelLoad()
	p.cancelLoad = func() {}
	if p.shown != "" {
		p.picture.SetPaintable(nil)
	}
	p.shown, p.thumbOK = "", false
}

// loadThumb decodes path in the media loader's workers; a picture that
// cannot be decoded keeps the file row (icon, name, size).
func (p *attachPreview) loadThumb(path string) {
	p.shown = path
	scale := max(p.root.ScaleFactor(), 1)
	req := imageRequest{Path: path, W: attachThumbW, H: attachThumbH, Scale: scale, Fit: fitContain}
	p.cancelLoad = mediaLoaderFor(p.h).Load(req, func(t cachedTexture, err error) {
		if p.shown != path {
			return
		}
		if err != nil || t.Tex == nil {
			p.thumbOK = false
			return
		}
		p.picture.SetPaintable(texPaintable(t.Tex))
		w, h := attachThumbSize(t.W, t.H, scale)
		p.slot.SetSizeRequest(w, h)
		p.thumbOK = true
		p.render()
	})
}
