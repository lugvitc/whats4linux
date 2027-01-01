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
	p := &privacyPage{sc: sc, labels: map[string]*gtk.Label{}}
	sc.build(col, p.rows())
	p.load()
	return col
}

func settingsPrivacyRows(*Host) []settingsRow { return (&privacyPage{}).rows() }

func (p *privacyPage) rows() []settingsRow {
	heading := func(title string) settingsRow {
		return settingsRow{New: func(*settingsCtx) gtk.Widgetter { return newSettingsHeading(title) }}
	}
	link := func(id, title string, open func()) settingsRow {
		return settingsRow{ID: id, Title: title, New: func(*settingsCtx) gtk.Widgetter {
			b, sub := newSettingsDetailLink(title, i18n.T("Loading…"), open)
			p.labels[id] = sub
			return b
		}}
	}
	return []settingsRow{
		heading(i18n.T("Who can see my personal info")),
		link("last-seen", i18n.T("Last seen and online"), func() { p.choices(i18n.T("Last seen and online"), model.PrivacyLastSeen, model.PrivacyOnline) }),
		link("profile-picture", i18n.T("Profile picture"), func() { p.choices(i18n.T("Profile picture"), model.PrivacyPhoto) }),
		link("about", i18n.T("About"), func() { p.choices(i18n.T("About"), model.PrivacyAbout) }),
		link("status", i18n.T("Status"), p.status),
		settingsToggleRow("read-receipts", i18n.T("Read receipts"),
			i18n.T("If turned off, you won't send or receive read receipts. Read receipts are always sent for group chats."),
			func(s model.Settings) bool { return s.ReadReceipts },
			func(s *model.Settings, on bool) { s.ReadReceipts = on },
			settingsToggleOpts{network: true}),
		heading(i18n.T("Messages and calls")),
		link("default-timer", i18n.T("Default message timer"), p.timer),
		link("groups", i18n.T("Groups"), func() { p.choices(i18n.T("Groups"), model.PrivacyGroups) }),
		link("calls", i18n.T("Calls"), func() { p.choices(i18n.T("Calls"), model.PrivacyCalls) }),
		link("blocked", i18n.T("Blocked contacts"), p.blocked),
		heading(i18n.T("Advanced")),
		link("app-lock", i18n.T("App lock"), func() {
			phoneOnly(p.sc.Host, i18n.T("App lock"), i18n.T("App lock is unavailable on this device. Use your computer’s screen lock to protect this session."))
		}),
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
		settingsLinkRow("blocked-contacts", iconSettingsLock, i18n.T("Blocked contacts"), func(sc *settingsCtx) {
			sc.Push(i18n.T("Blocked contacts"), newSettingsBlockedContacts())
		}),
	}
}

func newSettingsBlockedContacts() gtk.Widgetter {
	col := newSettingsColumn("settings-blocked-contacts")
	col.Append(newSettingsHeading(i18n.T("Blocked contacts")))
	col.Append(newSettingsParagraph(i18n.T("To block or unblock a contact, open their chat and use the Block option in Chat Info.")))
	col.Append(newSettingsParagraph(i18n.T("To view your full block list, open WhatsApp on your primary phone under Settings → Privacy → Blocked contacts.")))
	return col
}
