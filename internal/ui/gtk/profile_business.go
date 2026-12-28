package gtkui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

type businessEditor struct {
	*profileForm
	business     *gtk.Box
	businessData *model.BusinessProfile
	bizCategory  *gtk.TextView
	bizCover     *gtk.Label
	bizCoverImg  *gtk.Picture
	bizHours     *gtk.Box
	bizHoursTz   *gtk.Entry
	bizHoursList *gtk.Box
	bizHourRows  []businessHourRow
	bizDesc      *gtk.TextView
	bizAddress   *gtk.TextView
	bizEmail     *gtk.TextView
	bizWebsites  *gtk.TextView
	bizSave      *gtk.Button
	bizStatus    *gtk.Label

	service       model.BusinessProfileService
	baseline      businessFields
	hoursReadOnly bool
	saving        bool
}

var businessDays = []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"}

func businessDayLabel(key string) string {
	switch key {
	case "mon":
		return i18n.T("Monday")
	case "tue":
		return i18n.T("Tuesday")
	case "wed":
		return i18n.T("Wednesday")
	case "thu":
		return i18n.T("Thursday")
	case "fri":
		return i18n.T("Friday")
	case "sat":
		return i18n.T("Saturday")
	case "sun":
		return i18n.T("Sunday")
	default:
		return key
	}
}

const (
	bizHourModeClosed      uint = 0
	bizHourModeSpecific    uint = 1
	bizHourModeOpen24h     uint = 2
	bizHourModeAppointment uint = 3
)

type businessHourRow struct {
	dayKey     string
	dayLabel   string
	mode       *gtk.DropDown
	times      *gtk.Box
	openEntry  *gtk.Entry
	closeEntry *gtk.Entry
}

// Only build the controls after confirming this account has a business profile.
func (p *businessEditor) buildBusinessSection() {
	p.business = gtk.NewBox(gtk.OrientationVertical, 0)
	p.business.AddCSSClass("profile-business")
	p.business.SetVisible(false)

	head := gtk.NewBox(gtk.OrientationHorizontal, 10)
	head.AddCSSClass("profile-business-head")
	title := infoLabel(i18n.T("Business information"), "profile-business-title")
	title.SetHExpand(true)
	head.Append(title)
	badge := gtk.NewLabel(i18n.T("Business account"))
	badge.AddCSSClass("profile-business-badge")
	badge.SetVAlign(gtk.AlignCenter)
	head.Append(badge)
	badge.SetWrap(true)
	p.business.Append(head)

	categoryBlock, category := newProfileTextArea(i18n.T("Categories (one per line)"), i18n.T("Up to 3 categories"), 58)
	p.bizCategory = category
	p.business.Append(categoryBlock)

	coverBlock := infoBlock()
	coverBlock.Append(infoLabel(i18n.T("Cover photo"), "info-caption"))
	p.bizCover = infoLabel("", "info-text")
	coverBlock.Append(p.bizCover)
	// Cover photo image (resolved from CoverPhotoID).
	p.bizCoverImg = gtk.NewPicture()
	p.bizCoverImg.AddCSSClass("profile-cover-image")
	p.bizCoverImg.SetContentFit(gtk.ContentFitCover)
	p.bizCoverImg.SetCanShrink(true)
	p.bizCoverImg.SetHExpand(true)
	p.bizCoverImg.SetSizeRequest(-1, 160)
	p.bizCoverImg.SetVisible(false)
	coverBlock.Append(p.bizCoverImg)
	p.business.Append(coverBlock)

	p.bizHours = infoBlock()
	hoursHead := gtk.NewBox(gtk.OrientationHorizontal, 8)
	hoursHead.AddCSSClass("profile-hours-head")
	hoursCaption := infoLabel(i18n.T("Business hours"), "info-caption")
	hoursCaption.SetHExpand(true)
	hoursHead.Append(hoursCaption)
	p.bizHours.Append(hoursHead)
	p.bizHoursTz = gtk.NewEntry()
	p.bizHoursTz.SetPlaceholderText(i18n.T("Time zone, e.g. Asia/Kolkata"))
	p.bizHoursTz.SetMaxLength(128)
	p.bizHoursTz.SetWidthChars(1)
	p.bizHoursTz.SetHExpand(true)
	p.bizHoursTz.AddCSSClass("profile-hours-tz")
	setAccessibleLabel(p.bizHoursTz, i18n.T("Time zone"))
	p.bizHours.Append(p.bizHoursTz)
	hoursHint := infoLabel(i18n.T("24-hour format (HH:MM), e.g. 09:00 – 21:00"), "info-muted")
	hoursHint.AddCSSClass("profile-business-hint")
	hoursHint.AddCSSClass("profile-hours-hint")
	p.bizHours.Append(hoursHint)
	p.bizHoursList = gtk.NewBox(gtk.OrientationVertical, 6)
	p.bizHoursList.AddCSSClass("profile-hours-list")
	p.bizHourRows = make([]businessHourRow, 0, len(businessDays))
	modeLabels := []string{
		i18n.T("Closed"),
		i18n.T("Specific hours"),
		i18n.T("Open 24 hours"),
		i18n.T("By appointment"),
	}
	for _, key := range businessDays {
		dayName := businessDayLabel(key)
		rowBox := gtk.NewBox(gtk.OrientationHorizontal, 8)
		rowBox.AddCSSClass("profile-hours-row")

		dayLbl := gtk.NewLabel(dayName)
		dayLbl.AddCSSClass("profile-hours-day")
		dayLbl.SetXAlign(0)
		dayLbl.SetVAlign(gtk.AlignCenter)
		dayLbl.SetHExpand(true)
		dayLbl.SetWrap(true)
		rowBox.Append(dayLbl)

		modeDD := gtk.NewDropDownFromStrings(modeLabels)
		modeDD.AddCSSClass("settings-dropdown-button")
		modeDD.AddCSSClass("profile-hours-mode")
		modeDD.SetVAlign(gtk.AlignCenter)
		setAccessibleLabel(modeDD, dayName+" "+i18n.T("hours mode"))
		rowBox.Append(modeDD)

		timesBox := gtk.NewBox(gtk.OrientationHorizontal, 6)
		timesBox.AddCSSClass("profile-hours-times")
		timesBox.SetVAlign(gtk.AlignCenter)
		timesBox.SetVisible(false)

		openEntry := newTimeEntry(i18n.T("09:00"), dayName+" "+i18n.T("opening time"))
		dash := gtk.NewLabel("–")
		dash.AddCSSClass("info-muted")
		dash.SetVAlign(gtk.AlignCenter)
		closeEntry := newTimeEntry(i18n.T("21:00"), dayName+" "+i18n.T("closing time"))

		timesBox.Append(openEntry)
		timesBox.Append(dash)
		timesBox.Append(closeEntry)
		timesBox.SetHAlign(gtk.AlignEnd)

		modeDD.NotifyProperty("selected", func() {
			timesBox.SetVisible(modeDD.Selected() == bizHourModeSpecific)
			openEntry.RemoveCSSClass("error")
			closeEntry.RemoveCSSClass("error")
		})
		openEntry.ConnectChanged(func() { openEntry.RemoveCSSClass("error") })
		closeEntry.ConnectChanged(func() { closeEntry.RemoveCSSClass("error") })

		p.bizHoursList.Append(rowBox)
		p.bizHoursList.Append(timesBox)
		p.bizHourRows = append(p.bizHourRows, businessHourRow{
			dayKey:     key,
			dayLabel:   dayName,
			mode:       modeDD,
			times:      timesBox,
			openEntry:  openEntry,
			closeEntry: closeEntry,
		})
	}
	p.bizHours.Append(p.bizHoursList)
	p.business.Append(p.bizHours)

	descBlock, desc := newProfileTextArea(i18n.T("Description"), "", 78)
	p.bizDesc = desc
	p.business.Append(descBlock)

	addressBlock, address := newProfileTextArea(i18n.T("Address"), "", 58)
	p.bizAddress = address
	p.business.Append(addressBlock)

	emailBlock, email := newProfileTextArea(i18n.T("Email"), "", 44)
	p.bizEmail = email
	p.business.Append(emailBlock)

	websitesBlock, websites := newProfileTextArea(i18n.T("Websites (one per line)"), i18n.T("One per line, up to 2"), 58)
	p.bizWebsites = websites
	p.business.Append(websitesBlock)

	bizActions := gtk.NewBox(gtk.OrientationVertical, 8)
	bizActions.AddCSSClass("info-block")
	bizActions.AddCSSClass("profile-actions")
	p.bizSave = gtk.NewButton()
	p.bizSave.AddCSSClass("themesel-save")
	p.bizSave.AddCSSClass("profile-save")
	p.bizSave.SetLabel(i18n.T("Save business information"))
	p.bizSave.SetHAlign(gtk.AlignStart)
	p.bizSave.ConnectClicked(p.saveBusiness)
	bizActions.Append(p.bizSave)

	p.bizStatus = gtk.NewLabel("")
	p.bizStatus.AddCSSClass("profile-status")
	p.bizStatus.SetXAlign(0)
	p.bizStatus.SetWrap(true)
	p.bizStatus.SetVisible(false)
	bizActions.Append(p.bizStatus)
	p.business.Append(bizActions)
}

// newProfileTextArea builds a multiline profile field block.
func newProfileTextArea(label, hint string, height int) (*gtk.Box, *gtk.TextView) {
	block := infoBlock()
	caption := infoLabel(label, "info-caption")
	block.Append(caption)
	if hint != "" {
		h := infoLabel(hint, "info-muted")
		h.AddCSSClass("profile-business-hint")
		block.Append(h)
	}
	view := gtk.NewTextView()
	view.AddCSSClass("profile-edit-text")
	view.SetWrapMode(gtk.WrapWordChar)
	view.SetAcceptsTab(false)
	view.SetTopMargin(8)
	view.SetBottomMargin(8)
	view.SetLeftMargin(12)
	view.SetRightMargin(12)
	view.SetHExpand(true)
	settingsA11yLabelledBy(view, caption)
	scroll := gtk.NewScrolledWindow()
	scroll.AddCSSClass("profile-edit-scroll")
	scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	scroll.SetSizeRequest(-1, height)
	scroll.SetChild(view)
	block.Append(scroll)
	return block, view
}

// The personal profile is usable before either the business IQ or cover
// download completes. Personal accounts allocate no business widgets.
func (p *selfProfilePage) loadBusiness(svc model.BusinessProfileService) {
	type result struct {
		data model.BusinessProfile
		err  error
	}
	profileWork(p.h, p.ctx, func(ctx context.Context) result {
		b, err := svc.GetMyBusinessProfile(ctx)
		return result{b, err}
	}, func(r result) {
		if errors.Is(r.err, model.ErrOffline) || errors.Is(r.err, context.DeadlineExceeded) {
			var retry *gtk.Button
			retry = profileAction(i18n.T("Retry loading business information"), "settings-cancel", func() {
				p.col.Remove(retry)
				p.loadBusiness(svc)
			})
			p.col.Append(retry)
			return
		}
		if r.err != nil || p.business != nil {
			return
		}
		editor := &businessEditor{profileForm: p.profileForm, service: svc}
		editor.buildBusinessSection()
		p.business = editor
		p.col.Append(editor.business)
		editor.applyBusiness(r.data)
	})
}

func (p *businessEditor) loadCover(b model.BusinessProfile) {
	cover, ok := p.h.Backend().(model.BusinessCover)
	if !ok {
		return
	}
	profileWork(p.h, p.ctx, func(ctx context.Context) decodedImage {
		path, err := cover.CoverPhotoPath(ctx, b.CoverPhotoID, b.CoverPhotoDirectPath)
		if err != nil || path == "" || ctx.Err() != nil {
			return decodedImage{}
		}
		img, _ := decodeFile(path, 960, 320, fitCover, decodeLimits{MaxFileBytes: 8 << 20, MaxSourcePixels: 16_000_000, MaxSide: 8192})
		return img
	}, func(img decodedImage) {
		if len(img.Pix) == 0 {
			return
		}
		p.bizCoverImg.SetPaintable(texPaintable(memoryTexture(img)))
		p.bizCoverImg.SetVisible(true)
		p.bizCover.SetVisible(false)
	})
}

func (p *businessEditor) applyBusiness(b model.BusinessProfile) {
	p.businessData = &b
	categories := make([]string, 0, len(b.Categories))
	for _, c := range b.Categories {
		if name := strings.TrimSpace(c.Name); name != "" {
			categories = append(categories, name)
		}
	}
	setTextViewText(p.bizCategory, strings.Join(categories, "\n"))
	if strings.TrimSpace(b.CoverPhotoID) != "" {
		p.bizCover.SetText(i18n.T("Set on your phone"))
		p.bizCover.SetVisible(true)
		p.bizCoverImg.SetVisible(false)
		p.loadCover(b)
	} else {
		p.bizCover.SetText(i18n.T("Not set"))
		p.bizCover.SetVisible(true)
		p.bizCoverImg.SetVisible(false)
	}
	p.bizHoursTz.SetText(strings.TrimSpace(b.BusinessHoursTimeZone))
	byDay := make(map[string]model.BusinessHoursConfig, len(b.BusinessHours))
	for _, h := range b.BusinessHours {
		day := strings.ToLower(strings.TrimSpace(h.DayOfWeek))
		if _, exists := byDay[day]; exists || !slices.Contains(businessDays, day) {
			p.hoursReadOnly = true
		}
		switch h.Mode {
		case "specific_hours":
			_, a := parseClockMinutes(formatBusinessTime(h.OpenTime))
			_, z := parseClockMinutes(formatBusinessTime(h.CloseTime))
			if !a || !z {
				p.hoursReadOnly = true
			}
		case "appointment_only", "open_24h":
		default:
			p.hoursReadOnly = true
		}
		byDay[day] = h
	}
	for _, row := range p.bizHourRows {
		row.openEntry.RemoveCSSClass("error")
		row.closeEntry.RemoveCSSClass("error")
		cfg, ok := byDay[row.dayKey]
		if !ok {
			row.mode.SetSelected(bizHourModeClosed)
			row.openEntry.SetText("09:00")
			row.closeEntry.SetText("21:00")
			row.times.SetVisible(false)
			continue
		}
		mode := strings.ToLower(strings.TrimSpace(cfg.Mode))
		openRaw := strings.TrimSpace(cfg.OpenTime)
		closeRaw := strings.TrimSpace(cfg.CloseTime)
		switch {
		case mode == "appointment_only":
			row.mode.SetSelected(bizHourModeAppointment)
			row.times.SetVisible(false)
		case mode == "open_24h" || (openRaw == "0" && closeRaw == "0"):
			row.mode.SetSelected(bizHourModeOpen24h)
			row.times.SetVisible(false)
		default:
			row.mode.SetSelected(bizHourModeSpecific)
			row.openEntry.SetText(formatBusinessTime(openRaw))
			row.closeEntry.SetText(formatBusinessTime(closeRaw))
			row.times.SetVisible(true)
		}
	}
	if p.hoursReadOnly {
		// Multiple intervals per day and unknown modes cannot be round-tripped by
		// this editor. Preserve them, including when saving another field.
		p.bizHoursTz.SetEditable(false)
		p.bizHoursList.SetVisible(false)
		for _, h := range b.BusinessHours {
			p.bizHours.Append(callsLabel(businessHourLine(h), "info-text"))
		}
		p.bizHours.Append(callsLabel(i18n.T("Edit these hours on your phone."), "info-muted"))
	}
	setTextViewText(p.bizDesc, strings.TrimSpace(b.Description))
	setTextViewText(p.bizAddress, strings.TrimSpace(b.Address))
	setTextViewText(p.bizEmail, strings.TrimSpace(b.Email))
	websites := make([]string, 0, len(b.Websites))
	for _, site := range b.Websites {
		if site = strings.TrimSpace(site); site != "" {
			websites = append(websites, site)
		}
	}
	setTextViewText(p.bizWebsites, strings.Join(websites, "\n"))
	p.baseline = p.fields()
	p.business.SetVisible(true)
}

// businessHourLine formats one business hours entry like WhatsApp Web.
func businessHourLine(h model.BusinessHoursConfig) string {
	day := strings.TrimSpace(h.DayOfWeek)
	mode := strings.ToLower(strings.TrimSpace(h.Mode))
	open := strings.TrimSpace(h.OpenTime)
	close := strings.TrimSpace(h.CloseTime)
	prefix := ""
	if day != "" {
		r, size := utf8.DecodeRuneInString(day)
		prefix = string(unicode.ToUpper(r)) + day[size:] + ": "
	}
	switch {
	case mode == "appointment_only":
		return prefix + i18n.T("By appointment only")
	case mode == "open_24h" || (open == "0" && close == "0"):
		return prefix + i18n.T("Open 24 hours")
	case open != "" && close != "":
		return prefix + formatBusinessTime(open) + "–" + formatBusinessTime(close)
	case day != "":
		return day + ":"
	default:
		return ""
	}
}

// Compare what was actually displayed, not normalized values from the
// server. Editing an address must not rewrite hours, categories or links.
type businessFields struct {
	description, address, email, websites, categories, zone string
	hours                                                   [7]struct {
		mode        uint
		open, close string
	}
}

func (p *businessEditor) fields() businessFields {
	f := businessFields{
		description: strings.TrimSpace(textViewText(p.bizDesc)), address: strings.TrimSpace(textViewText(p.bizAddress)),
		email: strings.TrimSpace(textViewText(p.bizEmail)), websites: strings.TrimSpace(textViewText(p.bizWebsites)),
		categories: strings.TrimSpace(textViewText(p.bizCategory)),
		zone:       strings.TrimSpace(p.bizHoursTz.Text()),
	}
	for i, row := range p.bizHourRows {
		f.hours[i].mode = row.mode.Selected()
		if f.hours[i].mode == bizHourModeSpecific {
			f.hours[i].open = row.openEntry.Text()
			f.hours[i].close = row.closeEntry.Text()
		}
	}
	return f
}

func businessLines(text string) []string {
	var values []string
	for _, v := range strings.Split(text, "\n") {
		if v = strings.TrimSpace(v); v != "" {
			values = append(values, v)
		}
	}
	return values
}

func (p *businessEditor) delta(f businessFields) (model.BusinessProfileUpdate, string) {
	base := p.baseline
	var update model.BusinessProfileUpdate
	if base.description != f.description {
		update.Description = &f.description
	}
	if base.address != f.address {
		update.Address = &f.address
	}
	if base.email != f.email {
		update.Email = &f.email
	}
	if base.websites != f.websites {
		sites := businessLines(f.websites)
		if len(sites) > 2 {
			return update, i18n.T("You can add up to two websites.")
		}
		update.Websites = &sites
	}
	if base.categories != f.categories {
		var categories []model.BusinessCategory
		for _, name := range businessLines(f.categories) {
			c := model.BusinessCategory{Name: name}
			for _, old := range p.businessData.Categories {
				if strings.EqualFold(name, strings.TrimSpace(old.Name)) {
					c.ID = old.ID
					break
				}
			}
			categories = append(categories, c)
		}
		if len(categories) > 3 {
			return update, i18n.T("You can add up to 3 categories.")
		}
		update.Categories = &categories
	}
	if !p.hoursReadOnly && (base.hours != f.hours || base.zone != f.zone) {
		hours, msg := p.collectBusinessHours(f)
		if msg != "" {
			return update, msg
		}
		update.Hours = &hours
	}
	return update, ""
}

func (p *businessEditor) saveBusiness() {
	if p.ctx.Err() != nil || p.saving || p.businessData == nil {
		return
	}
	snapshot := p.fields()
	if snapshot == p.baseline {
		p.showBizStatus(i18n.T("No changes to save."))
		return
	}
	update, msg := p.delta(snapshot)
	if msg != "" {
		p.showBizStatus(msg)
		return
	}
	p.saving = true
	p.business.SetSensitive(false)
	p.showBizStatus(i18n.T("Saving…"))
	svc := p.service
	profileWork(p.h, p.ctx, func(ctx context.Context) error {
		return svc.UpdateBusinessProfile(ctx, update)
	}, func(err error) {
		p.saving = false
		p.business.SetSensitive(true)
		if errors.Is(err, model.ErrInvalid) {
			p.showBizStatus(i18n.T("Check the time zone, hours, contact information and website URLs."))
			return
		}
		if err != nil {
			p.showBizStatus(i18n.T("Couldn’t save business information. Try again."))
			return
		}
		p.baseline = snapshot
		if update.Categories != nil {
			p.businessData.Categories = *update.Categories
		}
		p.showBizStatus(i18n.T("Business information saved"))
	})
}

func (p *businessEditor) showBizStatus(msg string) {
	if p.bizStatus != nil {
		p.bizStatus.SetText(msg)
		p.bizStatus.SetVisible(strings.TrimSpace(msg) != "")
	}
}

func newTimeEntry(placeholder, a11yLabel string) *gtk.Entry {
	e := gtk.NewEntry()
	e.AddCSSClass("profile-hours-time")
	e.SetPlaceholderText(placeholder)
	e.SetMaxLength(5)
	e.SetWidthChars(5)
	e.SetMaxWidthChars(5)
	e.SetAlignment(0.5)
	setAccessibleLabel(e, a11yLabel)
	return e
}

func (p *businessEditor) collectBusinessHours(f businessFields) (model.BusinessHoursUpdate, string) {
	if f.zone == "" {
		p.bizHoursTz.GrabFocus()
		return model.BusinessHoursUpdate{}, i18n.T("Enter the time zone for your business hours.")
	}
	days := make([]model.BusinessHoursDay, 0, len(p.bizHourRows))
	for i, row := range p.bizHourRows {
		row.openEntry.RemoveCSSClass("error")
		row.closeEntry.RemoveCSSClass("error")
		switch f.hours[i].mode {
		case bizHourModeClosed:
			continue
		case bizHourModeOpen24h:
			days = append(days, model.BusinessHoursDay{
				DayOfWeek: row.dayKey,
				Mode:      "open_24h",
			})
		case bizHourModeAppointment:
			days = append(days, model.BusinessHoursDay{
				DayOfWeek: row.dayKey,
				Mode:      "appointment_only",
			})
		case bizHourModeSpecific:
			openMin, okOpen := parseClockMinutes(f.hours[i].open)
			closeMin, okClose := parseClockMinutes(f.hours[i].close)
			if !okOpen {
				row.openEntry.AddCSSClass("error")
			}
			if !okClose {
				row.closeEntry.AddCSSClass("error")
			}
			if !okOpen || !okClose {
				return model.BusinessHoursUpdate{}, fmt.Sprintf(i18n.T("%s: enter times in HH:MM format (e.g. 09:00)."), row.dayLabel)
			}
			if openMin == closeMin {
				row.openEntry.AddCSSClass("error")
				row.closeEntry.AddCSSClass("error")
				return model.BusinessHoursUpdate{}, fmt.Sprintf(i18n.T("%s: opening and closing times must differ."), row.dayLabel)
			}
			days = append(days, model.BusinessHoursDay{
				DayOfWeek: row.dayKey,
				Mode:      "specific_hours",
				OpenTime:  openMin,
				CloseTime: closeMin,
			})
		}
	}
	return model.BusinessHoursUpdate{TimeZone: f.zone, Days: days}, ""
}

// formatBusinessTime formats minutes since midnight (e.g. "540") as "09:00".
// Already-formatted HH:MM values pass through unchanged.
func formatBusinessTime(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if m, err := strconv.Atoi(raw); err == nil && m >= 0 && m <= 1439 {
		return fmt.Sprintf("%02d:%02d", m/60, m%60)
	}
	return raw
}

// parseClockMinutes parses "HH:MM" (24-hour) into minutes since midnight (0..1439).
func parseClockMinutes(s string) (int, bool) {
	s = strings.TrimSpace(s)
	hStr, mStr, ok := strings.Cut(s, ":")
	if !ok || len(hStr) < 1 || len(hStr) > 2 || len(mStr) != 2 || strings.Trim(hStr+mStr, "0123456789") != "" {
		return 0, false
	}
	h, err := strconv.Atoi(hStr)
	if err != nil || h < 0 || h > 23 {
		return 0, false
	}
	m, err := strconv.Atoi(mStr)
	if err != nil || m < 0 || m > 59 {
		return 0, false
	}
	return h*60 + m, true
}

func setTextViewText(v *gtk.TextView, text string) {
	if v != nil {
		v.Buffer().SetText(text)
	}
}

func textViewText(v *gtk.TextView) string {
	if v == nil {
		return ""
	}
	buf := v.Buffer()
	start, end := buf.Bounds()
	return buf.Text(start, end, false)
}
