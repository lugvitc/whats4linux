package gtkui

// Settings → Help and feedback (React HelpAndFeedback.tsx was a stub):
// help, issue tracker, privacy policy and source links, the version and
// the licence.

import (
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
)

// Help links.
const (
	settingsHelpURL    = "https://faq.whatsapp.com/"
	settingsIssuesURL  = "https://github.com/lugvitc/whats4linux/issues"
	settingsPrivacyURL = "https://www.whatsapp.com/legal/privacy-policy"
	settingsSourceURL  = "https://github.com/lugvitc/whats4linux"
)

// settingsVersion is the version shown in Help: the one stamped into the
// program, as the version command prints it, or "development build" for a
// local build.
func settingsVersion(h *Host) string {
	if h == nil || h.u == nil || h.u.opts.Version == "" || h.u.opts.Version == "0.0.0" {
		return i18n.T("development build")
	}
	return h.u.opts.Version
}

func newSettingsHelp(sc *settingsCtx) gtk.Widgetter {
	col := newSettingsColumn("settings-help")
	sc.build(col, settingsHelpRows(sc.Host))
	v := newSettingsParagraph(i18n.Tf("Whats4Linux %s", settingsVersion(sc.Host)))
	v.AddCSSClass("settings-version")
	mouseSelectable(v) // copyable, but no Tab stop (label_select.go)
	col.Append(v)
	lic := newSettingsParagraph(i18n.T("Licensed under the GNU AGPL v3"))
	lic.AddCSSClass("settings-row-desc")
	col.Append(lic)
	return col
}

func settingsHelpRows(h *Host) []settingsRow {
	link := func(url string) func(*settingsCtx) { return func(*settingsCtx) { openLinkFn(url) } }
	rows := []settingsRow{
		settingsLinkRow("help-centre", iconSettingsHelp, i18n.T("Help centre"), link(settingsHelpURL)),
		settingsLinkRow("report", iconInfoReport, i18n.T("Report a problem"), link(settingsIssuesURL)),
		settingsLinkRow("privacy-policy", iconSettingsLock, i18n.T("Privacy policy"), link(settingsPrivacyURL)),
		settingsLinkRow("source", iconSettingsCode, i18n.T("Source code"), link(settingsSourceURL)),
	}
	if updatesOf(h) != nil {
		rows = append(rows, settingsUpdatesRow())
	}
	return rows
}
