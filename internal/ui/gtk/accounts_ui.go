package gtkui

import (
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/accounts"
	"github.com/lugvitc/whats4linux/internal/i18n"
)

// Icon: Material switch_account / people-switch (24x24 viewBox).
var railAccounts = iconDef{24, "M4 6H2v14c0 1.1.9 2 2 2h14v-2H4V6zm16-4H8c-1.1 0-2 .9-2 2v12c0 1.1.9 2 2 2h12c1.1 0 2-.9 2-2V4c0-1.1-.9-2-2-2zm-6 2c1.66 0 3 1.34 3 3s-1.34 3-3 3-3-1.34-3-3 1.34-3 3-3zm6 12H8v-1.5c0-1.99 4-3 6-3s6 1.01 6 3V16z"}

func (s *Sidebar) newAccountsButton() *gtk.MenuButton {
	mb := gtk.NewMenuButton()
	mb.AddCSSClass("sidebar-tab")
	mb.SetAlwaysShowArrow(false)
	mb.SetChild(newIcon(railAccounts, 22, ""))
	mb.SetTooltipText(i18n.T("Accounts"))
	setAccessibleLabel(mb, i18n.T("Accounts"))
	mb.SetCursorFromName("pointer")

	pop := gtk.NewPopover()
	pop.SetHasArrow(false)
	pop.AddCSSClass("chat-menu")
	pop.AddCSSClass("header-chat-menu")
	pop.ConnectMap(func() {
		s.populateAccountsPopover(pop)
	})
	mb.SetPopover(pop)
	guardMenuButton(mb)
	return mb
}

func (s *Sidebar) accountContext() (baseDir, activeID string) {
	if h := s.c.host(); h != nil && h.u != nil {
		return h.u.opts.BaseConfigDir, accounts.NormalizeID(h.u.opts.AccountID)
	}
	return "", accounts.DefaultID
}

func (s *Sidebar) populateAccountsPopover(pop *gtk.Popover) {
	baseDir, activeID := s.accountContext()
	reg, _ := accounts.Load(baseDir)

	box := gtk.NewBox(gtk.OrientationVertical, 0)
	for _, acct := range reg.Accounts {
		a := acct
		btn := gtk.NewButton()
		btn.AddCSSClass("msg-action")
		btn.SetHasFrame(false)
		btn.SetCursorFromName("pointer")
		setAccessibleLabel(btn, a.Name)

		row := gtk.NewBox(gtk.OrientationHorizontal, 10)
		followUIScale(row, func(percent int) { row.SetSpacing(scaleSize(10, percent)) })
		row.Append(newAccountColorDot(a.Color, 14))

		name := gtk.NewLabel(a.Name)
		name.SetXAlign(0)
		name.SetHExpand(true)
		row.Append(name)

		if a.ID == activeID {
			tag := gtk.NewLabel(i18n.T("Active"))
			tag.AddCSSClass("account-active-tag")
			row.Append(tag)
		}
		btn.SetChild(row)
		btn.ConnectClicked(func() {
			pop.Popdown()
			if a.ID == activeID {
				return
			}
			s.launchAccount(a)
		})
		box.Append(btn)
	}

	box.Append(gtk.NewSeparator(gtk.OrientationHorizontal))

	addBtn := gtk.NewButton()
	addBtn.AddCSSClass("msg-action")
	addBtn.SetHasFrame(false)
	addBtn.SetCursorFromName("pointer")
	addRow := gtk.NewBox(gtk.OrientationHorizontal, 10)
	followUIScale(addRow, func(percent int) { addRow.SetSpacing(scaleSize(10, percent)) })
	addRow.Append(newIcon(iconNewPlus, 16, "msg-action-icon"))
	addLbl := gtk.NewLabel(i18n.T("Add account…"))
	addLbl.SetXAlign(0)
	addRow.Append(addLbl)
	addBtn.SetChild(addRow)
	addBtn.ConnectClicked(func() {
		pop.Popdown()
		s.openAddAccountDialog()
	})
	box.Append(addBtn)

	pop.SetChild(box)
}

func newAccountColorDot(hexColor string, size int) *gtk.Box {
	dot := gtk.NewBox(gtk.OrientationHorizontal, 0)
	dot.AddCSSClass("account-dot")
	dot.SetVAlign(gtk.AlignCenter)
	dot.SetHAlign(gtk.AlignCenter)
	r, g, b, ok := accounts.ParseHexRGB(hexColor)
	if !ok {
		r, g, b, _ = accounts.ParseHexRGB(accounts.DefaultColor)
	}
	prov := gtk.NewCSSProvider()
	prov.LoadFromString(fmt.Sprintf(".account-dot { background-color: #%02x%02x%02x; }", r, g, b))
	dot.StyleContext().AddProvider(prov, gtk.STYLE_PROVIDER_PRIORITY_APPLICATION)
	followUIScale(dot, func(percent int) {
		side := scaleSize(size, percent)
		dot.SetSizeRequest(side, side)
	})
	return dot
}

func (s *Sidebar) launchAccount(a accounts.Account) {
	h := s.c.host()
	exe, err := os.Executable()
	if err != nil {
		if h != nil {
			h.Toast(fmt.Sprintf(i18n.T("Could not launch account: %v"), err))
		}
		return
	}
	cmd := exec.Command(exe, "--account", a.ID)
	if err := cmd.Start(); err != nil {
		if h != nil {
			h.Toast(fmt.Sprintf(i18n.T("Could not launch %s: %v"), a.Name, err))
		}
		return
	}
	if cmd.Process != nil {
		_ = cmd.Process.Release()
	}
	if h != nil {
		h.Toast(fmt.Sprintf(i18n.T("Opening %s…"), a.Name))
	}
}

func (s *Sidebar) openAddAccountDialog() {
	h := s.c.host()
	if h == nil {
		return
	}
	baseDir, _ := s.accountContext()
	if baseDir == "" {
		h.Toast(i18n.T("Multi-account requires the real backend"))
		return
	}

	var modal *pollModal

	card := gtk.NewBox(gtk.OrientationVertical, 0)
	card.AddCSSClass("account-modal-card")
	card.SetSizeRequest(420, -1)

	// Header matching poll / event modals.
	header := gtk.NewBox(gtk.OrientationHorizontal, 8)
	header.AddCSSClass("account-modal-header")
	closeBtn := gtk.NewButton()
	closeBtn.AddCSSClass("header-button")
	closeBtn.SetChild(newIcon(iconSidePanelClose, 20, ""))
	closeBtn.SetTooltipText(i18n.T("Close"))
	setAccessibleLabel(closeBtn, i18n.T("Close"))
	closeBtn.SetCursorFromName("pointer")
	closeBtn.ConnectClicked(func() {
		if modal != nil {
			modal.close()
		}
	})
	header.Append(closeBtn)

	title := gtk.NewLabel(i18n.T("Add WhatsApp account"))
	title.AddCSSClass("account-modal-title")
	title.SetXAlign(0)
	title.SetHExpand(true)
	header.Append(title)
	card.Append(header)

	// Body.
	body := gtk.NewBox(gtk.OrientationVertical, 16)
	body.AddCSSClass("account-modal-body")

	// Live preview card of the new instance's window/icon identity.
	preview := gtk.NewBox(gtk.OrientationHorizontal, 12)
	preview.AddCSSClass("account-preview-row")
	selectedColor := accounts.PresetColors[1].Hex
	previewDot := newAccountColorDot(selectedColor, 32)
	previewDotProv := gtk.NewCSSProvider()
	previewDotProv.LoadFromString(fmt.Sprintf(".account-dot { background-color: %s; }", selectedColor))
	previewDot.StyleContext().AddProvider(previewDotProv, gtk.STYLE_PROVIDER_PRIORITY_APPLICATION)
	preview.Append(previewDot)

	previewText := gtk.NewBox(gtk.OrientationVertical, 2)
	previewName := gtk.NewLabel(i18n.T("New Account"))
	previewName.AddCSSClass("account-preview-name")
	previewName.SetXAlign(0)
	previewSub := gtk.NewLabel(i18n.T("Runs in its own isolated window & session"))
	previewSub.AddCSSClass("account-dialog-sub")
	previewSub.SetXAlign(0)
	previewText.Append(previewName)
	previewText.Append(previewSub)
	preview.Append(previewText)
	body.Append(preview)

	// Account name input.
	nameGroup := gtk.NewBox(gtk.OrientationVertical, 6)
	nameLbl := gtk.NewLabel(i18n.T("Account name"))
	nameLbl.AddCSSClass("account-field-label")
	nameLbl.SetXAlign(0)
	nameGroup.Append(nameLbl)

	nameEntry := gtk.NewEntry()
	nameEntry.AddCSSClass("account-entry")
	nameEntry.SetPlaceholderText(i18n.T("e.g. Work, Personal, Support"))
	nameEntry.SetMaxLength(32)
	nameEntry.ConnectChanged(func() {
		t := strings.TrimSpace(nameEntry.Text())
		if t == "" {
			previewName.SetText(i18n.T("New Account"))
		} else {
			previewName.SetText(t)
		}
	})
	nameGroup.Append(nameEntry)
	body.Append(nameGroup)

	// Icon color swatches.
	colorGroup := gtk.NewBox(gtk.OrientationVertical, 8)
	colorLbl := gtk.NewLabel(i18n.T("App icon color"))
	colorLbl.AddCSSClass("account-field-label")
	colorLbl.SetXAlign(0)
	colorGroup.Append(colorLbl)

	swatchRow := gtk.NewBox(gtk.OrientationHorizontal, 10)
	var swatches []*gtk.Button
	for i, preset := range accounts.PresetColors {
		p := preset
		sw := gtk.NewButton()
		sw.AddCSSClass("account-swatch")
		sw.SetTooltipText(p.Name)
		setAccessibleLabel(sw, p.Name)
		sw.SetCursorFromName("pointer")
		prov := gtk.NewCSSProvider()
		prov.LoadFromString(fmt.Sprintf("button.account-swatch { background-color: %s; }", p.Hex))
		sw.StyleContext().AddProvider(prov, gtk.STYLE_PROVIDER_PRIORITY_APPLICATION)
		if i == 1 {
			sw.AddCSSClass("selected")
		}
		sw.ConnectClicked(func() {
			selectedColor = p.Hex
			previewDotProv.LoadFromString(fmt.Sprintf(".account-dot { background-color: %s; }", p.Hex))
			for _, other := range swatches {
				other.RemoveCSSClass("selected")
			}
			sw.AddCSSClass("selected")
		})
		swatches = append(swatches, sw)
		swatchRow.Append(sw)
	}
	colorGroup.Append(swatchRow)
	body.Append(colorGroup)

	// Inline error label.
	errLbl := gtk.NewLabel("")
	errLbl.AddCSSClass("account-error")
	errLbl.SetXAlign(0)
	errLbl.SetVisible(false)
	body.Append(errLbl)

	card.Append(body)

	// Footer actions.
	footer := gtk.NewBox(gtk.OrientationHorizontal, 10)
	footer.AddCSSClass("account-modal-footer")
	footer.SetHAlign(gtk.AlignEnd)

	cancelBtn := gtk.NewButtonWithLabel(i18n.T("Cancel"))
	cancelBtn.AddCSSClass("account-btn")
	cancelBtn.SetCursorFromName("pointer")
	cancelBtn.ConnectClicked(func() {
		if modal != nil {
			modal.close()
		}
	})
	footer.Append(cancelBtn)

	submit := func() {
		name := strings.TrimSpace(nameEntry.Text())
		if name == "" {
			errLbl.SetText(i18n.T("Enter an account name"))
			errLbl.SetVisible(true)
			nameEntry.GrabFocus()
			return
		}
		id := accounts.NormalizeID(name)
		if id == accounts.DefaultID {
			errLbl.SetText(i18n.T("Use letters or digits for a unique account name"))
			errLbl.SetVisible(true)
			nameEntry.GrabFocus()
			return
		}
		reg, err := accounts.Load(baseDir)
		if err != nil {
			errLbl.SetText(fmt.Sprintf(i18n.T("Could not load accounts: %v"), err))
			errLbl.SetVisible(true)
			return
		}
		if _, exists := reg.Find(id); exists {
			errLbl.SetText(i18n.T("An account with that name already exists"))
			errLbl.SetVisible(true)
			nameEntry.GrabFocus()
			return
		}
		acct := reg.Upsert(accounts.Account{
			ID:    id,
			Name:  name,
			Color: selectedColor,
		})
		if err := accounts.Save(baseDir, reg); err != nil {
			errLbl.SetText(fmt.Sprintf(i18n.T("Could not save account: %v"), err))
			errLbl.SetVisible(true)
			return
		}
		if modal != nil {
			modal.close()
		}
		s.launchAccount(acct)
	}
	nameEntry.ConnectActivate(submit)

	createBtn := gtk.NewButtonWithLabel(i18n.T("Create & Open"))
	createBtn.AddCSSClass("account-btn")
	createBtn.AddCSSClass("primary")
	createBtn.SetCursorFromName("pointer")
	createBtn.ConnectClicked(submit)
	footer.Append(createBtn)

	card.Append(footer)

	modal = pollShowModal(h, "account-modal-scrim", card, nil)
	if modal != nil {
		nameEntry.GrabFocus()
	}
}
