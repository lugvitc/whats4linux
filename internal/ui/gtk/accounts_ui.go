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
		dot := newAccountColorDot(a.Color, 14)
		row.Append(dot)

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
	prov := gtk.NewCSSProvider()
	prov.LoadFromString(fmt.Sprintf(".account-dot { background-color: %s; }", hexColor))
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

	win := gtk.NewWindow()
	win.SetTitle(i18n.T("Add account"))
	win.SetDefaultSize(380, 260)
	win.SetResizable(false)
	if w := h.Window(); w != nil {
		win.SetTransientFor(w)
		if w.HasCSSClass("dark") {
			win.AddCSSClass("dark")
		}
	}
	win.SetModal(true)

	box := gtk.NewBox(gtk.OrientationVertical, 12)
	box.AddCSSClass("account-dialog")

	title := gtk.NewLabel(i18n.T("Add WhatsApp account"))
	title.AddCSSClass("account-dialog-title")
	title.SetXAlign(0)
	box.Append(title)

	sub := gtk.NewLabel(i18n.T("Creates an isolated profile and launches it in a separate window with its own icon color."))
	sub.AddCSSClass("account-dialog-sub")
	sub.SetWrap(true)
	sub.SetXAlign(0)
	box.Append(sub)

	nameEntry := gtk.NewEntry()
	nameEntry.SetPlaceholderText(i18n.T("Account name (e.g. Work, Personal)"))
	nameEntry.SetMaxLength(32)
	box.Append(nameEntry)

	colorLbl := gtk.NewLabel(i18n.T("Icon color"))
	colorLbl.AddCSSClass("account-dialog-sub")
	colorLbl.SetXAlign(0)
	box.Append(colorLbl)

	selectedColor := accounts.PresetColors[1].Hex
	swatchRow := gtk.NewBox(gtk.OrientationHorizontal, 8)
	var swatches []*gtk.Button
	for i, preset := range accounts.PresetColors {
		p := preset
		sw := gtk.NewButton()
		sw.AddCSSClass("account-swatch")
		sw.SetTooltipText(p.Name)
		prov := gtk.NewCSSProvider()
		prov.LoadFromString(fmt.Sprintf("button.account-swatch { background-color: %s; }", p.Hex))
		sw.StyleContext().AddProvider(prov, gtk.STYLE_PROVIDER_PRIORITY_APPLICATION)
		if i == 1 {
			sw.AddCSSClass("selected")
		}
		sw.ConnectClicked(func() {
			selectedColor = p.Hex
			for _, other := range swatches {
				other.RemoveCSSClass("selected")
			}
			sw.AddCSSClass("selected")
		})
		swatches = append(swatches, sw)
		swatchRow.Append(sw)
	}
	box.Append(swatchRow)

	actions := gtk.NewBox(gtk.OrientationHorizontal, 8)
	actions.SetHAlign(gtk.AlignEnd)
	cancelBtn := gtk.NewButtonWithLabel(i18n.T("Cancel"))
	cancelBtn.AddCSSClass("account-btn")
	cancelBtn.ConnectClicked(func() { win.Close() })
	actions.Append(cancelBtn)

	createBtn := gtk.NewButtonWithLabel(i18n.T("Create & Open"))
	createBtn.AddCSSClass("account-btn")
	createBtn.AddCSSClass("primary")
	createBtn.ConnectClicked(func() {
		name := strings.TrimSpace(nameEntry.Text())
		if name == "" {
			nameEntry.GrabFocus()
			return
		}
		reg, err := accounts.Load(baseDir)
		if err != nil {
			h.Toast(fmt.Sprintf(i18n.T("Could not load accounts: %v"), err))
			return
		}
		acct := reg.Upsert(accounts.Account{
			ID:    accounts.NormalizeID(name),
			Name:  name,
			Color: selectedColor,
		})
		if err := accounts.Save(baseDir, reg); err != nil {
			h.Toast(fmt.Sprintf(i18n.T("Could not save account: %v"), err))
			return
		}
		win.Close()
		s.launchAccount(acct)
	})
	actions.Append(createBtn)
	box.Append(actions)

	win.SetChild(box)
	win.Present()
	nameEntry.GrabFocus()
}
