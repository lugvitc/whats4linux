//go:build windows

package updater

import (
	"os"
	"os/exec"
	"path/filepath"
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

// Apply launches the NSIS installer silently and returns shouldQuit=true so
// the running process exits before its DLLs/exe are replaced. For portable ZIP
// downloads, it reveals the file in Explorer and returns shouldQuit=false.
func Apply(downloadedPath string) (shouldQuit bool, err error) {
	if strings.HasSuffix(strings.ToLower(downloadedPath), ".exe") {
		cmd := exec.Command(downloadedPath, "/S")
		if err := cmd.Start(); err != nil {
			return false, err
		}
		return true, nil
	}
	if err := exec.Command("explorer", "/select,"+downloadedPath).Start(); err != nil {
		return false, err
	}
	return false, nil
}
