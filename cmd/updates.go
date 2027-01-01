package cmd

import (
	"path/filepath"

	waLog "go.mau.fi/whatsmeow/util/log"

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
	dir := filepath.Join(cache, "updates")
	return updater.NewManager(updater.NewClient(detectTarget(), dir, log.Infof), build.Version, ch)
}
