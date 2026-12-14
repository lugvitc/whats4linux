package misc

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"

	"github.com/lugvitc/whats4linux/shared/socket"
)

// StartSystray launches the whats4linux_tray helper next to the executable
// (or under $APPDIR/usr/bin in an AppImage) and reaps it when it exits. The
// helper runs with env (nil = this process's environment) and is told the
// socket the app listens on ($WHATS4LINUX_SOCKET), so both sides agree
// even on a last-resort temp path.
func StartSystray(env []string) error {
	cmd, err := systrayCommand(os.Getenv, os.Executable, socket.UDSPath, env)
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	// Reap the helper when it exits (no zombie for the app's lifetime).
	go func() { _ = cmd.Wait() }()
	return nil
}

// systrayCommand builds the helper command for the socket at sockPath,
// with env (nil = this process's environment; env is not modified).
func systrayCommand(getenv func(string) string, executable func() (string, error), sockPath string, env []string) (*exec.Cmd, error) {
	var baseDir string
	if appDir := getenv("APPDIR"); appDir != "" {
		baseDir = filepath.Join(appDir, "usr", "bin")
	} else {
		exePath, err := executable()
		if err != nil {
			return nil, err
		}
		baseDir = filepath.Dir(exePath)
	}
	cmd := exec.Command(filepath.Join(baseDir, "whats4linux_tray"))
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if env == nil {
		env = os.Environ()
	}
	cmd.Env = append(slices.Clip(env), socket.EnvPath+"="+sockPath)
	return cmd, nil
}
