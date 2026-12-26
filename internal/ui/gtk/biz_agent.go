package gtkui

import (
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
)

const (
	bizAgentOnboardingURL = "https://wa.me/biz-agents-onboarding?referral=web-qr-handoff"
	bizAgentDisplayURL    = "wa.me/biz-agents-onboarding"
	bizAgentHelpURL       = "https://faq.whatsapp.com/"
	bizAgentQRSize        = 220
)

// newBizAgentPage builds the Meta Business Agent onboarding screen matching
// WhatsApp Web's biz-ai-onboarding-send-link-banner view.
func newBizAgentPage(h *Host) gtk.Widgetter {
	root := gtk.NewBox(gtk.OrientationVertical, 0)
	root.AddCSSClass("biz-page")
	root.AddCSSClass("biz-agent-page")
	root.SetHExpand(true)
	root.SetVExpand(true)

	header := gtk.NewBox(gtk.OrientationVertical, 2)
	header.AddCSSClass("biz-page-header")
	hTitle := gtk.NewLabel(i18n.T("Meta Business Agent"))
	hTitle.AddCSSClass("biz-page-title")
	hTitle.SetXAlign(0)
	header.Append(hTitle)
	hSub := gtk.NewLabel(i18n.T("AI agent that replies to customers"))
	hSub.AddCSSClass("biz-page-subtitle")
	hSub.SetXAlign(0)
	header.Append(hSub)
	root.Append(header)

	scroll := gtk.NewScrolledWindow()
	scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	scroll.SetHExpand(true)
	scroll.SetVExpand(true)
	scroll.AddCSSClass("biz-page-scroll")

	outer := gtk.NewBox(gtk.OrientationVertical, 0)
	outer.AddCSSClass("biz-agent-wrap")
	outer.SetHExpand(true)
	outer.SetVExpand(true)
	outer.SetVAlign(gtk.AlignCenter)
	outer.SetHAlign(gtk.AlignCenter)

	card := gtk.NewBox(gtk.OrientationVertical, 16)
	card.AddCSSClass("biz-card")
	card.AddCSSClass("biz-agent-card")
	card.SetHAlign(gtk.AlignCenter)
	card.SetSizeRequest(440, -1)

	// Header icon badge
	badge := gtk.NewBox(gtk.OrientationHorizontal, 0)
	badge.AddCSSClass("biz-empty-icon")
	badge.SetHAlign(gtk.AlignCenter)
	badge.SetVAlign(gtk.AlignCenter)
	badge.Append(newIcon(iconSettingsChat, 28, "biz-hero-svg"))
	card.Append(badge)

	// Title
	title := gtk.NewLabel(i18n.T("Get an AI agent that helps you respond faster"))
	title.AddCSSClass("biz-page-title")
	title.SetWrap(true)
	title.SetJustify(gtk.JustifyCenter)
	title.SetMaxWidthChars(36)
	card.Append(title)

	// Subtitle + Need help? link
	subBox := gtk.NewBox(gtk.OrientationVertical, 4)
	subBox.SetHAlign(gtk.AlignCenter)

	sub := gtk.NewLabel(i18n.T("Scan the QR code or send a link to get started and set up your AI agent from your primary device."))
	sub.AddCSSClass("biz-page-subtitle")
	sub.SetWrap(true)
	sub.SetJustify(gtk.JustifyCenter)
	sub.SetMaxWidthChars(44)
	subBox.Append(sub)

	helpBtn := gtk.NewButtonWithLabel(i18n.T("Need help?"))
	helpBtn.AddCSSClass("biz-btn-link")
	helpBtn.SetHAlign(gtk.AlignCenter)
	helpBtn.SetCursorFromName("pointer")
	helpBtn.ConnectClicked(func() {
		openLinkFn(bizAgentHelpURL)
	})
	subBox.Append(helpBtn)
	card.Append(subBox)

	// QR frame (uses repo's skip2/go-qrcode helper qrPNG)
	qrFrame := gtk.NewBox(gtk.OrientationVertical, 10)
	qrFrame.AddCSSClass("biz-qr-frame")
	qrFrame.SetHAlign(gtk.AlignCenter)

	if data, err := qrPNG(bizAgentOnboardingURL, bizAgentQRSize); err == nil {
		if tex, err := gdk.NewTextureFromBytes(glib.NewBytes(data)); err == nil {
			img := gtk.NewImage()
			img.AddCSSClass("biz-qr-image")
			img.SetPixelSize(bizAgentQRSize)
			img.SetSizeRequest(bizAgentQRSize, bizAgentQRSize)
			img.SetFromPaintable(tex)
			setAccessibleLabel(img, i18n.T("QR code to set up Meta Business Agent"))
			qrFrame.Append(img)
		} else {
			qrFrame.Append(newBizAgentQRPlaceholder())
		}
	} else {
		qrFrame.Append(newBizAgentQRPlaceholder())
	}

	urlRow := gtk.NewBox(gtk.OrientationHorizontal, 8)
	urlRow.AddCSSClass("biz-qr-url-row")
	urlRow.SetHAlign(gtk.AlignCenter)

	urlLbl := gtk.NewLabel(bizAgentDisplayURL)
	urlLbl.AddCSSClass("biz-qr-url")
	mouseSelectable(urlLbl)
	urlRow.Append(urlLbl)

	copyBtn := gtk.NewButtonWithLabel(i18n.T("Copy link"))
	copyBtn.AddCSSClass("biz-btn-secondary")
	copyBtn.SetCursorFromName("pointer")
	urlRow.Append(copyBtn)

	qrFrame.Append(urlRow)
	card.Append(qrFrame)

	// Divider "or"
	dividerRow := gtk.NewBox(gtk.OrientationHorizontal, 12)
	dividerRow.AddCSSClass("biz-divider-row")
	dividerRow.SetHAlign(gtk.AlignFill)

	leftSep := gtk.NewSeparator(gtk.OrientationHorizontal)
	leftSep.SetHExpand(true)
	leftSep.SetVAlign(gtk.AlignCenter)
	orLbl := gtk.NewLabel(i18n.T("or"))
	orLbl.AddCSSClass("biz-muted")
	rightSep := gtk.NewSeparator(gtk.OrientationHorizontal)
	rightSep.SetHExpand(true)
	rightSep.SetVAlign(gtk.AlignCenter)

	dividerRow.Append(leftSep)
	dividerRow.Append(orLbl)
	dividerRow.Append(rightSep)
	card.Append(dividerRow)

	// Send to phone CTA
	sendBtn := gtk.NewButtonWithLabel(i18n.T("Send to phone"))
	sendBtn.AddCSSClass("biz-btn-primary")
	sendBtn.SetHAlign(gtk.AlignCenter)
	sendBtn.SetCursorFromName("pointer")
	card.Append(sendBtn)

	// Inline confirmation label
	confirmLbl := gtk.NewLabel("")
	confirmLbl.AddCSSClass("biz-muted")
	confirmLbl.SetJustify(gtk.JustifyCenter)
	confirmLbl.SetWrap(true)
	confirmLbl.SetVisible(false)
	card.Append(confirmLbl)

	copyHandoff := func(source *gtk.Button, msg string) {
		gtk.BaseWidget(source).Clipboard().SetText(bizAgentOnboardingURL)
		confirmLbl.SetText(msg)
		confirmLbl.SetVisible(true)
		if h != nil {
			h.Toast(msg)
		}
	}

	copyBtn.ConnectClicked(func() {
		copyHandoff(copyBtn, i18n.T("Link copied to clipboard."))
	})

	sendBtn.ConnectClicked(func() {
		copyHandoff(sendBtn, i18n.T("Setup link copied — open it on your primary phone to continue."))
		openLinkFn(bizAgentOnboardingURL)
	})

	// Footer note
	footer := gtk.NewLabel(i18n.T("You may need to log back in after setup is complete."))
	footer.AddCSSClass("biz-muted")
	footer.SetWrap(true)
	footer.SetJustify(gtk.JustifyCenter)
	footer.SetMaxWidthChars(44)
	card.Append(footer)

	outer.Append(card)
	scroll.SetChild(outer)
	root.Append(scroll)
	return root
}

func newBizAgentQRPlaceholder() gtk.Widgetter {
	box := gtk.NewBox(gtk.OrientationVertical, 8)
	box.AddCSSClass("biz-qr-placeholder")
	box.SetSizeRequest(bizAgentQRSize, bizAgentQRSize)
	box.SetHAlign(gtk.AlignCenter)
	box.SetVAlign(gtk.AlignCenter)

	box.Append(newIcon(iconSettingsDots, 36, "biz-muted-icon"))
	lbl := gtk.NewLabel(i18n.T("QR preview unavailable"))
	lbl.AddCSSClass("biz-page-subtitle")
	lbl.SetJustify(gtk.JustifyCenter)
	box.Append(lbl)
	return box
}
