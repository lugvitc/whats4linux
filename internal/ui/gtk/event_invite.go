package gtkui

import (
	"math"

	"github.com/diamondburned/gotk4/pkg/cairo"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/lugvitc/whats4linux/internal/i18n"
)

// Invitations have no guest list or reply controls on linked devices.
func showEventPhonePrompt(h *Host) {
	card := gtk.NewBox(gtk.OrientationVertical, 0)
	card.AddCSSClass("event-phone")
	card.SetSizeRequest(280, -1)
	art := gtk.NewDrawingArea()
	art.SetContentWidth(72)
	art.SetContentHeight(66)
	art.SetHAlign(gtk.AlignCenter)
	art.SetDrawFunc(func(_ *gtk.DrawingArea, cr *cairo.Context, _, _ int) {
		cr.SetLineWidth(1.5)
		outline := func() {
			cr.SetSourceRGB(.05, .12, .11)
			cr.Stroke()
		}
		path := func(d string) {
			ops, err := parseSVGPath(d)
			if err == nil {
				tracePath(cr, ops)
			}
		}
		path("M1 5Q1 1 5 1H33Q37 1 37 5V61Q37 65 33 65H5Q1 65 1 61Z")
		cr.SetSourceRGB(.14, .83, .4)
		cr.FillPreserve()
		outline()
		path("M4 8H34V58H4ZM13 62H24")
		outline()
		cr.Arc(47, 34, 24, 0, 2*math.Pi)
		cr.SetSourceRGB(.89, 1, .86)
		cr.FillPreserve()
		outline()
		cr.Arc(47, 34, 19, 0, 2*math.Pi)
		outline()
		path("M36 34Q34 32 37 30Q39 28 41 30L46 35L55 26Q57 24 59 26Q62 28 60 30L48 42Q46 44 44 42Z")
		cr.SetSourceRGB(1, 1, 1)
		cr.FillPreserve()
		outline()
	})
	card.Append(art)
	center := func(text, class string) {
		label := eventLabel(text, class)
		label.SetXAlign(.5)
		label.SetJustify(gtk.JustifyCenter)
		card.Append(label)
	}
	center(i18n.T("Open on your primary phone"), "event-phone-title")
	center(i18n.T("To view or respond to this event, use WhatsApp on your primary phone."), "event-muted")
	var modal *pollModal
	ok := eventAction(i18n.T("Got it"), "event-phone-ok", func() { modal.close() })
	card.Append(ok)
	if modal = pollShowModal(h, "event-phone-modal", card, nil); modal != nil {
		ok.GrabFocus()
	}
}
