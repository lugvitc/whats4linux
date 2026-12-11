package misc

import (
	"os"
	"os/exec"
	"path/filepath"
)

// StartSystray launches the whats4linux_tray helper next to the executable
// (or under $APPDIR/usr/bin in an AppImage) and reaps it when it exits.
func StartSystray() error {
	var baseDir string

	if appDir := os.Getenv("APPDIR"); appDir != "" {
		baseDir = filepath.Join(appDir, "usr", "bin")
	} else {
		exePath, err := os.Executable()
		if err != nil {
			return err
		}
		baseDir = filepath.Dir(exePath)
	}

	trayPath := filepath.Join(baseDir, "whats4linux_tray")

	cmd := exec.Command(trayPath)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	if err := cmd.Start(); err != nil {
		return err
	}
	// Reap the helper when it exits (no zombie for the app's lifetime).
	go func() { _ = cmd.Wait() }()
	return nil
}
