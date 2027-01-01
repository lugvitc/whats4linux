package cmd

import (
	"os"
	"path/filepath"

	waLog "go.mau.fi/whatsmeow/util/log"

	"github.com/lugvitc/whats4linux/internal/misc"
	"github.com/lugvitc/whats4linux/internal/store"
	"github.com/lugvitc/whats4linux/internal/updater"
)

// detectTarget is a seam for tests.
var detectTarget = updater.Detect

// newUpdates returns the updater of a released build. Other builds (local,
// CI, a distribution's own) have none, and a screenshot run must not depend
// on the network.
func newUpdates(build BuildArgs, screenshot, cache string, log waLog.Logger) *updater.Manager {
	ch, ok := updater.BuildChannel(build.BuildType)
	if !ok || screenshot != "" {
		return nil
	}
	return updater.NewManager(updater.NewClient(detectTarget(), updatesDir(cache), log.Infof), build.Version, ch)
}

// updatesDir belongs to the updater, which empties it after an update.
func updatesDir(cache string) string { return filepath.Join(cache, "updates") }

// keepWayBack makes sure that the version before an update can read its
// database again if this one fails (updater.CanGoBack). Run it before the
// backend opens. An error must not keep the app from starting.
func keepWayBack(dirs dataDirs, log waLog.Logger) {
	data, kept := filepath.Join(dirs.config, "data.db"), filepath.Join(updatesDir(dirs.cache), "data.db")
	if updater.CanGoBack() {
		err := misc.EnsurePrivateDir(updatesDir(dirs.cache))
		if err == nil {
			err = store.KeepOlder(data, kept)
		}
		if err != nil {
			log.Warnf("keep the database of the previous version: %v", err)
		}
	}
	back, err := false, error(nil)
	if updater.WentBack() {
		back, err = store.PutBack(data, kept)
	}
	switch {
	case err != nil:
		log.Errorf("return to the database of this version: %v", err)
	case back:
		log.Warnf("returned to the database from before the update")
	}
	if !updater.CanGoBack() {
		_ = os.Remove(kept) // nobody needs the copy any more
	}
}
