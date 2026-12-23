package gtkui

// Settings → Help and feedback (React HelpAndFeedback.tsx was a stub):
// help, issue tracker, privacy policy and source links, the version and
// the licence.

import (
	"runtime/debug"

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

// settingsBuildInfo is debug.ReadBuildInfo (tests replace it).
var settingsBuildInfo = debug.ReadBuildInfo

// settingsVersion is the version shown in Help: the main module's
// version, or "development build" for a local build.
func settingsVersion() string {
	info, ok := settingsBuildInfo()
	if !ok || info == nil || info.Main.Version == "" || info.Main.Version == "(devel)" {
		return i18n.T("development build")
	}
	return info.Main.Version
}

func newSettingsHelp(sc *settingsCtx) gtk.Widgetter {
	col := newSettingsColumn("settings-help")
	sc.build(col, settingsHelpRows(sc.Host))
	v := newSettingsParagraph(i18n.Tf("Whats4Linux %s", settingsVersion()))
	v.AddCSSClass("settings-version")
	mouseSelectable(v) // copyable, but no Tab stop (label_select.go)
	col.Append(v)
	lic := newSettingsParagraph(i18n.T("Licensed under the GNU AGPL v3"))
	lic.AddCSSClass("settings-row-desc")
	col.Append(lic)
	return col
}

func settingsHelpRows(*Host) []settingsRow {
	link := func(url string) func(*settingsCtx) { return func(*settingsCtx) { openLinkFn(url) } }
	return []settingsRow{
		settingsLinkRow("help-centre", iconSettingsHelp, i18n.T("Help centre"), link(settingsHelpURL)),
		settingsLinkRow("report", iconInfoReport, i18n.T("Report a problem"), link(settingsIssuesURL)),
		settingsLinkRow("privacy-policy", iconSettingsLock, i18n.T("Privacy policy"), link(settingsPrivacyURL)),
		settingsLinkRow("source", iconSettingsCode, i18n.T("Source code"), link(settingsSourceURL)),
	}
}
