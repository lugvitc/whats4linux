package gtkui

import (
	"errors"
	"os"
	"path/filepath"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Opening the card and saving a copy are separate actions. The file type
// stays visible even when the middle of a long name is ellipsized.
var (
	docSheet    = iconDef{30, "M6 1H18L27 10V26Q27 29 24 29H6Q3 29 3 26V4Q3 1 6 1Z"}
	docFold     = iconDef{30, "M18 1L27 10H21Q18 10 18 7Z"}
	docDownload = iconDef{24, "M10.5 2Q10.5 1 12 1Q13.5 1 13.5 2V12L17 8.5L19 10.5L12 17.5L5 10.5L7 8.5L10.5 12ZM1 16H4V20H20V16H23V20Q23 23 20 23H4Q1 23 1 20Z"}
)

func init() { registerDocumentPart() }

// registerDocumentPart registers the document bubble part (init; tests
// call it after isolateExtensions).
func registerDocumentPart() {
	registerBubblePart(BubblePartSpec{
		ID: "media.document", Slot: SlotContent, Kinds: []model.MessageKind{model.KindDocument},
		Caption: CaptionBelow, BubbleClass: "photo", New: newDocumentPart,
	})
}

// docDisplayName is the name shown on the card: the document's name
// (last path element, control/format characters replaced so bidi tricks
// cannot disguise the extension), else "Document". Pure.
func docDisplayName(m model.Message) string {
	if s := sanitizeSaveName(lastPathElem(mediaFileName(m))); s != "" {
		return s
	}
	return i18n.T("Document")
}

// docMeta uses whole kilobytes for small documents. Keep the usual
// precision for larger files and leave out unknown fields.
func docMeta(md *model.Media, badge string) string {
	if badge == "FILE" {
		badge = ""
	}
	if md == nil || md.Size <= 0 {
		if badge != "" {
			return badge
		}
		return i18n.T("Document")
	}
	n := md.Size
	if n >= 1024 && n < 1<<20 {
		n = ((n + 512) / 1024) * 1024
	}
	if badge == "" {
		return view.FormatFileSize(n)
	}
	return badge + " · " + view.FormatFileSize(n)
}

// documentPart is one document card. Main thread only.
type documentPart struct {
	h *Host

	root                  *gtk.Box // the card
	preview               *gtk.Overlay
	picture               *gtk.Picture
	stopThumb, stopDecode func()
	badge                 *gtk.Label
	name                  *gtk.Label
	meta                  *gtk.Label
	button                *gtk.Button // save to Downloads (Remote and Ready)
	ov                    *mediaOverlay

	bound bool
	chat  model.Chat
	msg   model.Message
}

// docCardMinH is the document card's minimum height at 100% UI scale.
const docCardMinH = 66

func newDocumentPart(h *Host) BubblePart {
	p := &documentPart{h: h}
	p.root = newDocCardBox(0)
	p.root.SetOrientation(gtk.OrientationVertical)
	p.root.AddCSSClass("doc-card")
	p.root.SetOverflow(gtk.OverflowHidden)
	p.preview = gtk.NewOverlay()
	p.preview.SetVisible(false)
	p.picture = gtk.NewPicture()
	p.picture.SetContentFit(gtk.ContentFitCover)
	p.picture.SetCanShrink(true)
	p.picture.SetCanTarget(false)
	p.preview.AddOverlay(p.picture)
	p.preview.SetMeasureOverlay(p.picture, false)
	p.root.Append(p.preview)
	details := gtk.NewBox(gtk.OrientationHorizontal, 10)
	details.AddCSSClass("doc-details")
	p.root.Append(details)
	// The card follows the UI scale: at a fixed 330 px the larger text of
	// 150% left the file name 160 px ("Quarte…026.pdf"). It is made for
	// that width and cuts more of the file name in a chat too narrow for it.
	root := p.root
	followUIScale(root, func(percent int) {
		details.SetSizeRequest(-1, scaleSize(docCardMinH, percent))
		p.preview.SetSizeRequest(-1, scaleSize(100, percent))
		setDesignWidth(root, scaleSize(view.DocumentMinW, percent))
	})
	p.root.SetFocusable(true)

	badge := gtk.NewOverlay()
	badge.SetVAlign(gtk.AlignCenter)
	badge.SetChild(newIcon(docSheet, 30, "doc-badge"))
	badge.AddOverlay(newIcon(docFold, 30, "doc-badge-corner"))
	p.badge = gtk.NewLabel("")
	p.badge.SetCanTarget(false)
	p.badge.AddCSSClass("doc-badge-label")
	badge.AddOverlay(p.badge)
	details.Append(badge)

	text := gtk.NewBox(gtk.OrientationVertical, 2)
	text.SetHExpand(true)
	text.SetVAlign(gtk.AlignCenter)
	p.name = gtk.NewLabel("")
	p.name.AddCSSClass("doc-name")
	p.name.SetXAlign(0)
	p.name.SetEllipsize(pango.EllipsizeMiddle)
	p.name.SetSingleLineMode(true)
	p.meta = gtk.NewLabel("")
	p.meta.AddCSSClass("doc-meta")
	p.meta.SetXAlign(0)
	p.meta.SetEllipsize(pango.EllipsizeEnd)
	text.Append(p.name)
	text.Append(p.meta)
	details.Append(text)

	p.button = gtk.NewButton()
	p.button.SetChild(newIcon(docDownload, 24, "doc-button-icon"))
	p.button.AddCSSClass("doc-button")
	p.button.SetTooltipText(i18n.T("Download"))
	p.button.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel},
		[]coreglib.Value{*coreglib.NewValue(i18n.T("Download"))}) // icon-only
	p.button.SetVAlign(gtk.AlignCenter)
	p.button.ConnectClicked(p.save)
	p.ov = newMediaOverlay(p.download, p.cancel)
	action := gtk.NewBox(gtk.OrientationHorizontal, 0)
	action.AddCSSClass("doc-action")
	action.SetVAlign(gtk.AlignCenter)
	action.Append(p.button)
	action.Append(p.ov.Root())
	details.Append(action)

	click := gtk.NewGestureClick()
	click.SetButton(gdk.BUTTON_PRIMARY)
	click.ConnectReleased(func(n int, _, _ float64) {
		if n == 1 {
			p.activate()
		}
	})
	p.root.AddController(click)
	pointerCursor(p.root)
	keys := gtk.NewEventControllerKey()
	keys.ConnectKeyPressed(func(keyval, _ uint, state gdk.ModifierType) bool {
		if !activationKey(keyval, state) {
			return false
		}
		p.activate()
		return true
	})
	p.root.AddController(keys)
	return p
}

// Root is the card.
func (p *documentPart) Root() gtk.Widgetter { return p.root }

// Bind shows b.Msg; false without Media (placeholder text).
func (p *documentPart) sameBinding(prev, next BubbleBinding) bool {
	return prev.Host == next.Host &&
		prev.Chat.ID == next.Chat.ID &&
		prev.Msg.ID == next.Msg.ID &&
		prev.Msg.ChatID == next.Msg.ChatID &&
		prev.Msg.Kind == next.Msg.Kind &&
		prev.Msg.Deleted == next.Msg.Deleted &&
		prev.Msg.FileName == next.Msg.FileName &&
		prev.Msg.Text == next.Msg.Text &&
		prev.Msg.Media != nil && prev.Msg.Media == next.Msg.Media
}

func (p *documentPart) Bind(b BubbleBinding) bool {
	p.Unbind()
	md := b.Msg.Media
	if md == nil {
		return false
	}
	p.bound, p.chat, p.msg = true, b.Chat, b.Msg
	if p.chat.ID == "" {
		p.chat.ID = b.Msg.ChatID
	}
	name := docDisplayName(b.Msg)
	badge := view.DocBadge(name)
	if badge == "PDF" {
		p.root.AddCSSClass("doc-pdf")
	} else {
		p.root.RemoveCSSClass("doc-pdf")
	}
	if md.ThumbPath != "" || md.HasPreview {
		p.preview.SetVisible(true)
		if md.ThumbPath != "" {
			p.loadPreview(md.ThumbPath)
		} else {
			p.stopThumb = mediaDownloadsFor(p.h).Thumbnail(p.chat.ID, p.msg.ID, p.loadPreview)
		}
	}
	p.badge.SetText(badge)
	p.name.SetText(name)
	p.name.SetTooltipText(name)
	p.meta.SetText(docMeta(md, badge))
	p.root.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel},
		[]coreglib.Value{*coreglib.NewValue(i18n.Tf("Document %s, %s", name, p.meta.Text()))})
	p.ov.follow(uploadOf(p.h, p.msg.ID), p.showState)
	p.showState()
	trackDocPart(p.h, p, true)
	return true
}

// Only use the sender's embedded thumbnail or its cached copy. The document
// itself is never opened or downloaded to render a preview.
func (p *documentPart) loadPreview(path string) {
	if path == "" {
		p.preview.SetVisible(false)
		return
	}
	req := imageRequest{ChatID: p.chat.ID, Path: path, W: view.DocumentMinW, H: 100, Scale: max(p.picture.ScaleFactor(), 1), Fit: fitCover}
	p.stopDecode = mediaLoaderFor(p.h).Load(req, func(t cachedTexture, err error) {
		if err != nil || t.Tex == nil {
			p.preview.SetVisible(false)
			return
		}
		p.picture.SetPaintable(texPaintable(t.Tex))
	})
}

// showState shows the download or upload state: the save button while
// Remote or Ready, the spinner/ring (as large) during a transfer, retry
// after a failure, the expired label.
func (p *documentPart) showState() {
	md := p.media()
	ov, progress := p.ov.state(md)
	if ov == view.OverlayDownload {
		ov = view.OverlayNone // the card's own button downloads
	}
	p.ov.Set(ov, progress)
	can := mediaDownloadsFor(p.h).Available()
	p.button.SetVisible(can && !p.ov.uploading() && (md.State == model.MediaRemote || md.State == model.MediaReady))
}

// Unbind drops the message.
func (p *documentPart) Unbind() {
	if p.bound {
		trackDocPart(p.h, p, false)
	}
	if p.stopThumb != nil {
		p.stopThumb()
		p.stopThumb = nil
	}
	if p.stopDecode != nil {
		p.stopDecode()
		p.stopDecode = nil
	}
	p.picture.SetPaintable(nil)
	p.preview.SetVisible(false)
	p.ov.follow(nil, nil)
	p.bound, p.chat, p.msg = false, model.Chat{}, model.Message{}
}

func (p *documentPart) media() *model.Media {
	if !p.bound {
		return nil
	}
	return p.msg.Media
}

// save is the round button: save to Downloads (downloading first).
func (p *documentPart) save() {
	if p.media() != nil {
		saveMediaToDownloads(p.h, p.chat, p.msg)
	}
}

// download is the overlay's retry button.
func (p *documentPart) download() {
	md := p.media()
	if md == nil {
		return
	}
	d := mediaDownloadsFor(p.h)
	if md.State == model.MediaFailed {
		d.Retry(p.chat.ID, p.msg.ID)
		return
	}
	d.Start(p.chat.ID, p.msg.ID)
}

// cancel is a click on the spinner or ring.
func (p *documentPart) cancel() {
	if p.bound {
		mediaDownloadsFor(p.h).Cancel(p.chat.ID, p.msg.ID)
	}
}

// activate is a click (or Enter/Space) on the card: open a ready
// document; download a remote or failed one and open it once ready.
func (p *documentPart) activate() {
	md := p.media()
	if md == nil {
		return
	}
	switch md.State {
	case model.MediaReady:
		openDocument(p.h, p.chat, p.msg)
	case model.MediaRemote, model.MediaFailed:
		if md.State == model.MediaFailed {
			mediaDownloadsFor(p.h).Retry(p.chat.ID, p.msg.ID)
		}
		openWhenReady(p.h, p.chat, p.msg)
	}
}

// openWhenReady downloads msg's document and opens it when the download
// finishes, if its chat is still the open one (one shot; a cancel or an
// error drops it).
func openWhenReady(h *Host, chat model.Chat, msg model.Message) {
	mediaDownloadsFor(h).Fetch(chat.ID, msg.ID, func(got model.Media, err error) {
		if err != nil || got.State != model.MediaReady {
			return
		}
		if open, ok := h.OpenChat(); !ok || open.ID != chat.ID {
			return
		}
		m := msg
		if cur, ok := h.Message(chat.ID, msg.ID); ok {
			m = cur
		}
		md := got
		m.Media = &md
		openDocument(h, chat, m)
	})
}

// --- bound cards (screenshot action) ---

type docParts map[*documentPart]struct{}

func trackDocPart(h *Host, p *documentPart, bound bool) {
	parts := hostExt(h, "m4.doc.parts", func() docParts { return docParts{} })
	if bound {
		parts[p] = struct{}{}
	} else {
		delete(parts, p)
	}
}

// readyDocument is the newest bound ready document of the open chat.
func readyDocument(h *Host) (model.Chat, model.Message, bool) {
	var best *documentPart
	for p := range hostExt(h, "m4.doc.parts", func() docParts { return docParts{} }) {
		md := p.media()
		if md == nil || md.State != model.MediaReady {
			continue
		}
		if best == nil || p.msg.At.After(best.msg.At) || (p.msg.At.Equal(best.msg.At) && p.msg.ID < best.msg.ID) {
			best = p
		}
	}
	if best == nil {
		return model.Chat{}, model.Message{}, false
	}
	return best.chat, best.msg, true
}

// downloadToastShot is the "download-toast" screenshot action: it saves
// the newest ready document shown into a temporary folder (removed
// afterwards) and finishes once the "Downloaded: <name>" toast shows:
//
//	whats4linux --fake m4 --select <M4ChatID> --show download-toast --screenshot out.png
func downloadToastShot(h *Host, done func(error)) {
	chat, msg, ok := readyDocument(h)
	if !ok {
		done(errors.New("download-toast: no ready document on screen"))
		return
	}
	r, ok := newSaveRequest(h, chat, msg, downloadedToast)
	if !ok {
		done(errors.New("download-toast: the backend cannot save media"))
		return
	}
	post := hostPost(h)
	go func() { // file system work stays off the main thread
		dir, err := os.MkdirTemp("", "w4l-download-toast-")
		post(func() {
			if err != nil {
				done(err)
				return
			}
			r.s.dir = filepath.Clean(dir)
			r.after = func(err error) {
				r.s.dir = ""
				go os.RemoveAll(dir)
				done(err)
			}
			r.toDownloads()
		})
	}()
}
