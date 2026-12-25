//go:build darwin

package updater

import "os/exec"

func detectInstalled() bool { return false }

// Apply reveals the downloaded macOS archive in Finder.
func Apply(downloadedPath string) (shouldQuit bool, err error) {
	if err := exec.Command("open", "-R", downloadedPath).Start(); err != nil {
		return false, err
	}
	return false, nil
}
