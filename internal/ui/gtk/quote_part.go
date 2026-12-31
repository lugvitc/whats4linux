package gtkui

import (
	"github.com/diamondburned/gotk4/pkg/cairo"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Quote widgets (React QuotedMessage.tsx): a box with a 4 px left border
// in the quote's accent, the sender line (accent colour, fixed 16 px
// height so resolving a name never moves the bubble), the snippet on at
// most two lines, and a 48 px thumbnail on the right for quoted media.

const (
	quoteAccentWidth     = 4
	quoteThumbSize       = 48
	quoteMaxChars        = 60
	stickerQuoteMaxChars = 36
)

// quoteView is the quote box shared by the bubble part and the reply bar.
type quoteView struct {
	h       *Host
	box     *gtk.Box // the rounded quote box (accent, text column, thumbnail)
	accent  *gtk.DrawingArea
	name    *gtk.Label
	snippet *gtk.Label
	media   *mediaIcon
	thumb   *gtk.Picture

	color      string // accent shown now ("#RRGGBB")
	attrsColor string // foreground color applied to v.name attributes now
	thumbPath  string // thumbnail shown or loading; "" = none
	cancel     func() // pending thumbnail load
}

func newQuoteView(h *Host) *quoteView {
	v := &quoteView{h: h, color: view.QuoteSelfColor}
	v.box = gtk.NewBox(gtk.OrientationHorizontal, 0)
	v.box.AddCSSClass("quote-box")
	v.box.SetOverflow(gtk.OverflowHidden)

	v.accent = gtk.NewDrawingArea()
	v.accent.AddCSSClass("quote-accent")
	v.accent.SetContentWidth(quoteAccentWidth)
	v.accent.SetCanTarget(false)
	v.accent.SetDrawFunc(func(_ *gtk.DrawingArea, cr *cairo.Context, w, hh int) {
		r, g, b := hexRGB(v.color)
		cr.SetSourceRGB(r, g, b)
		cr.Rectangle(0, 0, float64(w), float64(hh))
		cr.Fill()
	})
	v.box.Append(v.accent)

	col := gtk.NewBox(gtk.OrientationVertical, 0)
	col.AddCSSClass("quote-body")
	col.SetHExpand(true)
	v.name = gtk.NewLabel("")
	v.name.AddCSSClass("quote-name")
	v.name.SetXAlign(0)
	v.name.SetEllipsize(pango.EllipsizeEnd)
	v.name.SetSingleLineMode(true)
	col.Append(v.name)
	v.snippet = gtk.NewLabel("")
	v.snippet.AddCSSClass("quote-snippet")
	v.snippet.SetXAlign(0)
	v.snippet.SetWrap(true)
	v.snippet.SetWrapMode(pango.WrapWordChar)
	v.snippet.SetLines(2)
	v.snippet.SetEllipsize(pango.EllipsizeEnd)
	v.snippet.SetMaxWidthChars(quoteMaxChars)
	v.media = newMediaIcon(15, "quote-snippet")
	col.Append(mediaLine(v.media, v.snippet))
	v.box.Append(col)

	v.thumb = gtk.NewPicture()
	v.thumb.AddCSSClass("quote-thumb")
	v.thumb.SetContentFit(gtk.ContentFitCover)
	v.thumb.SetCanShrink(true)
	v.thumb.SetSizeRequest(quoteThumbSize, quoteThumbSize)
	v.thumb.SetVAlign(gtk.AlignCenter)
	v.thumb.SetVisible(false)
	v.box.Append(v.thumb)
	return v
}

// show renders q (a value copy; the shared *model.Quote is never kept);
// dark picks the mention colour.
func (v *quoteView) show(q model.Quote, dark bool) {
	var name view.NameFunc
	if v.h != nil {
		name = v.h.Name
	}
	c := quoteAccent(q, dark)
	if c != v.color {
		v.color = c
		v.accent.QueueDraw()
	}
	if label := replyLabel(q, name); v.name.Text() != label {
		v.name.SetText(label)
	}
	if c != v.attrsColor {
		v.attrsColor = c
		attrs := pango.NewAttrList()
		attrs.Insert(pango.NewAttrForeground(rgb16(c)))
		v.name.SetAttributes(attrs)
	}
	text, spans := quotePreview(quoteSnippetRich(q, name))
	text = v.media.snippet(q.Kind, q.Text, text)
	setRichText(v.snippet, text, spans, textStyle{dark: dark, noHyphens: true})
	v.showThumb(q.ThumbPath)
}

// showThumb shows the thumbnail at path ("" hides it); it is decoded off
// the main thread (the media loader) and hidden when that fails.
func (v *quoteView) showThumb(path string) {
	if path == v.thumbPath {
		return
	}
	v.dropThumb()
	v.thumbPath = path
	if path == "" {
		return
	}
	v.thumb.SetVisible(true)
	scale := max(v.thumb.ScaleFactor(), 1)
	chat, _ := v.h.OpenChat()
	req := imageRequest{ChatID: chat.ID, Path: path, W: quoteThumbSize, H: quoteThumbSize, Scale: scale, Fit: fitCover}
	v.cancel = mediaLoaderFor(v.h).Load(req, func(t cachedTexture, err error) {
		v.cancel = nil
		if err != nil || t.Tex == nil {
			v.thumb.SetVisible(false)
			return
		}
		v.thumb.SetPaintable(texPaintable(t.Tex))
	})
}

// dropThumb cancels a pending load and clears the thumbnail.
func (v *quoteView) dropThumb() {
	if v.cancel != nil {
		v.cancel()
		v.cancel = nil
	}
	v.thumbPath = ""
	v.thumb.SetPaintable(nil)
	v.thumb.SetVisible(false)
}

// quotePart is the "quote" bubble part: the quote of a reply as a button
// (click / Enter / Space jumps to the original).
type quotePart struct {
	h      *Host
	root   *gtk.Button
	view   *quoteView
	chatID string
	q      model.Quote // value copy of the bound message's quote
	bound  bool
}

func newQuotePart(h *Host) BubblePart {
	p := &quotePart{h: h, view: newQuoteView(h)}
	p.root = gtk.NewButton()
	p.root.AddCSSClass("quote")
	p.root.SetChild(p.view.box)
	p.root.SetHAlign(gtk.AlignFill)
	p.root.ConnectClicked(p.activate)
	return p
}

func (p *quotePart) Root() gtk.Widgetter { return p.root }

func (p *quotePart) sameBinding(prev, next BubbleBinding) bool {
	return prev.Host == next.Host &&
		prev.Chat.ID == next.Chat.ID &&
		prev.Msg.ChatID == next.Msg.ChatID &&
		prev.Msg.Kind == next.Msg.Kind &&
		prev.Msg.Deleted == next.Msg.Deleted &&
		prev.Dark == next.Dark &&
		prev.Names == next.Names &&
		prev.Msg.Quote != nil && prev.Msg.Quote == next.Msg.Quote
}

// Bind shows m.Quote; a message without one hides the part.
func (p *quotePart) Bind(b BubbleBinding) bool {
	if b.Msg.Quote == nil {
		p.Unbind()
		return false
	}
	p.q, p.chatID, p.bound = *b.Msg.Quote, b.Chat.ID, true
	if p.chatID == "" {
		p.chatID = b.Msg.ChatID
	}
	// A sticker has no caption to size the bubble. Keep the quote close
	// to a media card's width and reset the limit when the row is reused.
	limit := quoteMaxChars
	if b.Msg.Kind == model.KindSticker {
		limit = stickerQuoteMaxChars
	}
	p.view.snippet.SetMaxWidthChars(limit)
	p.view.show(p.q, b.Dark)
	p.root.SetTooltipText("")
	return true
}

// Unbind drops the quote and a pending thumbnail load.
func (p *quotePart) Unbind() {
	p.bound, p.chatID, p.q = false, "", model.Quote{}
	p.view.dropThumb()
}

// activate jumps to the quoted message.
func (p *quotePart) activate() {
	if p.bound {
		jumpToQuote(p.h, p.chatID, p.q)
	}
}
