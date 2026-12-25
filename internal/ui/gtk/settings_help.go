package gtkui

// Settings → Help and feedback (React HelpAndFeedback.tsx was a stub):
// help, issue tracker, privacy policy and source links, the version and
// the licence.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/misc"
	"github.com/lugvitc/whats4linux/internal/settings"
	"github.com/lugvitc/whats4linux/internal/updater"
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
	col.Append(newSettingsUpdatesSection(sc))
	v := newSettingsParagraph(i18n.Tf("Whats4Linux %s", settingsVersion()))
	v.AddCSSClass("settings-version")
	mouseSelectable(v) // copyable, but no Tab stop (label_select.go)
	col.Append(v)
	lic := newSettingsParagraph(i18n.T("Licensed under the GNU AGPL v3"))
	lic.AddCSSClass("settings-row-desc")
	col.Append(lic)
	return col
}

func newSettingsUpdatesSection(sc *settingsCtx) gtk.Widgetter {
	sec := gtk.NewBox(gtk.OrientationVertical, 12)
	sec.AddCSSClass("settings-updates")
	sec.AddCSSClass("advanced-section")
	sec.Append(newSettingsHeading(i18n.T("Updates")))

	// Channel selector (Stable / Nightly).
	chRow := gtk.NewBox(gtk.OrientationHorizontal, 12)
	chLbl := gtk.NewLabel(i18n.T("Update channel"))
	chLbl.AddCSSClass("settings-dropdown-title")
	chLbl.SetXAlign(0)
	chLbl.SetHExpand(true)
	chRow.Append(chLbl)

	channels := []string{i18n.T("Stable"), i18n.T("Nightly")}
	chDD := gtk.NewDropDownFromStrings(channels)
	chDD.AddCSSClass("settings-dropdown-button")
	if settings.GetUpdateChannel() == settings.UpdateChannelNightly {
		chDD.SetSelected(1)
	} else {
		chDD.SetSelected(0)
	}
	setAccessibleLabel(chDD, i18n.T("Update channel"))
	chDD.NotifyProperty("selected", func() {
		ch := settings.UpdateChannelStable
		if chDD.Selected() == 1 {
			ch = settings.UpdateChannelNightly
		}
		_ = settings.SetUpdateChannel(ch)
	})
	chRow.Append(chDD)
	sec.Append(chRow)

	// Auto-check toggle.
	autoRow := gtk.NewBox(gtk.OrientationHorizontal, 12)
	autoRow.AddCSSClass("settings-toggle")
	autoLbl := gtk.NewLabel(i18n.T("Check for updates automatically"))
	autoLbl.AddCSSClass("settings-row-title")
	autoLbl.SetXAlign(0)
	autoLbl.SetHExpand(true)
	autoRow.Append(autoLbl)

	autoSw := gtk.NewSwitch()
	autoSw.AddCSSClass("settings-switch")
	autoSw.SetActive(settings.GetAutoCheckUpdates())
	autoSw.SetVAlign(gtk.AlignCenter)
	setAccessibleLabel(autoSw, i18n.T("Check for updates automatically"))
	autoSw.ConnectStateSet(func(state bool) bool {
		_ = settings.SetAutoCheckUpdates(state)
		return false
	})
	autoRow.Append(autoSw)
	sec.Append(autoRow)

	// Actions + status + progress.
	actions := gtk.NewBox(gtk.OrientationHorizontal, 10)
	checkBtn := gtk.NewButtonWithLabel(i18n.T("Check for updates"))
	checkBtn.AddCSSClass("themesel-save")
	actions.Append(checkBtn)

	installBtn := gtk.NewButtonWithLabel(i18n.T("Download and install"))
	installBtn.AddCSSClass("themesel-save")
	installBtn.SetVisible(false)
	actions.Append(installBtn)

	notesBtn := gtk.NewButtonWithLabel(i18n.T("Release notes"))
	notesBtn.AddCSSClass("themesel-reset")
	notesBtn.SetVisible(false)
	actions.Append(notesBtn)
	sec.Append(actions)

	status := newSettingsParagraph("")
	status.AddCSSClass("settings-row-desc")
	status.SetVisible(false)
	sec.Append(status)

	progress := gtk.NewProgressBar()
	progress.AddCSSClass("settings-update-progress")
	progress.SetVisible(false)
	sec.Append(progress)

	setStatus := func(msg string) {
		status.SetText(msg)
		status.SetVisible(msg != "")
	}

	var latest *updater.Release
	notesBtn.ConnectClicked(func() {
		if latest != nil && latest.HTMLURL != "" {
			openLinkFn(latest.HTMLURL)
		}
	})

	checkBtn.ConnectClicked(func() {
		if sc.Host == nil || sc.Host.Context() == nil {
			return
		}
		ch := updater.ChannelStable
		if chDD.Selected() == 1 {
			ch = updater.ChannelNightly
		}
		checkBtn.SetSensitive(false)
		installBtn.SetVisible(false)
		notesBtn.SetVisible(false)
		progress.SetVisible(false)
		setStatus(i18n.T("Checking for updates…"))

		ctx := sc.Host.Context().Ctx
		if ctx == nil {
			ctx = context.Background()
		}
		curVer := settingsVersion()
		go func() {
			client := updater.DefaultClient()
			res, err := client.Check(ctx, curVer, ch)
			sc.Host.Context().Post(func() {
				checkBtn.SetSensitive(true)
				if err != nil {
					if errors.Is(err, updater.ErrNoStableRelease) {
						setStatus(i18n.T("No stable release published yet. Switch the update channel to Nightly to check prereleases."))
						return
					}
					setStatus(i18n.Tf("Couldn't check for updates: %v", err))
					return
				}
				rel := res.Latest
				latest = &rel
				if !res.Available {
					setStatus(i18n.Tf("You're up to date (%s).", rel.Version))
					return
				}
				notesBtn.SetVisible(rel.HTMLURL != "")
				if rel.AssetURL != "" && rel.ChecksumsURL != "" {
					installBtn.SetVisible(true)
					setStatus(i18n.Tf("Update available: %s (%s)", rel.Version, rel.AssetName))
				} else {
					setStatus(i18n.Tf("Update available: %s. Open release notes to download.", rel.Version))
				}
			})
		}()
	})

	installBtn.ConnectClicked(func() {
		if sc.Host == nil || sc.Host.Context() == nil || latest == nil {
			return
		}
		rel := *latest
		checkBtn.SetSensitive(false)
		installBtn.SetSensitive(false)
		progress.SetFraction(0)
		progress.SetVisible(true)
		setStatus(i18n.T("Downloading update…"))

		ctx := sc.Host.Context().Ctx
		if ctx == nil {
			ctx = context.Background()
		}
		go func() {
			cache, err := os.UserCacheDir()
			if err != nil {
				sc.Host.Context().Post(func() {
					checkBtn.SetSensitive(true)
					installBtn.SetSensitive(true)
					progress.SetVisible(false)
					setStatus(i18n.Tf("Update failed: %v", err))
				})
				return
			}
			destDir := filepath.Join(cache, misc.APP_NAME, "updates")
			client := updater.DefaultClient()
			dest, err := client.DownloadAndVerify(ctx, rel, destDir, func(done, total int64) {
				if total <= 0 {
					return
				}
				frac := float64(done) / float64(total)
				sc.Host.Context().Post(func() {
					progress.SetFraction(frac)
					setStatus(fmt.Sprintf(i18n.T("Downloading update… %.0f%%"), frac*100))
				})
			})
			if err != nil {
				sc.Host.Context().Post(func() {
					checkBtn.SetSensitive(true)
					installBtn.SetSensitive(true)
					progress.SetVisible(false)
					setStatus(i18n.Tf("Update failed: %v", err))
				})
				return
			}
			sc.Host.Context().Post(func() {
				progress.SetFraction(1)
				setStatus(i18n.T("Verified. Launching update…"))
				shouldQuit, applyErr := updater.Apply(dest)
				if applyErr != nil {
					checkBtn.SetSensitive(true)
					installBtn.SetSensitive(true)
					setStatus(i18n.Tf("Couldn't launch update: %v", applyErr))
					return
				}
				if shouldQuit && sc.Host.u != nil && sc.Host.u.window != nil {
					sc.Host.u.window.Close()
				} else {
					checkBtn.SetSensitive(true)
					installBtn.SetSensitive(true)
					setStatus(i18n.Tf("Downloaded and verified: %s", dest))
				}
			})
		}()
	})

	return sec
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
