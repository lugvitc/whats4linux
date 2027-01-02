package gtkui

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
)

const (
	bizAdMaxDescRunes   = 90
	bizAdMinBudgetINR   = 100
	bizAdMaxBudgetINR   = 5000
	bizAdStepBudgetINR  = 50
	bizAdDefaultBudget  = 500
	bizAdSetDurationDay = 7

	bizAdTermsURL      = "https://www.facebook.com/policies/ads/"
	bizAdAdsManagerURL = "https://www.facebook.com/adsmanager"
)

// newBizAdvertisePage builds the "Create new ad" right-pane page,
// matching WhatsApp Web's drawer-fullscreen ad composer layout.
func newBizAdvertisePage(h *Host) gtk.Widgetter {
	root := gtk.NewBox(gtk.OrientationVertical, 0)
	root.AddCSSClass("biz-page")
	root.AddCSSClass("biz-advertise-page")
	root.SetHExpand(true)
	root.SetVExpand(true)

	// Header ("Create new ad")
	header := gtk.NewBox(gtk.OrientationHorizontal, 12)
	header.AddCSSClass("biz-page-header")
	title := gtk.NewLabel(i18n.T("Create new ad"))
	title.AddCSSClass("biz-page-title")
	title.SetXAlign(0)
	title.SetHExpand(true)
	header.Append(title)
	root.Append(header)

	// Scrollable two-column layout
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
	rightCol.SetSizeRequest(310, -1)

	var mediaName string
	var updatingDesc bool

	// Forward declarations for live preview & summary updates
	var descEntry *gtk.Entry
	var descCounter *gtk.Label
	var mediaStatus *gtk.Label
	var mediaClearBtn *gtk.Button
	var fbCheck *gtk.CheckButton
	var igCheck *gtk.CheckButton
	var budgetScale *gtk.Scale
	var budgetValueLabel *gtk.Label
	var durationSetRadio *gtk.CheckButton

	var previewMediaLabel *gtk.Label
	var previewDescLabel *gtk.Label
	var impressionsVal *gtk.Label
	var placementsVal *gtk.Label
	var totalBudgetVal *gtk.Label

	updateAll := func() {
		// Description counter & preview
		desc := descEntry.Text()
		runes := utf8.RuneCountInString(desc)
		if runes > bizAdMaxDescRunes && !updatingDesc {
			updatingDesc = true
			r := []rune(desc)[:bizAdMaxDescRunes]
			desc = string(r)
			descEntry.SetText(desc)
			descEntry.SetPosition(-1)
			runes = bizAdMaxDescRunes
			updatingDesc = false
		}
		descCounter.SetText(fmt.Sprintf("%d/%d", runes, bizAdMaxDescRunes))

		trimmedDesc := strings.TrimSpace(desc)
		if trimmedDesc == "" {
			previewDescLabel.SetText(i18n.T("Your ad description will appear here."))
			previewDescLabel.AddCSSClass("biz-muted")
		} else {
			previewDescLabel.SetText(trimmedDesc)
			previewDescLabel.RemoveCSSClass("biz-muted")
		}

		// Media
		if mediaName != "" {
			mediaStatus.SetText(mediaName)
			mediaClearBtn.SetVisible(true)
			previewMediaLabel.SetText(i18n.Tf("Media: %s", mediaName))
			previewMediaLabel.SetVisible(true)
		} else {
			mediaStatus.SetText(i18n.T("No media added"))
			mediaClearBtn.SetVisible(false)
			previewMediaLabel.SetVisible(false)
		}

		// Placements
		var pls []string
		if fbCheck.Active() {
			pls = append(pls, i18n.T("Facebook"))
		}
		if igCheck.Active() {
			pls = append(pls, i18n.T("Instagram"))
		}
		if len(pls) == 0 {
			placementsVal.SetText(i18n.T("None selected"))
		} else {
			placementsVal.SetText(strings.Join(pls, ", "))
		}

		// Budget & impressions
		daily := int(budgetScale.Value())
		if daily < bizAdMinBudgetINR {
			daily = bizAdMinBudgetINR
		}
		budgetValueLabel.SetText(fmt.Sprintf("₹ %d / %s", daily, i18n.T("day")))

		lowImp := daily * 2
		highImp := daily * 6
		impressionsVal.SetText(fmt.Sprintf("%d – %d", lowImp, highImp))

		if durationSetRadio.Active() {
			total := daily * bizAdSetDurationDay
			totalBudgetVal.SetText(fmt.Sprintf("₹ %d (%d %s)", total, bizAdSetDurationDay, i18n.T("days")))
		} else {
			totalBudgetVal.SetText(fmt.Sprintf("₹ %d / %s", daily, i18n.T("day")))
		}
	}

	// --- Left column: Ad creative ---
	creativeCard := newBizCard(i18n.T("Ad creative"), i18n.T("Choose media and write a short description for your ad."))
	mediaRow := gtk.NewBox(gtk.OrientationHorizontal, 10)
	addMediaBtn := gtk.NewButtonWithLabel(i18n.T("Add media"))
	addMediaBtn.AddCSSClass("biz-btn-secondary")
	addMediaBtn.ConnectClicked(func() {
		d := gtk.NewFileDialog()
		d.SetModal(true)
		d.SetTitle(i18n.T("Add media"))
		f := gtk.NewFileFilter()
		f.SetName(i18n.T("Photos & videos"))
		f.AddMIMEType("image/*")
		f.AddMIMEType("video/*")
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
				mediaName = filepath.Base(p)
			} else if bn := file.Basename(); bn != "" {
				mediaName = bn
			}
			updateAll()
		})
	})
	mediaRow.Append(addMediaBtn)

	mediaStatus = gtk.NewLabel(i18n.T("No media added"))
	mediaStatus.AddCSSClass("biz-card-subtitle")
	mediaStatus.SetXAlign(0)
	mediaStatus.SetHExpand(true)
	mediaStatus.SetEllipsize(pango.EllipsizeEnd)
	mediaRow.Append(mediaStatus)

	mediaClearBtn = gtk.NewButtonWithLabel(i18n.T("Remove"))
	mediaClearBtn.AddCSSClass("biz-btn-link")
	mediaClearBtn.SetVisible(false)
	mediaClearBtn.ConnectClicked(func() {
		mediaName = ""
		updateAll()
	})
	mediaRow.Append(mediaClearBtn)
	creativeCard.Append(mediaRow)

	descHeader := gtk.NewBox(gtk.OrientationHorizontal, 8)
	descLabel := gtk.NewLabel(i18n.T("Description"))
	descLabel.AddCSSClass("biz-field-label")
	descLabel.SetXAlign(0)
	descLabel.SetHExpand(true)
	descHeader.Append(descLabel)

	descCounter = gtk.NewLabel(fmt.Sprintf("0/%d", bizAdMaxDescRunes))
	descCounter.AddCSSClass("biz-card-subtitle")
	descHeader.Append(descCounter)
	creativeCard.Append(descHeader)

	descEntry = gtk.NewEntry()
	descEntry.AddCSSClass("biz-entry")
	descEntry.SetPlaceholderText(i18n.T("Tell people what makes your business special"))
	descEntry.ConnectChanged(updateAll)
	creativeCard.Append(descEntry)
	leftCol.Append(creativeCard)

	// --- Left column: Audience ---
	audCard := newBizCard(i18n.T("Audience"), "")
	suggestedRadio := gtk.NewCheckButtonWithLabel(i18n.T("Suggested audience"))
	suggestedRadio.AddCSSClass("biz-radio")
	suggestedRadio.SetActive(true)
	audCard.Append(suggestedRadio)

	suggestedDesc := gtk.NewLabel(i18n.T("People in your area, ages 18–65+. Automatically optimized by Meta."))
	suggestedDesc.AddCSSClass("biz-card-subtitle")
	suggestedDesc.SetXAlign(0)
	suggestedDesc.SetWrap(true)
	suggestedDesc.SetMarginStart(26)
	audCard.Append(suggestedDesc)

	customRadio := gtk.NewCheckButtonWithLabel(i18n.T("Custom audience"))
	customRadio.AddCSSClass("biz-radio")
	customRadio.SetGroup(suggestedRadio)
	audCard.Append(customRadio)

	customDesc := gtk.NewLabel(i18n.T("Fine-tune age, location and interests in Meta Ads Manager."))
	customDesc.AddCSSClass("biz-card-subtitle")
	customDesc.SetXAlign(0)
	customDesc.SetWrap(true)
	customDesc.SetMarginStart(26)
	audCard.Append(customDesc)
	leftCol.Append(audCard)

	// --- Left column: Special requirements ---
	specialCard := newBizCard(i18n.T("Special requirements"), "")
	specialCheck := gtk.NewCheckButtonWithLabel(i18n.T("This ad is about credit, employment, housing, or social issues, elections or politics"))
	specialCheck.AddCSSClass("biz-check")
	specialCard.Append(specialCheck)
	leftCol.Append(specialCard)

	// --- Left column: Placements ---
	placeCard := newBizCard(i18n.T("Placements"), i18n.T("Choose where your ad will be shown."))
	fbCheck = gtk.NewCheckButtonWithLabel(i18n.T("Facebook"))
	fbCheck.AddCSSClass("biz-check")
	fbCheck.SetActive(true)
	fbCheck.ConnectToggled(updateAll)
	placeCard.Append(fbCheck)

	igCheck = gtk.NewCheckButtonWithLabel(i18n.T("Instagram"))
	igCheck.AddCSSClass("biz-check")
	igCheck.SetActive(true)
	igCheck.ConnectToggled(updateAll)
	placeCard.Append(igCheck)
	leftCol.Append(placeCard)

	// --- Left column: Daily budget ---
	budgetCard := newBizCard(i18n.T("Daily budget"), i18n.T("Slide to adjust how much you spend each day."))
	budgetTop := gtk.NewBox(gtk.OrientationHorizontal, 8)
	budgetMinLbl := gtk.NewLabel(fmt.Sprintf("₹ %d", bizAdMinBudgetINR))
	budgetMinLbl.AddCSSClass("biz-card-subtitle")
	budgetTop.Append(budgetMinLbl)

	budgetValueLabel = gtk.NewLabel(fmt.Sprintf("₹ %d / %s", bizAdDefaultBudget, i18n.T("day")))
	budgetValueLabel.AddCSSClass("biz-budget-value")
	budgetValueLabel.SetHExpand(true)
	budgetValueLabel.SetJustify(gtk.JustifyCenter)
	budgetTop.Append(budgetValueLabel)

	budgetMaxLbl := gtk.NewLabel(fmt.Sprintf("₹ %d", bizAdMaxBudgetINR))
	budgetMaxLbl.AddCSSClass("biz-card-subtitle")
	budgetTop.Append(budgetMaxLbl)
	budgetCard.Append(budgetTop)

	budgetScale = gtk.NewScaleWithRange(gtk.OrientationHorizontal, bizAdMinBudgetINR, bizAdMaxBudgetINR, bizAdStepBudgetINR)
	budgetScale.AddCSSClass("biz-scale")
	budgetScale.SetDrawValue(false)
	budgetScale.SetValue(bizAdDefaultBudget)
	budgetScale.ConnectValueChanged(updateAll)
	budgetCard.Append(budgetScale)
	leftCol.Append(budgetCard)

	// --- Left column: Duration ---
	durationCard := newBizCard(i18n.T("Duration"), "")
	continuousRadio := gtk.NewCheckButtonWithLabel(i18n.T("Run this ad continuously"))
	continuousRadio.AddCSSClass("biz-radio")
	continuousRadio.SetActive(true)
	continuousRadio.ConnectToggled(updateAll)
	durationCard.Append(continuousRadio)

	durationSetRadio = gtk.NewCheckButtonWithLabel(i18n.Tf("Set a duration (%d days)", bizAdSetDurationDay))
	durationSetRadio.AddCSSClass("biz-radio")
	durationSetRadio.SetGroup(continuousRadio)
	durationSetRadio.ConnectToggled(updateAll)
	durationCard.Append(durationSetRadio)
	leftCol.Append(durationCard)

	// --- Left column: Payment details ---
	payCard := newBizCard(i18n.T("Payment details"), "")
	payNote := gtk.NewLabel(i18n.T("Ad billing and payment methods are managed in Meta Ads Manager or on your primary mobile device."))
	payNote.AddCSSClass("biz-card-subtitle")
	payNote.SetXAlign(0)
	payNote.SetWrap(true)
	payCard.Append(payNote)
	leftCol.Append(payCard)

	// --- Right column: Ad preview ---
	previewCard := newBizCard(i18n.T("Ad preview"), "")
	adBox := gtk.NewBox(gtk.OrientationVertical, 10)
	adBox.AddCSSClass("biz-preview-card")
	adBox.AddCSSClass("biz-ad-preview")

	adHeader := gtk.NewBox(gtk.OrientationVertical, 2)
	bizName := i18n.T("Your business")
	if self := strings.TrimSpace(h.SelfJID()); self != "" {
		if n, ok := h.Name(self); ok && strings.TrimSpace(n) != "" {
			bizName = n
		}
	}
	bizNameLbl := gtk.NewLabel(bizName)
	bizNameLbl.AddCSSClass("biz-ad-name")
	bizNameLbl.SetXAlign(0)
	bizNameLbl.SetEllipsize(pango.EllipsizeEnd)
	adHeader.Append(bizNameLbl)

	sponsoredLbl := gtk.NewLabel(i18n.T("Sponsored"))
	sponsoredLbl.AddCSSClass("biz-card-subtitle")
	sponsoredLbl.SetXAlign(0)
	adHeader.Append(sponsoredLbl)
	adBox.Append(adHeader)

	previewMediaLabel = gtk.NewLabel("")
	previewMediaLabel.AddCSSClass("biz-preview-media-pill")
	previewMediaLabel.SetXAlign(0)
	previewMediaLabel.SetEllipsize(pango.EllipsizeEnd)
	previewMediaLabel.SetVisible(false)
	adBox.Append(previewMediaLabel)

	previewDescLabel = gtk.NewLabel(i18n.T("Your ad description will appear here."))
	previewDescLabel.AddCSSClass("biz-preview-body")
	previewDescLabel.AddCSSClass("biz-muted")
	previewDescLabel.SetXAlign(0)
	previewDescLabel.SetWrap(true)
	previewDescLabel.SetMaxWidthChars(32)
	adBox.Append(previewDescLabel)

	ctaRow := gtk.NewBox(gtk.OrientationHorizontal, 8)
	ctaRow.AddCSSClass("biz-ad-cta-row")
	ctaHint := gtk.NewLabel(i18n.T("Chat with us on WhatsApp"))
	ctaHint.AddCSSClass("biz-card-subtitle")
	ctaHint.SetXAlign(0)
	ctaHint.SetHExpand(true)
	ctaRow.Append(ctaHint)

	waBadge := gtk.NewLabel(i18n.T("WhatsApp"))
	waBadge.AddCSSClass("biz-badge")
	waBadge.AddCSSClass("biz-ad-wa-badge")
	ctaRow.Append(waBadge)
	adBox.Append(ctaRow)

	previewCard.Append(adBox)
	rightCol.Append(previewCard)

	// --- Right column: Summary ---
	summaryCard := newBizCard(i18n.T("Summary"), "")
	impressionsVal = appendBizSummaryRow(summaryCard, i18n.T("Estimated daily impressions"), "1000 – 3000", false)
	placementsVal = appendBizSummaryRow(summaryCard, i18n.T("Placements"), "Facebook, Instagram", false)
	totalBudgetVal = appendBizSummaryRow(summaryCard, i18n.T("Total budget"), fmt.Sprintf("₹ %d / %s", bizAdDefaultBudget, i18n.T("day")), true)
	rightCol.Append(summaryCard)

	columns.Append(leftCol)
	columns.Append(rightCol)
	scroll.SetChild(columns)
	root.Append(scroll)

	// Footer bar
	footer := gtk.NewBox(gtk.OrientationHorizontal, 12)
	footer.AddCSSClass("biz-footer")

	termsBox := gtk.NewBox(gtk.OrientationHorizontal, 4)
	termsBox.SetHExpand(true)
	termsText := gtk.NewLabel(i18n.T("By creating an ad, you agree to"))
	termsText.AddCSSClass("biz-card-subtitle")
	termsBox.Append(termsText)
	termsLink := gtk.NewButtonWithLabel(i18n.T("Meta Advertising Standards"))
	termsLink.AddCSSClass("biz-btn-link")
	termsLink.ConnectClicked(func() { openLinkFn(bizAdTermsURL) })
	termsBox.Append(termsLink)
	footer.Append(termsBox)

	openMgrBtn := gtk.NewButtonWithLabel(i18n.T("Open Ads Manager"))
	openMgrBtn.AddCSSClass("biz-btn-secondary")
	openMgrBtn.ConnectClicked(func() { openLinkFn(bizAdAdsManagerURL) })
	footer.Append(openMgrBtn)

	createBtn := gtk.NewButtonWithLabel(i18n.T("Create ad"))
	createBtn.AddCSSClass("biz-btn-primary")
	createBtn.ConnectClicked(func() {
		if h != nil {
			h.Toast(i18n.T("Ad creation and billing run via Meta Ads Manager or WhatsApp Business on your phone."))
		}
	})
	footer.Append(createBtn)
	root.Append(footer)

	updateAll()
	return root
}
