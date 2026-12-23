package gtkui

// Settings → Account (React AccountSettingsScreen.tsx) and its nested
// Security Notifications screen (account/SecurityNotificationsScreen.tsx),
// whose switch works here (React's did nothing): SecurityNotifications
// shows a notification when a contact's security code changes (T8).

import (
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// Account links (React).
const (
	settingsDeleteAccountURL = "https://faq.whatsapp.com/2138577903196467/?cms_platform=android&lang=en"
	settingsSecurityURL      = "https://www.whatsapp.com/security/?lg=en"
)

func newSettingsAccount(sc *settingsCtx) gtk.Widgetter {
	col := newSettingsColumn("settings-account")
	sc.build(col, settingsAccountRows(sc.Host))
	return col
}

func settingsAccountRows(*Host) []settingsRow {
	security := settingsLinkRow("security", iconSettingsBell, settingsSecurityTitle(), func(sc *settingsCtx) {
		sc.Push(settingsSecurityTitle(), newSettingsSecurity(sc))
	})
	// The switch behind the link is found through it.
	sw := settingsSecurityToggle()
	security.Keywords = []string{sw.Title, sw.Desc}
	return []settingsRow{
		settingsLinkRow("delete", iconMsgDelete, i18n.T("How to Delete my account"), func(*settingsCtx) { openLinkFn(settingsDeleteAccountURL) }),
		security,
	}
}

// newSettingsSecurity is the nested Security Notifications screen.
func newSettingsSecurity(sc *settingsCtx) gtk.Widgetter {
	col := newSettingsColumn("settings-security")
	col.Append(newSettingsHeading(i18n.T("Your chats and calls are private")))
	col.Append(newSettingsParagraph(i18n.T("End-to-end encryption keeps your personal messages and calls between you and the people you choose. No one outside of the chat, not even WhatsApp, can read, listen to, or share them. This includes your:")))
	list := gtk.NewBox(gtk.OrientationVertical, 0)
	for _, item := range []string{
		i18n.T("Text and Voice messages"),
		i18n.T("Audio and Video calls"),
		i18n.T("Photos, videos and documents"),
		i18n.T("Location Sharing"),
		i18n.T("Status updates"),
	} {
		list.Append(newSettingsLink(iconCallCheck, item, nil))
	}
	col.Append(list)
	learn := gtk.NewButton()
	learn.AddCSSClass("settings-learn-more")
	learn.AddCSSClass("flat")
	learn.SetHAlign(gtk.AlignStart)
	learn.SetLabel(i18n.T("Learn More"))
	learn.ConnectClicked(func() { openLinkFn(settingsSecurityURL) })
	col.Append(learn)
	col.Append(settingsSecurityToggle().New(sc))
	return col
}

// settingsSecurityToggle is the switch of the nested screen.
func settingsSecurityToggle() settingsRow {
	return settingsToggleRow("security-notifications", i18n.T("Show security notifications on this computer"),
		i18n.T("Get notified when your security code changes for a contact's phone. If you have multiple devices, this setting must be enabled on each device where you want to get notifications."),
		func(s model.Settings) bool { return s.SecurityNotifications },
		func(s *model.Settings, on bool) { s.SecurityNotifications = on }, settingsToggleOpts{})
}

// settingsSecurityTitle is the nested screen's title.
func settingsSecurityTitle() string { return i18n.T("Security Notifications") }
