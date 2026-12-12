package gtkui

// Settings → Log out (React LogOut.tsx was a stub): an explanation and a
// red "Log out" button that runs app.logout, which asks "Log out?" (the
// same confirmation as the ⋮ menu) and logs out; the page closes with
// the logout (EventLoggedOut closes every full page).

import (
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
)

// settingsLogoutAction is the action the button activates.
const settingsLogoutAction = "app.logout"

func newSettingsLogout(sc *settingsCtx) gtk.Widgetter {
	col := newSettingsColumn("settings-logout")
	col.Append(newSettingsParagraph(i18n.T("Logging out removes Whats4Linux from your linked devices and deletes the chats, messages and media stored on this computer. Your phone and your other devices keep them.")))
	b := gtk.NewButton()
	b.SetLabel(i18n.T("Log out"))
	b.AddCSSClass("settings-logout-button")
	b.AddCSSClass("destructive-action")
	b.SetHAlign(gtk.AlignStart)
	b.ConnectClicked(func() { settingsActivateLogout(sc.Host) })
	col.Append(b)
	return col
}

// settingsActivateLogout runs app.logout (confirmation first). It reports
// whether the action was found.
func settingsActivateLogout(h *Host) bool {
	w := h.Window()
	if w == nil {
		return false
	}
	return w.ActivateAction(settingsLogoutAction, nil)
}
