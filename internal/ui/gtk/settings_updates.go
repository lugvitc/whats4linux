package gtkui

// Settings → Help → Updates, and the daily check. The section only draws the
// state of Options.Updates: leaving the page changes nothing.

import (
	"log"
	"sync/atomic"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/settings"
	"github.com/lugvitc/whats4linux/internal/updater"
)

func init() { registerStartup("updates", startUpdates) }

// updatesOf returns the updater (nil = this build has none).
func updatesOf(h *Host) *updater.Manager {
	if h == nil || h.u == nil {
		return nil
	}
	return h.u.opts.Updates
}

// updateSettled is how long the window of a new version must be there before
// the version counts as working: until then the old one can return.
const updateSettled = 2 * time.Second

// startUpdates runs once, before the window appears.
func startUpdates(h *Host) {
	m := updatesOf(h)
	if m == nil {
		return
	}
	var mapped coreglib.SignalHandle
	mapped = h.u.window.ConnectMap(func() {
		h.u.window.HandlerDisconnect(mapped)
		coreglib.TimeoutAdd(uint(updateSettled.Milliseconds()), func() {
			if m.Started() {
				h.Toast(i18n.T("The update didn't start, so the previous version is back."))
			}
		})
	})
	if m.CanInstall() { // a packaged build cannot change its channel
		m.SetChannel(updater.ParseChannel(settings.UpdateChannel(), m.Build()))
	}
	if !h.u.opts.AutoUpdateCheck {
		return
	}
	go m.Run(h.Context().Ctx, updater.Schedule{
		Enabled: settings.AutoCheckUpdates,
		Last:    settings.LastUpdateCheck,
		Checked: func(at time.Time) { logUpdateSetting(settings.SetLastUpdateCheck(at)) },
		Found: func(s updater.Snapshot) {
			h.Context().Post(func() {
				h.Toast(i18n.Tf("Whats4Linux %s is available. Open Settings → Help to update.", s.Release.Version))
			})
		},
	})
}

func logUpdateSetting(err error) {
	if err != nil {
		log.Printf("gtkui: save update setting: %v", err)
	}
}

func settingsUpdatesRow() settingsRow {
	return settingsRow{
		ID: "updates", Title: i18n.T("Updates"),
		Keywords: []string{i18n.T("Check for updates"), i18n.T("Update channel"), i18n.T("Nightly")},
		New:      newSettingsUpdates,
	}
}

// updatesSection is the open section.
type updatesSection struct {
	h        *Host
	m        *updater.Manager
	status   *gtk.Label
	progress *gtk.ProgressBar
	action   *gtk.Button
	notes    *gtk.Button
	shown    updatesView
	snap     updater.Snapshot
}

func newSettingsUpdates(sc *settingsCtx) gtk.Widgetter {
	s := &updatesSection{h: sc.Host, m: updatesOf(sc.Host)}
	root := gtk.NewBox(gtk.OrientationVertical, 12)
	root.AddCSSClass("settings-updates")
	root.AddCSSClass("advanced-section")
	root.Append(newSettingsHeading(i18n.T("Updates")))

	s.status = newSettingsParagraph("")
	s.status.AddCSSClass("settings-row-desc")
	s.status.AddCSSClass("settings-update-status")
	root.Append(s.status)
	s.progress = gtk.NewProgressBar()
	s.progress.AddCSSClass("settings-update-progress")
	setAccessibleLabel(s.progress, i18n.T("Download progress"))
	root.Append(s.progress)

	buttons := gtk.NewBox(gtk.OrientationHorizontal, 10)
	s.action = gtk.NewButton()
	s.action.ConnectClicked(s.act)
	buttons.Append(s.action)
	s.notes = gtk.NewButtonWithLabel(i18n.T("Release notes"))
	s.notes.AddCSSClass("themesel-reset")
	s.notes.ConnectClicked(s.openPage)
	buttons.Append(s.notes)
	root.Append(buttons)

	if s.m.CanInstall() {
		channels := []updater.Channel{updater.Stable, updater.Nightly}
		selected := 0
		if s.m.Snapshot().Channel == updater.Nightly {
			selected = 1
		}
		root.Append(newSettingsDropdown(i18n.T("Update channel"), []string{i18n.T("Stable"), i18n.T("Nightly")}, selected, func(i int) {
			logUpdateSetting(settings.SetUpdateChannel(string(channels[i])))
			s.m.SetChannel(channels[i])
		}).Widget())
	}
	root.Append(newSettingsToggle(i18n.T("Check for updates automatically"),
		i18n.T("Once a day. GitHub sees your IP address, but nothing about you or your chats."),
		settings.AutoCheckUpdates(), func(on bool) { logUpdateSetting(settings.SetAutoCheckUpdates(on)) }).Widget())

	// Changes arrive from other goroutines, many during a download: one
	// redraw at a time is waiting at most.
	var waiting atomic.Bool
	gone := false
	stop := s.m.Subscribe(func() {
		if waiting.CompareAndSwap(false, true) {
			s.h.Context().Post(func() {
				waiting.Store(false)
				if !gone {
					s.render()
				}
			})
		}
	})
	sc.OnLeave(func() {
		gone = true
		stop()
	})
	s.render()
	return root
}

func (s *updatesSection) render() {
	s.snap = s.m.Snapshot()
	v := updatesViewOf(s.snap, s.m.CanInstall())
	s.shown = v
	s.status.SetText(v.Status)
	s.status.SetVisible(v.Status != "")
	s.progress.SetVisible(v.Busy)
	s.progress.SetFraction(v.Progress)
	if s.action.Label() != v.Label {
		s.action.SetLabel(v.Label)
	}
	// Cancel is not what the section asks for.
	on, off := "themesel-save", "themesel-reset"
	if v.Action == cancelUpdate {
		on, off = off, on
	}
	s.action.RemoveCSSClass(off)
	s.action.AddCSSClass(on)
	s.action.SetSensitive(!v.Off)
	s.notes.SetVisible(v.Notes)
}

func (s *updatesSection) openPage() {
	if s.snap.Release.Page != "" {
		openLinkFn(s.snap.Release.Page)
	}
}

// act runs the main button.
func (s *updatesSection) act() {
	ctx := s.h.Context().Ctx
	switch s.shown.Action {
	case checkUpdate:
		go s.m.Check(ctx)
	case downloadUpdate:
		if s.snap.Offer != updater.Older {
			go s.m.Download(ctx)
			return
		}
		showConfirm(s.h, confirmSpec{
			Title:   i18n.T("Go back to an older version?"),
			Body:    i18n.Tf("Version %s is older than the one you use now. It may not be able to open your chats.", s.snap.Release.Version),
			Confirm: i18n.T("Download older version"), Danger: true, SafeDefault: true,
		}, func(ok, _ bool) {
			if ok {
				go s.m.Download(ctx)
			}
		})
	case cancelUpdate:
		s.m.Cancel()
	case restartForUpdate:
		if !callInProgress(callCtlOf(s.h).call) {
			s.restart()
			return
		}
		showConfirm(s.h, confirmSpec{
			Title:   i18n.T("Restart during your call?"),
			Body:    i18n.T("Restarting Whats4Linux ends the call."),
			Confirm: i18n.T("End call and restart"), Danger: true, SafeDefault: true,
		}, func(ok, _ bool) {
			if ok {
				s.restart()
			}
		})
	case openUpdatePage:
		s.openPage()
	}
}

// restart installs the update and ends the app, which starts the new version.
func (s *updatesSection) restart() {
	h, m := s.h, s.m
	go func() {
		if m.Restart() {
			h.Context().Post(quitForUpdate(h))
		}
	}()
}

// quitForUpdate is a seam for tests.
var quitForUpdate = func(h *Host) func() { return h.u.app.Quit }
