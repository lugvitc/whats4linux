package gtkui

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
)

const (
	bizBroadcastMaxRecipients = 2000
	bizBroadcastRateINR       = 0.80 // illustrative per-recipient estimate
	bizBroadcastTaxRate       = 0.18

	bizBroadcastTermsURL = "https://www.whatsapp.com/legal/business-policy/"
	bizBroadcastHelpURL  = "https://faq.whatsapp.com/"
)

// newBizBroadcastsPage builds the Business broadcasts right-pane page,
// matching WhatsApp Web's biz-broadcasts-home-v2 empty state and the
// biz-broadcast-new-broadcast-drawer composer view.
func newBizBroadcastsPage(h *Host) gtk.Widgetter {
	root := gtk.NewBox(gtk.OrientationVertical, 0)
	root.AddCSSClass("biz-page")
	root.AddCSSClass("biz-broadcasts-page")
	root.SetHExpand(true)
	root.SetVExpand(true)

	stack := gtk.NewStack()
	stack.SetTransitionType(gtk.StackTransitionTypeSlideLeftRight)
	stack.SetTransitionDuration(180)
	stack.SetHExpand(true)
	stack.SetVExpand(true)
	root.Append(stack)

	var openComposer func(pickMedia bool)
	home := buildBizBroadcastsHome(h, func(pickMedia bool) {
		if openComposer != nil {
			openComposer(pickMedia)
		}
	})
	stack.AddNamed(home, "home")

	composer, triggerMedia := buildBizBroadcastsComposer(h, func() {
		stack.SetVisibleChildName("home")
	})
	stack.AddNamed(composer, "compose")

	openComposer = func(pickMedia bool) {
		stack.SetVisibleChildName("compose")
		if pickMedia && triggerMedia != nil {
			triggerMedia()
		}
	}

	stack.SetVisibleChildName("home")
	return root
}

func buildBizBroadcastsHome(h *Host, onCreate func(pickMedia bool)) gtk.Widgetter {
	page := gtk.NewBox(gtk.OrientationVertical, 0)
	page.SetHExpand(true)
	page.SetVExpand(true)

	// Header ("Business broadcasts" + overflow menu)
	header := gtk.NewBox(gtk.OrientationHorizontal, 12)
	header.AddCSSClass("biz-page-header")
	title := gtk.NewLabel(i18n.T("Business broadcasts"))
	title.AddCSSClass("biz-page-title")
	title.SetXAlign(0)
	title.SetHExpand(true)
	header.Append(title)

	menuBtn := gtk.NewMenuButton()
	menuBtn.AddCSSClass("biz-icon-btn")
	menuBtn.SetTooltipText(i18n.T("More options"))
	menuBtn.SetChild(newIcon(iconMenu, headerIconSize, ""))

	pop := gtk.NewPopover()
	popBox := gtk.NewBox(gtk.OrientationVertical, 2)
	popBox.AddCSSClass("biz-menu-list")

	termsItem := gtk.NewButtonWithLabel(i18n.T("Meta Business Terms"))
	termsItem.AddCSSClass("biz-menu-item")
	termsItem.ConnectClicked(func() {
		pop.Popdown()
		openLinkFn(bizBroadcastTermsURL)
	})
	popBox.Append(termsItem)

	helpItem := gtk.NewButtonWithLabel(i18n.T("Help centre"))
	helpItem.AddCSSClass("biz-menu-item")
	helpItem.ConnectClicked(func() {
		pop.Popdown()
		openLinkFn(bizBroadcastHelpURL)
	})
	popBox.Append(helpItem)

	pop.SetChild(popBox)
	menuBtn.SetPopover(pop)
	header.Append(menuBtn)
	page.Append(header)

	// Centered empty-state card
	scroll := gtk.NewScrolledWindow()
	scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	scroll.SetVExpand(true)
	scroll.SetHExpand(true)

	center := gtk.NewBox(gtk.OrientationVertical, 0)
	center.SetHAlign(gtk.AlignCenter)
	center.SetVAlign(gtk.AlignCenter)
	center.SetMarginTop(32)
	center.SetMarginBottom(32)
	center.SetMarginStart(24)
	center.SetMarginEnd(24)

	card := gtk.NewBox(gtk.OrientationVertical, 16)
	card.AddCSSClass("biz-card")
	card.AddCSSClass("biz-empty-card")
	card.SetHAlign(gtk.AlignCenter)

	// Sample preview message bubble
	preview := gtk.NewBox(gtk.OrientationVertical, 8)
	preview.AddCSSClass("biz-preview-card")
	preview.AddCSSClass("biz-preview-bubble")
	preview.SetHAlign(gtk.AlignCenter)

	previewTitle := gtk.NewLabel(i18n.T("Weekend special offer"))
	previewTitle.AddCSSClass("biz-preview-title")
	previewTitle.SetXAlign(0)
	preview.Append(previewTitle)

	previewBody := gtk.NewLabel(i18n.T("Enjoy 20% off our newest collection through Sunday. Tap below to browse."))
	previewBody.AddCSSClass("biz-preview-body")
	previewBody.SetXAlign(0)
	previewBody.SetWrap(true)
	previewBody.SetMaxWidthChars(34)
	preview.Append(previewBody)

	cta := gtk.NewButtonWithLabel(i18n.T("Visit website"))
	cta.AddCSSClass("biz-preview-cta")
	cta.SetCanFocus(false)
	cta.SetSensitive(false)
	preview.Append(cta)

	card.Append(preview)

	heading := gtk.NewLabel(i18n.T("Create your first broadcast"))
	heading.AddCSSClass("biz-empty-title")
	heading.SetJustify(gtk.JustifyCenter)
	heading.SetWrap(true)
	card.Append(heading)

	subtitle := gtk.NewLabel(i18n.T("Announce a new product, service, offer or update to multiple customers at once."))
	subtitle.AddCSSClass("biz-empty-subtitle")
	subtitle.SetJustify(gtk.JustifyCenter)
	subtitle.SetWrap(true)
	subtitle.SetMaxWidthChars(46)
	card.Append(subtitle)

	btnRow := gtk.NewBox(gtk.OrientationHorizontal, 12)
	btnRow.SetHAlign(gtk.AlignCenter)
	btnRow.SetMarginTop(8)

	mediaBtn := gtk.NewButtonWithLabel(i18n.T("Create from media"))
	mediaBtn.AddCSSClass("biz-btn-secondary")
	mediaBtn.ConnectClicked(func() { onCreate(true) })
	btnRow.Append(mediaBtn)

	ownBtn := gtk.NewButtonWithLabel(i18n.T("Create your own"))
	ownBtn.AddCSSClass("biz-btn-primary")
	ownBtn.ConnectClicked(func() { onCreate(false) })
	btnRow.Append(ownBtn)

	card.Append(btnRow)
	center.Append(card)
	scroll.SetChild(center)
	page.Append(scroll)

	return page
}

func buildBizBroadcastsComposer(h *Host, onBack func()) (gtk.Widgetter, func()) {
	page := gtk.NewBox(gtk.OrientationVertical, 0)
	page.SetHExpand(true)
	page.SetVExpand(true)

	// State
	var recipientCount int
	var audienceLabelText string
	var attachmentName string

	// Header with Back button
	header := gtk.NewBox(gtk.OrientationHorizontal, 8)
	header.AddCSSClass("biz-page-header")

	backBtn := gtk.NewButton()
	backBtn.AddCSSClass("biz-icon-btn")
	backBtn.SetTooltipText(i18n.T("Back"))
	backBtn.SetChild(newIcon(iconGoBack, backIconSize, ""))
	backBtn.ConnectClicked(func() {
		if onBack != nil {
			onBack()
		}
	})
	header.Append(backBtn)

	title := gtk.NewLabel(i18n.T("Create broadcast"))
	title.AddCSSClass("biz-page-title")
	title.SetXAlign(0)
	title.SetHExpand(true)
	header.Append(title)
	page.Append(header)

	// Scrollable two-column content
	scroll := gtk.NewScrolledWindow()
	scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	scroll.SetVExpand(true)
	scroll.SetHExpand(true)

	columns := gtk.NewBox(gtk.OrientationHorizontal, 20)
	columns.AddCSSClass("biz-columns")
	columns.SetMarginTop(20)
	columns.SetMarginBottom(20)
	columns.SetMarginStart(24)
	columns.SetMarginEnd(24)
	columns.SetHExpand(true)

	leftCol := gtk.NewBox(gtk.OrientationVertical, 16)
	leftCol.AddCSSClass("biz-col-left")
	leftCol.SetHExpand(true)

	rightCol := gtk.NewBox(gtk.OrientationVertical, 16)
	rightCol.AddCSSClass("biz-col-right")
	rightCol.SetSizeRequest(300, -1)

	// Forward declarations for live updater
	var msgBuf *gtk.TextBuffer
	var ctaLabelEntry *gtk.Entry
	var ctaURLEntry *gtk.Entry
	var previewAttachLabel *gtk.Label
	var previewBodyLabel *gtk.Label
	var previewCTABtn *gtk.Button
	var recipientsVal *gtk.Label
	var costVal *gtk.Label
	var taxVal *gtk.Label
	var totalVal *gtk.Label
	var sendBtn *gtk.Button
	var audienceStatus *gtk.Label
	var attachStatus *gtk.Label
	var attachClearBtn *gtk.Button

	updateAll := func() {
		text := ""
		if msgBuf != nil {
			text = strings.TrimSpace(msgBuf.Text(msgBuf.StartIter(), msgBuf.EndIter(), false))
		}
		if text == "" {
			previewBodyLabel.SetText(i18n.T("Your message will appear here"))
			previewBodyLabel.AddCSSClass("biz-muted")
		} else {
			previewBodyLabel.SetText(text)
			previewBodyLabel.RemoveCSSClass("biz-muted")
		}

		if attachmentName != "" {
			previewAttachLabel.SetText(i18n.Tf("Attachment: %s", attachmentName))
			previewAttachLabel.SetVisible(true)
			attachStatus.SetText(attachmentName)
			attachClearBtn.SetVisible(true)
		} else {
			previewAttachLabel.SetVisible(false)
			attachStatus.SetText(i18n.T("No file selected"))
			attachClearBtn.SetVisible(false)
		}

		ctaText := strings.TrimSpace(ctaLabelEntry.Text())
		if ctaText != "" {
			previewCTABtn.SetLabel(ctaText)
			previewCTABtn.SetVisible(true)
		} else {
			previewCTABtn.SetVisible(false)
		}

		if recipientCount > 0 {
			if audienceLabelText != "" {
				audienceStatus.SetText(fmt.Sprintf("%s (%d)", audienceLabelText, recipientCount))
			} else {
				audienceStatus.SetText(i18n.Tf("%d recipients selected", recipientCount))
			}
		} else {
			audienceStatus.SetText(i18n.T("No audience selected"))
		}

		cost := float64(recipientCount) * bizBroadcastRateINR
		tax := cost * bizBroadcastTaxRate
		total := cost + tax

		recipientsVal.SetText(fmt.Sprintf("%d of %d", recipientCount, bizBroadcastMaxRecipients))
		if recipientCount == 0 {
			costVal.SetText("0")
			taxVal.SetText("0")
		} else {
			costVal.SetText(fmt.Sprintf("₹ %.2f", cost))
			taxVal.SetText(fmt.Sprintf("₹ %.2f", tax))
		}
		totalVal.SetText(fmt.Sprintf("₹ %.2f", total))

		sendBtn.SetSensitive(recipientCount > 0 && text != "")
	}

	// File picker helper for attachment
	pickAttachment := func() {
		d := gtk.NewFileDialog()
		d.SetModal(true)
		d.SetTitle(i18n.T("Choose attachment"))
		f := gtk.NewFileFilter()
		f.SetName(i18n.T("Images, videos & PDFs"))
		f.AddMIMEType("image/*")
		f.AddMIMEType("video/*")
		f.AddMIMEType("application/pdf")
		store := gio.NewListStore(gtk.GTypeFileFilter)
		store.Append(f.Object)
		d.SetFilters(store)
		d.SetDefaultFilter(f)
		if h == nil {
			return
		}
		d.Open(context.Background(), h.Window(), func(res gio.AsyncResulter) {
			file, err := d.OpenFinish(res)
			if err != nil || file == nil {
				return
			}
			if p := file.Path(); p != "" {
				attachmentName = filepath.Base(p)
			} else if bn := file.Basename(); bn != "" {
				attachmentName = bn
			}
			updateAll()
		})
	}

	// --- Left column: Audience ---
	audCard := newBizCard(i18n.T("Audience"), i18n.T("Choose who will receive this broadcast."))
	audRow := gtk.NewBox(gtk.OrientationHorizontal, 10)
	audBtn := gtk.NewMenuButton()
	audBtn.AddCSSClass("biz-btn-secondary")
	audBtn.SetLabel(i18n.T("Choose audience"))

	audPop := gtk.NewPopover()
	audPopBox := gtk.NewBox(gtk.OrientationVertical, 2)
	audPopBox.AddCSSClass("biz-menu-list")

	addAudOption := func(label string, count int) {
		b := gtk.NewButtonWithLabel(label)
		b.AddCSSClass("biz-menu-item")
		b.ConnectClicked(func() {
			audPop.Popdown()
			audienceLabelText = label
			recipientCount = count
			updateAll()
		})
		audPopBox.Append(b)
	}
	addAudOption(i18n.T("Recent customers (sample)"), 120)
	addAudOption(i18n.T("All opted-in contacts (sample)"), 450)

	uploadAudBtn := gtk.NewButtonWithLabel(i18n.T("Import CSV/VCF list…"))
	uploadAudBtn.AddCSSClass("biz-menu-item")
	uploadAudBtn.ConnectClicked(func() {
		audPop.Popdown()
		d := gtk.NewFileDialog()
		d.SetModal(true)
		d.SetTitle(i18n.T("Import broadcast audience"))
		if h == nil {
			return
		}
		d.Open(context.Background(), h.Window(), func(res gio.AsyncResulter) {
			file, err := d.OpenFinish(res)
			if err != nil || file == nil {
				return
			}
			p := file.Path()
			if p == "" {
				return
			}
			go func() {
				count := countBizAudienceFile(p)
				if count > bizBroadcastMaxRecipients {
					count = bizBroadcastMaxRecipients
				}
				h.Context().Post(func() {
					audienceLabelText = filepath.Base(p)
					recipientCount = count
					updateAll()
				})
			}()
		})
	})
	audPopBox.Append(uploadAudBtn)

	clearAudBtn := gtk.NewButtonWithLabel(i18n.T("Clear audience"))
	clearAudBtn.AddCSSClass("biz-menu-item")
	clearAudBtn.ConnectClicked(func() {
		audPop.Popdown()
		audienceLabelText = ""
		recipientCount = 0
		updateAll()
	})
	audPopBox.Append(clearAudBtn)

	audPop.SetChild(audPopBox)
	audBtn.SetPopover(audPop)
	audRow.Append(audBtn)

	audienceStatus = gtk.NewLabel(i18n.T("No audience selected"))
	audienceStatus.AddCSSClass("biz-card-subtitle")
	audienceStatus.SetVAlign(gtk.AlignCenter)
	audienceStatus.SetEllipsize(pango.EllipsizeEnd)
	audienceStatus.SetHExpand(true)
	audienceStatus.SetXAlign(0)
	audRow.Append(audienceStatus)
	audCard.Append(audRow)
	leftCol.Append(audCard)

	// --- Left column: Message ---
	msgCard := newBizCard(i18n.T("Message"), i18n.T("Write the text your customers will receive."))
	msgView := gtk.NewTextView()
	msgView.AddCSSClass("biz-text-input")
	msgView.SetWrapMode(gtk.WrapWordChar)
	msgView.SetAcceptsTab(false)
	msgBuf = msgView.Buffer()
	msgBuf.ConnectChanged(updateAll)

	msgScroll := gtk.NewScrolledWindow()
	msgScroll.AddCSSClass("biz-text-scroll")
	msgScroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	msgScroll.SetSizeRequest(-1, 110)
	msgScroll.SetChild(msgView)
	msgCard.Append(msgScroll)
	leftCol.Append(msgCard)

	// --- Left column: Attachment (Optional) ---
	attCard := newBizCard(i18n.T("Attachment"), i18n.T("Optional — add an image, video or PDF."))
	attRow := gtk.NewBox(gtk.OrientationHorizontal, 10)
	attPickBtn := gtk.NewButtonWithLabel(i18n.T("Choose file"))
	attPickBtn.AddCSSClass("biz-btn-secondary")
	attPickBtn.ConnectClicked(pickAttachment)
	attRow.Append(attPickBtn)

	attachStatus = gtk.NewLabel(i18n.T("No file selected"))
	attachStatus.AddCSSClass("biz-card-subtitle")
	attachStatus.SetXAlign(0)
	attachStatus.SetHExpand(true)
	attachStatus.SetEllipsize(pango.EllipsizeEnd)
	attRow.Append(attachStatus)

	attachClearBtn = gtk.NewButtonWithLabel(i18n.T("Remove"))
	attachClearBtn.AddCSSClass("biz-btn-link")
	attachClearBtn.SetVisible(false)
	attachClearBtn.ConnectClicked(func() {
		attachmentName = ""
		updateAll()
	})
	attRow.Append(attachClearBtn)
	attCard.Append(attRow)
	leftCol.Append(attCard)

	// --- Left column: Button (Optional) ---
	btnCard := newBizCard(i18n.T("Button"), i18n.T("Optional — add a call-to-action button."))
	ctaLabelEntry = gtk.NewEntry()
	ctaLabelEntry.AddCSSClass("biz-entry")
	ctaLabelEntry.SetPlaceholderText(i18n.T("Button label (e.g. Visit website)"))
	ctaLabelEntry.ConnectChanged(updateAll)
	btnCard.Append(ctaLabelEntry)

	ctaURLEntry = gtk.NewEntry()
	ctaURLEntry.AddCSSClass("biz-entry")
	ctaURLEntry.SetPlaceholderText(i18n.T("https://example.com"))
	btnCard.Append(ctaURLEntry)
	leftCol.Append(btnCard)

	// --- Left column: Details ---
	detailsCard := newBizCard(i18n.T("Details"), "")
	payNote := gtk.NewLabel(i18n.T("Add a payment method on your primary device in WhatsApp Business to send paid broadcasts."))
	payNote.AddCSSClass("biz-card-subtitle")
	payNote.SetXAlign(0)
	payNote.SetWrap(true)
	detailsCard.Append(payNote)
	leftCol.Append(detailsCard)

	// --- Right column: Preview ---
	previewCard := newBizCard(i18n.T("Preview"), "")
	bubble := gtk.NewBox(gtk.OrientationVertical, 8)
	bubble.AddCSSClass("biz-preview-card")
	bubble.AddCSSClass("biz-preview-bubble")

	previewAttachLabel = gtk.NewLabel("")
	previewAttachLabel.AddCSSClass("biz-preview-media-pill")
	previewAttachLabel.SetXAlign(0)
	previewAttachLabel.SetEllipsize(pango.EllipsizeEnd)
	previewAttachLabel.SetVisible(false)
	bubble.Append(previewAttachLabel)

	previewBodyLabel = gtk.NewLabel(i18n.T("Your message will appear here"))
	previewBodyLabel.AddCSSClass("biz-preview-body")
	previewBodyLabel.AddCSSClass("biz-muted")
	previewBodyLabel.SetXAlign(0)
	previewBodyLabel.SetWrap(true)
	previewBodyLabel.SetMaxWidthChars(32)
	bubble.Append(previewBodyLabel)

	previewCTABtn = gtk.NewButtonWithLabel("")
	previewCTABtn.AddCSSClass("biz-preview-cta")
	previewCTABtn.SetCanFocus(false)
	previewCTABtn.SetSensitive(false)
	previewCTABtn.SetVisible(false)
	bubble.Append(previewCTABtn)

	previewCard.Append(bubble)
	rightCol.Append(previewCard)

	// --- Right column: Summary ---
	summaryCard := newBizCard(i18n.T("Summary"), "")
	recipientsVal = appendBizSummaryRow(summaryCard, i18n.T("Total recipients"), fmt.Sprintf("0 of %d", bizBroadcastMaxRecipients), false)
	costVal = appendBizSummaryRow(summaryCard, i18n.T("Estimated cost"), "0", false)
	taxVal = appendBizSummaryRow(summaryCard, i18n.T("Estimated tax"), "0", false)
	totalVal = appendBizSummaryRow(summaryCard, i18n.T("Estimated total"), "₹ 0.00", true)

	termsNote := gtk.NewButtonWithLabel(i18n.T("Meta Business Terms apply"))
	termsNote.AddCSSClass("biz-btn-link")
	termsNote.SetHAlign(gtk.AlignStart)
	termsNote.ConnectClicked(func() { openLinkFn(bizBroadcastTermsURL) })
	summaryCard.Append(termsNote)
	rightCol.Append(summaryCard)

	columns.Append(leftCol)
	columns.Append(rightCol)
	scroll.SetChild(columns)
	page.Append(scroll)

	// Footer bar
	footer := gtk.NewBox(gtk.OrientationHorizontal, 12)
	footer.AddCSSClass("biz-footer")

	footerNote := gtk.NewLabel(i18n.T("Business Broadcast API billing runs on WhatsApp Business / primary phone."))
	footerNote.AddCSSClass("biz-card-subtitle")
	footerNote.SetXAlign(0)
	footerNote.SetHExpand(true)
	footerNote.SetWrap(true)
	footer.Append(footerNote)

	sendBtn = gtk.NewButtonWithLabel(i18n.T("Send now"))
	sendBtn.AddCSSClass("biz-btn-primary")
	sendBtn.SetSensitive(false)
	sendBtn.ConnectClicked(func() {
		if h != nil {
			h.Toast(i18n.T("Broadcast sending and billing run on WhatsApp Business on your primary phone."))
		}
	})
	footer.Append(sendBtn)
	page.Append(footer)

	updateAll()
	return page, pickAttachment
}

func newBizCard(title, desc string) *gtk.Box {
	card := gtk.NewBox(gtk.OrientationVertical, 10)
	card.AddCSSClass("biz-card")

	if title != "" {
		t := gtk.NewLabel(title)
		t.AddCSSClass("biz-card-title")
		t.SetXAlign(0)
		card.Append(t)
	}
	if desc != "" {
		d := gtk.NewLabel(desc)
		d.AddCSSClass("biz-card-subtitle")
		d.SetXAlign(0)
		d.SetWrap(true)
		card.Append(d)
	}
	return card
}

func appendBizSummaryRow(parent *gtk.Box, label, value string, bold bool) *gtk.Label {
	row := gtk.NewBox(gtk.OrientationHorizontal, 8)
	row.AddCSSClass("biz-summary-row")
	if bold {
		row.AddCSSClass("biz-summary-total")
	}

	k := gtk.NewLabel(label)
	k.AddCSSClass("biz-summary-key")
	k.SetXAlign(0)
	k.SetHExpand(true)
	row.Append(k)

	v := gtk.NewLabel(value)
	v.AddCSSClass("biz-summary-val")
	v.SetXAlign(1)
	row.Append(v)

	parent.Append(row)
	return v
}

// countBizAudienceFile counts recipients in a CSV/VCF file, reading at
// most bizAudienceMaxBytes so a huge local file cannot exhaust memory.
func countBizAudienceFile(path string) int {
	data, err := readCappedFile(path, bizAudienceMaxBytes)
	if err != nil {
		return 0
	}
	ext := strings.ToLower(filepath.Ext(path))
	text := string(data)
	if ext == ".vcf" {
		return strings.Count(strings.ToUpper(text), "BEGIN:VCARD")
	}
	count := 0
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) != "" {
			count++
		}
	}
	if count > 1 {
		count-- // assume CSV header row
	}
	return count
}
