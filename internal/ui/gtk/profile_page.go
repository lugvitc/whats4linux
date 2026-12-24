package gtkui

import (
	"context"
	"log"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

const (
	selfProfilePageID  = "self-profile"
	selfProfilePageKey = "m6.self-profile-page"
)

// selfProfilePage is the logged-in account's profile page.
type selfProfilePage struct {
	h      *Host
	root   *gtk.Box
	avatar *Avatar

	nameEntry  *gtk.Entry
	aboutEntry *gtk.Entry
	nameLabel  *gtk.Label
	phone      *gtk.Label
	status     *gtk.Label
	saveBtn    *gtk.Button

	business     *gtk.Box
	businessData *model.BusinessProfile
	bizCategory  *gtk.Label
	bizCover     *gtk.Label
	bizCoverImg  *gtk.Image
	bizHours     *gtk.Box
	bizHoursList *gtk.Box
	bizDesc      *gtk.TextView
	bizAddress   *gtk.TextView
	bizEmail     *gtk.TextView
	bizWebsites  *gtk.TextView
	bizSave      *gtk.Button
	bizStatus    *gtk.Label

	jid    string
	closed bool
}

// openSelfProfile shows the self profile page (replaced if already open).
func openSelfProfile(h *Host) *selfProfilePage {
	if h == nil {
		return nil
	}
	p := newSelfProfilePage(h)
	if h.ext == nil {
		h.ext = map[string]any{}
	}
	h.ext[selfProfilePageKey] = p
	h.ShowPage(FullPage{ID: selfProfilePageID, Body: p.root, OnClose: p.closedByHost})
	p.load()
	return p
}

func newSelfProfilePage(h *Host) *selfProfilePage {
	p := &selfProfilePage{h: h}
	p.root = gtk.NewBox(gtk.OrientationVertical, 0)
	p.root.AddCSSClass("settings-page")
	p.root.AddCSSClass("profile-page")
	p.root.SetHExpand(true)
	p.root.SetVExpand(true)

	// Header: back + title.
	head := gtk.NewBox(gtk.OrientationVertical, 0)
	head.AddCSSClass("settings-header")
	top := gtk.NewBox(gtk.OrientationHorizontal, 12)
	top.AddCSSClass("settings-top")
	back := gtk.NewButton()
	back.AddCSSClass("settings-back")
	back.AddCSSClass("header-button")
	back.SetChild(newIcon(iconSettingsBack, 24, ""))
	back.SetTooltipText(i18n.T("Back"))
	setAccessibleLabel(back, i18n.T("Back"))
	back.ConnectClicked(func() { h.ClosePage(selfProfilePageID) })
	top.Append(back)
	title := gtk.NewLabel(i18n.T("Profile"))
	title.AddCSSClass("settings-title")
	title.SetXAlign(0)
	top.Append(title)
	head.Append(top)
	p.root.Append(head)

	scroll := gtk.NewScrolledWindow()
	scroll.SetVExpand(true)
	scroll.SetHExpand(true)
	scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)

	// Center the content panel on a solid page background.
	wrap := gtk.NewBox(gtk.OrientationVertical, 0)
	wrap.SetHExpand(true)
	wrap.SetVExpand(true)

	page := gtk.NewBox(gtk.OrientationVertical, 0)
	page.AddCSSClass("info-page")
	page.SetHAlign(gtk.AlignCenter)
	page.SetVAlign(gtk.AlignFill)
	page.SetSizeRequest(560, -1)
	page.SetVExpand(true)

	// Profile hero, same visual language as chat info.
	profile := gtk.NewBox(gtk.OrientationVertical, 4)
	profile.AddCSSClass("info-profile")

	p.avatar = NewAvatar(h.Context(), "", "", infoProfileAvatar)
	gtk.BaseWidget(p.avatar.Root).AddCSSClass("info-avatar")
	profile.Append(p.avatar.Root)

	p.nameLabel = gtk.NewLabel("")
	p.nameLabel.AddCSSClass("info-name")
	p.nameLabel.SetWrap(true)
	p.nameLabel.SetJustify(gtk.JustifyCenter)
	p.nameLabel.SetSelectable(true)
	profile.Append(p.nameLabel)

	p.phone = gtk.NewLabel("")
	p.phone.AddCSSClass("info-subtitle")
	p.phone.SetWrap(true)
	p.phone.SetJustify(gtk.JustifyCenter)
	p.phone.SetSelectable(true)
	profile.Append(p.phone)
	page.Append(profile)

	// Editable fields, styled like chatinfo blocks.
	nameBlock := infoBlock()
	nameBlock.Append(infoLabel(i18n.T("Name"), "info-caption"))
	p.nameEntry = gtk.NewEntry()
	p.nameEntry.AddCSSClass("profile-edit-entry")
	p.nameEntry.SetPlaceholderText(i18n.T("Your name"))
	nameBlock.Append(p.nameEntry)
	page.Append(nameBlock)

	aboutBlock := infoBlock()
	aboutBlock.Append(infoLabel(i18n.T("About"), "info-caption"))
	p.aboutEntry = gtk.NewEntry()
	p.aboutEntry.AddCSSClass("profile-edit-entry")
	p.aboutEntry.SetPlaceholderText(i18n.T("About"))
	aboutBlock.Append(p.aboutEntry)
	page.Append(aboutBlock)

	// Save action.
	actionBlock := gtk.NewBox(gtk.OrientationVertical, 8)
	actionBlock.AddCSSClass("info-block")
	actionBlock.AddCSSClass("profile-actions")
	p.saveBtn = gtk.NewButton()
	p.saveBtn.AddCSSClass("themesel-save")
	p.saveBtn.AddCSSClass("profile-save")
	p.saveBtn.SetLabel(i18n.T("Save"))
	p.saveBtn.SetHAlign(gtk.AlignStart)
	p.saveBtn.ConnectClicked(p.save)
	actionBlock.Append(p.saveBtn)

	p.status = gtk.NewLabel("")
	p.status.AddCSSClass("profile-status")
	p.status.SetXAlign(0)
	p.status.SetWrap(true)
	p.status.SetVisible(false)
	actionBlock.Append(p.status)
	page.Append(actionBlock)

	p.buildBusinessSection()
	page.Append(p.business)

	wrap.Append(page)
	scroll.SetChild(wrap)
	p.root.Append(scroll)
	return p
}

// buildBusinessSection creates the hidden business information section.
// It is shown only when GetMyBusinessProfile succeeds.
func (p *selfProfilePage) buildBusinessSection() {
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
	p.business.Append(head)

	categoryBlock := infoBlock()
	categoryBlock.Append(infoLabel(i18n.T("Category"), "info-caption"))
	p.bizCategory = infoLabel("", "info-text")
	categoryBlock.Append(p.bizCategory)
	p.business.Append(categoryBlock)

	coverBlock := infoBlock()
	coverBlock.Append(infoLabel(i18n.T("Cover photo"), "info-caption"))
	p.bizCover = infoLabel("", "info-text")
	coverBlock.Append(p.bizCover)
	// Cover photo image (downloaded from CoverPhotoID).
	p.bizCoverImg = gtk.NewImage()
	p.bizCoverImg.SetPixelSize(128)
	coverBlock.Append(p.bizCoverImg)
	p.business.Append(coverBlock)

	p.bizHours = infoBlock()
	p.bizHours.Append(infoLabel(i18n.T("Business hours"), "info-caption"))
	p.bizHoursList = gtk.NewBox(gtk.OrientationVertical, 2)
	p.bizHoursList.AddCSSClass("profile-hours-list")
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

func (p *selfProfilePage) load() {
	host := p.h
	if host == nil {
		return
	}
	ctx := context.Background()
	if host.Context() != nil && host.Context().Ctx != nil {
		ctx = host.Context().Ctx
	}
	go func() {
		self, err := host.Backend().Self(ctx)
		if err != nil {
			host.Context().Post(func() { p.showStatus(err.Error()) })
			return
		}
		var about string
		if is, ok := host.Backend().(model.ContactInfoService); ok && self.JID != "" {
			if info, err := is.ContactDetails(ctx, self.JID); err == nil {
				about = info.About
				if self.Name == "" {
					self.Name = info.PushName
					if self.Name == "" {
						self.Name = info.Name
					}
				}
			} else {
				log.Printf("self profile details: %v", err)
			}
		}
		var business model.BusinessProfile
		hasBusiness := false
		if sp, ok := host.Backend().(model.SelfProfileService); ok {
			if b, err := sp.GetMyBusinessProfile(ctx); err == nil {
				business, hasBusiness = b, true
			} else if ctx.Err() == nil {
				// Not a business account (or unavailable): hide the section.
				log.Printf("self business profile: %v", err)
			}
		}
		jid := self.JID
		name := self.Name
		phone := phoneFromJID(jid)
		host.Context().Post(func() {
			if p.closed {
				return
			}
			p.jid = jid
			p.nameEntry.SetText(name)
			p.aboutEntry.SetText(about)
			p.nameLabel.SetText(displayOr(name, i18n.T("Profile")))
			p.phone.SetText(phone)
			p.phone.SetVisible(phone != "")
			if p.avatar != nil {
				p.avatar.Update(jid, name)
			}
			p.applyBusiness(business, hasBusiness)
		})
	}()
}

func (p *selfProfilePage) applyBusiness(b model.BusinessProfile, show bool) {
	if !show {
		p.businessData = nil
		p.business.SetVisible(false)
		return
	}
	p.businessData = &b
	categories := make([]string, 0, len(b.Categories))
	for _, c := range b.Categories {
		if name := strings.TrimSpace(c.Name); name != "" {
			categories = append(categories, name)
		}
	}
	categoryText := i18n.T("Not set")
	if len(categories) > 0 {
		categoryText = strings.Join(categories, ", ")
	}
	p.bizCategory.SetText(categoryText)
	if strings.TrimSpace(b.CoverPhotoID) != "" {
		p.bizCover.SetText(i18n.T("Set on your phone"))
		// Try to load the cover photo image from the cover photo ID.
		// The CoverPhotoID is typically a relative path or identifier;
		// attempt to resolve it via the backend's media path.
		if cp, ok := p.h.Backend().(interface{ CoverPhotoPath(string) (string, error) }); ok {
			if path, err := cp.CoverPhotoPath(b.CoverPhotoID); err == nil && path != "" {
				p.bizCoverImg.SetFromFile(path)
				p.bizCoverImg.SetVisible(true)
				p.bizCover.SetVisible(false)
				return
			}
		}
		// Fallback: show the text label.
		p.bizCoverImg.SetVisible(false)
	} else {
		p.bizCover.SetText(i18n.T("Not set"))
		p.bizCoverImg.SetVisible(false)
	}
	for c := p.bizHoursList.FirstChild(); c != nil; c = p.bizHoursList.FirstChild() {
		p.bizHoursList.Remove(c)
	}
	lines := 0
	for _, h := range b.BusinessHours {
		line := businessHourLine(h)
		if line == "" {
			continue
		}
		p.bizHoursList.Append(infoLabel(line, "info-text"))
		lines++
	}
	p.bizHours.SetVisible(lines > 0)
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
		return prefix + open + "-" + close
	case day != "":
		return day + ":"
	default:
		return ""
	}
}

func (p *selfProfilePage) save() {
	if p.closed || p.h == nil {
		return
	}
	name := strings.TrimSpace(p.nameEntry.Text())
	about := p.aboutEntry.Text()
	ctx := context.Background()
	if p.h.Context() != nil && p.h.Context().Ctx != nil {
		ctx = p.h.Context().Ctx
	}
	p.saveBtn.SetSensitive(false)
	p.showStatus(i18n.T("Saving..."))
	host := p.h
	go func() {
		var errs []string
		if sp, ok := host.Backend().(model.SelfProfileService); ok {
			if err := sp.SetPushName(ctx, name); err != nil {
				errs = append(errs, err.Error())
			}
			if err := sp.SetStatusMessage(ctx, about); err != nil {
				errs = append(errs, err.Error())
			}
		} else {
			errs = append(errs, "profile editing not supported")
		}
		host.Context().Post(func() {
			if p.closed {
				return
			}
			p.saveBtn.SetSensitive(true)
			if len(errs) > 0 {
				p.showStatus(strings.Join(errs, "; "))
				return
			}
			p.showStatus(i18n.T("Saved"))
			p.nameLabel.SetText(displayOr(name, i18n.T("Profile")))
			if host != nil && host.u != nil {
				host.u.sidebar.loadSelf()
			}
		})
	}()
}

func (p *selfProfilePage) saveBusiness() {
	if p.closed || p.h == nil || p.businessData == nil {
		return
	}
	websites := make([]string, 0, 2)
	for _, line := range strings.Split(textViewText(p.bizWebsites), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			websites = append(websites, line)
		}
	}
	for _, site := range websites {
		lower := strings.ToLower(site)
		if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
			p.showBizStatus(i18n.T("Websites must start with http:// or https://"))
			return
		}
	}
	if len(websites) > 2 {
		p.showBizStatus(i18n.T("You can add up to two websites."))
		return
	}
	description := strings.TrimSpace(textViewText(p.bizDesc))
	address := strings.TrimSpace(textViewText(p.bizAddress))
	email := strings.TrimSpace(textViewText(p.bizEmail))
	update := model.BusinessProfileUpdate{
		Description: &description,
		Address:     &address,
		Email:       &email,
		Websites:    &websites,
	}
	ctx := context.Background()
	if p.h.Context() != nil && p.h.Context().Ctx != nil {
		ctx = p.h.Context().Ctx
	}
	p.bizSave.SetSensitive(false)
	p.showBizStatus(i18n.T("Saving..."))
	host := p.h
	go func() {
		var err error
		var refreshed model.BusinessProfile
		refreshedOK := false
		if sp, ok := host.Backend().(model.SelfProfileService); ok {
			err = sp.UpdateBusinessProfile(ctx, update)
			if err == nil {
				if b, getErr := sp.GetMyBusinessProfile(ctx); getErr == nil {
					refreshed, refreshedOK = b, true
				}
			}
		} else {
			err = model.ErrUnsupported
		}
		host.Context().Post(func() {
			if p.closed {
				return
			}
			p.bizSave.SetSensitive(true)
			if err != nil {
				p.showBizStatus(i18n.T("Couldn't save business information. Try again."))
				return
			}
			if refreshedOK {
				p.applyBusiness(refreshed, true)
			}
			p.showBizStatus(i18n.T("Business information saved"))
		})
	}()
}

func (p *selfProfilePage) showStatus(msg string) {
	if p.status != nil {
		p.status.SetText(msg)
		p.status.SetVisible(strings.TrimSpace(msg) != "")
	}
}

func (p *selfProfilePage) showBizStatus(msg string) {
	if p.bizStatus != nil {
		p.bizStatus.SetText(msg)
		p.bizStatus.SetVisible(strings.TrimSpace(msg) != "")
	}
}

func (p *selfProfilePage) closedByHost() {
	p.closed = true
	if p.h != nil && p.h.ext != nil {
		delete(p.h.ext, selfProfilePageKey)
	}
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

func displayOr(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return v
}

// phoneFromJID returns the user part of a JID as a display phone.
func phoneFromJID(jid string) string {
	jid = strings.TrimSpace(jid)
	if jid == "" {
		return ""
	}
	if i := strings.Index(jid, "@"); i >= 0 {
		jid = jid[:i]
	}
	// LID-style or empty
	if jid == "" {
		return ""
	}
	if strings.HasPrefix(jid, "+") {
		return jid
	}
	// digits-only phone number
	for _, r := range jid {
		if r < '0' || r > '9' {
			return jid
		}
	}
	return "+" + jid
}

func init() {
	registerScreenshotAction("profile", func(h *Host, done func(error)) {
		openSelfProfile(h)
		done(nil)
	})
}
