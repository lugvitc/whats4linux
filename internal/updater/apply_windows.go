//go:build windows

package updater

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// detectInstalled reports whether the running binary is inside an NSIS
// per-user installation (uninstall.exe sits in the parent of bin/).
func detectInstalled() bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	parent := filepath.Dir(filepath.Dir(exe))
	_, err = os.Stat(filepath.Join(parent, "uninstall.exe"))
	return err == nil
}

// windowsInstallerCmd constructs an injection-safe PowerShell trampoline that
// waits for pid to exit (up to 60s) before starting installerPath silently.
// Dynamic values are passed via environment variables so the command script is
// completely static and never parses path metacharacters.
func windowsInstallerCmd(pid int, installerPath string) *exec.Cmd {
	const script = `Wait-Process -Id ([int]$env:W4L_WAIT_PID) -Timeout 60 -ErrorAction SilentlyContinue; Start-Process -FilePath $env:W4L_INSTALLER_PATH -ArgumentList '/S'`
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command", script)
	cmd.Env = append(os.Environ(),
		"W4L_WAIT_PID="+strconv.Itoa(pid),
		"W4L_INSTALLER_PATH="+installerPath,
	)
	return cmd
}

// Apply launches a detached PowerShell trampoline that waits for the current
// process to exit (preventing locked-DLL races) before invoking the NSIS
// installer silently. For portable ZIP downloads, it reveals the file in
// Explorer and returns shouldQuit=false.
func Apply(downloadedPath string) (shouldQuit bool, err error) {
	if strings.HasSuffix(strings.ToLower(downloadedPath), ".exe") {
		cmd := windowsInstallerCmd(os.Getpid(), downloadedPath)
		if err := cmd.Start(); err != nil {
			return false, fmt.Errorf("updater: launch installer helper: %w", err)
		}
		return true, nil
	}
	if err := exec.Command("explorer", "/select,"+downloadedPath).Start(); err != nil {
		return false, err
	}
	return false, nil
}
