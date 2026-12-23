package gtkui

// Settings → Privacy (React PrivacySettingsScreen.tsx): read receipts and
// "Block Unknown Account Messages" are WhatsApp privacy settings (a
// server round trip: the switch is inert while saving and reverts on
// failure); "Disable Link Previews" is local (this app never generates
// previews for links it sends).

import (
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

func newSettingsPrivacy(sc *settingsCtx) gtk.Widgetter {
	col := newSettingsColumn("settings-privacy")
	sc.build(col, settingsPrivacyRows(sc.Host))
	return col
}

func settingsPrivacyRows(*Host) []settingsRow {
	return []settingsRow{
		settingsToggleRow("read-receipts", i18n.T("Read receipts"),
			i18n.T("If turned off, you won't send or receive read receipts. Read receipts are always sent for group chats."),
			func(s model.Settings) bool { return s.ReadReceipts },
			func(s *model.Settings, on bool) { s.ReadReceipts = on },
			settingsToggleOpts{network: true}),
		settingsToggleRow("block-unknown", i18n.T("Block unknown account messages"),
			i18n.T("To protect your account and improve device performance, WhatsApp will block messages from unknown accounts if they exceed a certain volume."),
			func(s model.Settings) bool { return s.BlockUnknown },
			func(s *model.Settings, on bool) { s.BlockUnknown = on },
			settingsToggleOpts{network: true, errText: blockUnknownSaveError}),
		settingsToggleRow("link-previews", i18n.T("Disable link previews"),
			i18n.T("To help protect your IP address from being inferred by third-party websites, previews for the links you share in chats will no longer be generated."),
			func(s model.Settings) bool { return s.DisableLinkPreviews },
			func(s *model.Settings, on bool) { s.DisableLinkPreviews = on },
			settingsToggleOpts{}),
	}
}
