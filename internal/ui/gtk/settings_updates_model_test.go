package gtkui

import (
	"errors"
	"fmt"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/updater"
	"github.com/lugvitc/whats4linux/internal/view"
)

func TestUpdatesView(t *testing.T) {
	rel := updater.Release{Version: "0.2.0", Page: "https://x"}
	for _, c := range []struct {
		name     string
		snap     updater.Snapshot
		packaged bool
		want     updatesView
	}{
		{"start", updater.Snapshot{}, false, updatesView{Action: checkUpdate, Label: "Check for updates"}},
		{"checking", updater.Snapshot{State: updater.Checking}, false, updatesView{Status: "Checking for updates…", Action: checkUpdate, Label: "Check for updates", Off: true}},
		{"current", updater.Snapshot{State: updater.Current, Release: rel}, false, updatesView{Status: "You're up to date.", Action: checkUpdate, Label: "Check for updates"}},
		{"update", updater.Snapshot{State: updater.Available, Offer: updater.Update, Release: rel}, false,
			updatesView{Status: "Version 0.2.0 is available.", Action: downloadUpdate, Label: "Download update", Notes: true}},
		{"other channel", updater.Snapshot{State: updater.Available, Offer: updater.Switch, Release: rel}, false,
			updatesView{Status: "Version 0.2.0 is available.", Action: downloadUpdate, Label: "Download update", Notes: true}},
		{"older", updater.Snapshot{State: updater.Available, Offer: updater.Older, Release: rel}, false,
			updatesView{Status: "The newest stable version is 0.2.0. It is older than the version you use now.", Action: downloadUpdate, Label: "Download older version", Notes: true}},
		{"package", updater.Snapshot{State: updater.Available, Offer: updater.Update, Release: rel}, true,
			updatesView{Status: "Version 0.2.0 is out. Update Whats4Linux the way you installed it, for example with your package manager.", Action: openUpdatePage, Label: "Open release page"}},
		{"download begins", updater.Snapshot{State: updater.Downloading, Release: rel}, false,
			updatesView{Status: "Downloading…", Action: cancelUpdate, Label: "Cancel", Busy: true, Notes: true}},
		{"download", updater.Snapshot{State: updater.Downloading, Release: rel, Done: 5 << 20, Total: 20 << 20}, false,
			updatesView{Status: "Downloading… 5.0 of 20.0 MB", Action: cancelUpdate, Label: "Cancel", Busy: true, Notes: true, Progress: 0.25}},
		{"ready", updater.Snapshot{State: updater.Ready, Release: rel}, false,
			updatesView{Status: "Version 0.2.0 is ready. Restart Whats4Linux to use it.", Action: restartForUpdate, Label: "Restart now", Notes: true}},
		{"restarting", updater.Snapshot{State: updater.Restarting, Release: rel}, false,
			updatesView{Status: "Restarting…", Action: restartForUpdate, Label: "Restart now", Off: true, Notes: true}},
		{"restart failed", updater.Snapshot{State: updater.Ready, Release: rel, Failed: updater.RestartStep, Err: errors.New("x")}, false,
			updatesView{Status: "Couldn't install the update. You still have the version you use now.", Action: restartForUpdate, Label: "Restart now", Notes: true}},
	} {
		if got := updatesViewOf(c.snap, !c.packaged); got != c.want {
			t.Errorf("%s:\n got %+v\nwant %+v", c.name, got, c.want)
		}
	}
}

func TestUpdateErrorTexts(t *testing.T) {
	until := time.Date(2027, 1, 1, 15, 4, 0, 0, time.Local)
	secret := errors.New("dial tcp 10.0.0.1:443: /home/someone/.cache")
	for _, c := range []struct {
		step updater.Step
		err  error
		want string // part of the text
	}{
		{updater.CheckStep, &updater.RateLimitError{Until: until}, "Try again after " + view.Clock(until) + "."},
		{updater.CheckStep, &updater.RateLimitError{}, "Try again later."},
		{updater.CheckStep, fmt.Errorf("x: %w", updater.ErrNoRelease), "no release on this channel"},
		{updater.DownloadStep, updater.ErrNoPackage, "no download for your installation"},
		{updater.DownloadStep, fmt.Errorf("x: %w", updater.ErrChecksum), "not the one that was released"},
		{updater.DownloadStep, updater.ErrSignature, "not signed"},
		{updater.DownloadStep, fmt.Errorf("write: %w", syscall.ENOSPC), "not enough free space"},
		{updater.DownloadStep, updater.ErrStalled, "The download stopped."},
		{updater.CheckStep, secret, "Couldn't reach GitHub."},
		{updater.RestartStep, secret, "You still have the version"},
	} {
		got := updateErrorText(c.step, c.err)
		if !strings.Contains(got, c.want) || strings.Contains(got, "/home/") {
			t.Errorf("%v: %q, want %q", c.err, got, c.want)
		}
	}
}
