package gtkui

import (
	"errors"
	"syscall"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/updater"
	"github.com/lugvitc/whats4linux/internal/view"
)

// updateAction is what the main button of the updates section does.
type updateAction int

const (
	noUpdateAction updateAction = iota
	checkUpdate
	downloadUpdate
	cancelUpdate
	restartForUpdate
	openUpdatePage
)

// updatesView is what the updates section shows for a state.
type updatesView struct {
	Status   string
	Action   updateAction
	Label    string // of Action's button
	Off      bool   // the button is shown but inactive
	Notes    bool   // the "Release notes" button
	Progress float64
	Busy     bool // show Progress
}

// updatesViewOf says what to show. Without canInstall the user gets the new
// version the way the running one came.
func updatesViewOf(s updater.Snapshot, canInstall bool) updatesView {
	v := updatesView{Action: checkUpdate, Label: i18n.T("Check for updates"), Notes: s.Release.Page != ""}
	ver := s.Release.Version
	switch s.State {
	case updater.Checking:
		v.Status, v.Off = i18n.T("Checking for updates…"), true
	case updater.Current:
		v.Status, v.Notes = i18n.T("You're up to date."), false
	case updater.Available:
		switch {
		case !canInstall:
			v.Status = i18n.Tf("Version %s is out. Update Whats4Linux the way you installed it, for example with your package manager.", ver)
			v.Action, v.Label, v.Notes = openUpdatePage, i18n.T("Open release page"), false
		case s.Offer == updater.Older:
			v.Status = i18n.Tf("The newest stable version is %s. It is older than the version you use now.", ver)
			v.Action, v.Label = downloadUpdate, i18n.T("Download older version")
		default:
			v.Status = i18n.Tf("Version %s is available.", ver)
			v.Action, v.Label = downloadUpdate, i18n.T("Download update")
		}
	case updater.Downloading:
		v.Status, v.Busy = i18n.T("Downloading…"), true
		if s.Total > 0 {
			const mb = 1 << 20
			v.Progress = float64(s.Done) / float64(s.Total)
			v.Status = i18n.Tf("Downloading… %.1f of %.1f MB", float64(s.Done)/mb, float64(s.Total)/mb)
		}
		v.Action, v.Label = cancelUpdate, i18n.T("Cancel")
	case updater.Ready:
		v.Status = i18n.Tf("Version %s is ready. Restart Whats4Linux to use it.", ver)
		v.Action, v.Label = restartForUpdate, i18n.T("Restart now")
	case updater.Restarting:
		v.Status, v.Off = i18n.T("Restarting…"), true
		v.Action, v.Label = restartForUpdate, i18n.T("Restart now")
	}
	if s.Failed != updater.NoStep {
		v.Status = updateErrorText(s.Failed, s.Err)
	}
	return v
}

// updateErrorText explains a failed step. The log has the details.
func updateErrorText(step updater.Step, err error) string {
	if limit, ok := errors.AsType[*updater.RateLimitError](err); ok {
		if limit.Until.IsZero() {
			return i18n.T("GitHub allows no more requests from your network right now. Try again later.")
		}
		return i18n.Tf("GitHub allows no more requests from your network right now. Try again after %s.", view.Clock(limit.Until.Local()))
	}
	switch {
	case errors.Is(err, updater.ErrNoRelease):
		return i18n.T("There is no release on this channel right now. Try again later.")
	case errors.Is(err, updater.ErrNoPackage):
		return i18n.T("This release has no download for your installation.")
	case errors.Is(err, updater.ErrChecksum):
		return i18n.T("The downloaded file is not the one that was released, so it was not installed. Try again later.")
	case errors.Is(err, updater.ErrSignature):
		return i18n.T("The release is not signed by the Whats4Linux project, so it was not installed.")
	case errors.Is(err, syscall.ENOSPC):
		return i18n.T("There is not enough free space for the update.")
	}
	switch step {
	case updater.DownloadStep:
		return i18n.T("The download stopped. Check your connection and try again.")
	case updater.RestartStep:
		return i18n.T("Couldn't install the update. You still have the version you use now.")
	}
	return i18n.T("Couldn't reach GitHub. Check your connection and try again.")
}
