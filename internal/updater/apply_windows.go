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

// Apply launches a detached cmd.exe trampoline that waits for the current
// process to exit (preventing locked-DLL races) before invoking the NSIS
// installer silently. For portable ZIP downloads, it reveals the file in
// Explorer and returns shouldQuit=false.
func Apply(downloadedPath string) (shouldQuit bool, err error) {
	if strings.HasSuffix(strings.ToLower(downloadedPath), ".exe") {
		pid := strconv.Itoa(os.Getpid())
		// Wait up to 60s for the current process to exit before launching installer /S.
		script := fmt.Sprintf(
			`for /L %%i in (1,1,60) do (tasklist /FI "PID eq %s" 2>nul | find "%s" >nul || (start "" "%s" /S & exit /b 0)) & timeout /t 1 /nobreak >nul) & start "" "%s" /S`,
			pid, pid, downloadedPath, downloadedPath,
		)
		cmd := exec.Command("cmd.exe", "/C", script)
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
