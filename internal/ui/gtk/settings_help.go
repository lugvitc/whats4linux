package gtkui

// Settings → Help and feedback (React HelpAndFeedback.tsx was a stub):
// help, issue tracker, privacy policy and source links, the version,
// the licence, and the built-in updater section backed by updater.Manager.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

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

func init() {
	registerStartup("auto-updater", autoUpdateStartup)
}

func updaterManagerOf(h *Host) *updater.Manager {
	return hostExt(h, "updater.manager", func() any {
		ch := updater.ChannelStable
		if settings.GetUpdateChannel() == settings.UpdateChannelNightly {
			ch = updater.ChannelNightly
		}
		return updater.NewManager(updater.DefaultClient(), ch)
	}).(*updater.Manager)
}

func autoUpdateStartup(h *Host) {
	if h == nil || h.Context() == nil || !settings.GetAutoCheckUpdates() {
		return
	}
	mgr := updaterManagerOf(h)
	ctx := h.Context().Ctx
	if ctx == nil {
		ctx = context.Background()
	}
	curVer := settingsVersion(h)
	installedCh := installedUpdateChannel(h)
	mgr.CheckAsync(ctx, curVer, installedCh, func(_ updater.Snapshot, res updater.CheckResult, err error) {
		if err != nil || !res.Available {
			return
		}
		h.Context().Post(func() {
			h.Toast(i18n.Tf("Update available: %s. Open Settings → Help to install.", res.Latest.Version))
		})
	})
}

// settingsVersion uses the same stamped version as the version command.
func settingsVersion(h *Host) string {
	if h == nil || h.u == nil || h.u.opts.Version == "" || h.u.opts.Version == "0.0.0" {
		return i18n.T("development build")
	}
	return h.u.opts.Version
}

func installedUpdateChannel(h *Host) updater.Channel {
	if h != nil && h.u != nil && h.u.opts.BuildType == "nightly" {
		return updater.ChannelNightly
	}
	return updater.ChannelStable
}

func newSettingsHelp(sc *settingsCtx) gtk.Widgetter {
	col := newSettingsColumn("settings-help")
	sc.build(col, settingsHelpRows(sc.Host))
	col.Append(newSettingsUpdatesSection(sc))
	v := newSettingsParagraph(i18n.Tf("Whats4Linux %s", settingsVersion(sc.Host)))
	v.AddCSSClass("settings-version")
	mouseSelectable(v) // copyable, but no Tab stop (label_select.go)
	col.Append(v)
	lic := newSettingsParagraph(i18n.T("Licensed under the GNU AGPL v3"))
	lic.AddCSSClass("settings-row-desc")
	col.Append(lic)
	return col
}

func newSettingsUpdatesSection(sc *settingsCtx) gtk.Widgetter {
	mgr := updaterManagerOf(sc.Host)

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

	renderSnapshot := func(snap updater.Snapshot) {
		checkBtn.SetSensitive(snap.State != updater.StateChecking && snap.State != updater.StateDownloading)
		progress.SetVisible(snap.State == updater.StateDownloading || snap.State == updater.StateApplying)
		if snap.State == updater.StateDownloading {
			progress.SetFraction(snap.Progress)
		}
		if snap.Latest == nil {
			installBtn.SetVisible(false)
			notesBtn.SetVisible(false)
			return
		}
		rel := snap.Latest
		notesBtn.SetVisible(rel.HTMLURL != "")
		canInstall := snap.State == updater.StateAvailable && rel.AssetURL != "" && rel.ChecksumsURL != ""
		installBtn.SetVisible(canInstall)
		installBtn.SetSensitive(canInstall)
		if snap.ChannelMigration {
			installBtn.SetLabel(i18n.T("Switch and install"))
		} else {
			installBtn.SetLabel(i18n.T("Download and install"))
		}
	}

	// Changing channel invalidates cached release data and cancels pending ops.
	chDD.NotifyProperty("selected", func() {
		ch := settings.UpdateChannelStable
		uch := updater.ChannelStable
		if chDD.Selected() == 1 {
			ch = settings.UpdateChannelNightly
			uch = updater.ChannelNightly
		}
		_ = settings.SetUpdateChannel(ch)
		mgr.SetChannel(uch)
		installBtn.SetVisible(false)
		notesBtn.SetVisible(false)
		progress.SetVisible(false)
		checkBtn.SetSensitive(true)
		setStatus(i18n.T("Channel changed. Check for updates to load the latest release."))
	})

	notesBtn.ConnectClicked(func() {
		if snap := mgr.Snapshot(); snap.Latest != nil && snap.Latest.HTMLURL != "" {
			openLinkFn(snap.Latest.HTMLURL)
		}
	})

	checkBtn.ConnectClicked(func() {
		if sc.Host == nil || sc.Host.Context() == nil {
			return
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
		curVer := settingsVersion(sc.Host)
		installedCh := installedUpdateChannel(sc.Host)
		mgr.CheckAsync(ctx, curVer, installedCh, func(snap updater.Snapshot, res updater.CheckResult, err error) {
			sc.Host.Context().Post(func() {
				renderSnapshot(snap)
				if err != nil {
					if errors.Is(err, updater.ErrNoStableRelease) {
						setStatus(i18n.T("No stable release published yet. Switch the update channel to Nightly to check prereleases."))
						return
					}
					setStatus(i18n.Tf("Couldn't check for updates: %v", err))
					return
				}
				rel := res.Latest
				if !res.Available {
					setStatus(i18n.Tf("You're up to date (%s).", rel.Version))
					return
				}
				if res.ChannelMigration {
					setStatus(i18n.Tf("Switch to %s (%s) ready to install.", rel.Channel, rel.Version))
					return
				}
				if rel.AssetURL != "" && rel.ChecksumsURL != "" {
					setStatus(i18n.Tf("Update available: %s (%s)", rel.Version, rel.AssetName))
				} else {
					setStatus(i18n.Tf("Update available: %s. Open release notes to download.", rel.Version))
				}
			})
		})
	})

	installBtn.ConnectClicked(func() {
		if sc.Host == nil || sc.Host.Context() == nil {
			return
		}
		cache, err := os.UserCacheDir()
		if err != nil {
			setStatus(i18n.Tf("Update failed: %v", err))
			return
		}
		destDir := filepath.Join(cache, misc.APP_NAME, "updates")
		ctx := sc.Host.Context().Ctx
		if ctx == nil {
			ctx = context.Background()
		}

		checkBtn.SetSensitive(false)
		installBtn.SetSensitive(false)
		progress.SetFraction(0)
		progress.SetVisible(true)
		setStatus(i18n.T("Downloading update…"))

		mgr.DownloadAsync(ctx, destDir,
			func(frac float64) {
				sc.Host.Context().Post(func() {
					progress.SetFraction(frac)
					setStatus(fmt.Sprintf(i18n.T("Downloading update… %.0f%%"), frac*100))
				})
			},
			func(snap updater.Snapshot, dest string, err error) {
				sc.Host.Context().Post(func() {
					if err != nil {
						renderSnapshot(snap)
						setStatus(i18n.Tf("Update failed: %v", err))
						return
					}
					progress.SetFraction(1)
					setStatus(i18n.T("Verified. Launching update…"))
					go func() {
						shouldQuit, applyErr := updater.Apply(dest)
						mgr.FinishApply(applyErr)
						sc.Host.Context().Post(func() {
							if applyErr != nil {
								renderSnapshot(mgr.Snapshot())
								setStatus(i18n.Tf("Couldn't launch update: %v", applyErr))
								return
							}
							if shouldQuit {
								if sc.Host.u != nil && sc.Host.u.app != nil {
									sc.Host.u.app.Quit()
								} else {
									renderSnapshot(mgr.Snapshot())
									setStatus(i18n.T("Update launched. Close Whats4Linux to complete installation."))
								}
								return
							}
							renderSnapshot(mgr.Snapshot())
						})
					}()
					renderSnapshot(mgr.Snapshot())
					setStatus(i18n.Tf("Downloaded and verified: %s", dest))
				})
			},
		)
	})

	// Sync initial view if a startup check already found an update.
	if snap := mgr.Snapshot(); snap.Latest != nil {
		renderSnapshot(snap)
		if snap.State == updater.StateAvailable {
			setStatus(i18n.Tf("Update available: %s (%s)", snap.Latest.Version, snap.Latest.AssetName))
		}
	}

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
