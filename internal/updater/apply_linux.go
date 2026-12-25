//go:build linux

package updater

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func detectInstalled() bool {
	return os.Getenv("APPIMAGE") != ""
}

// Apply replaces $APPIMAGE atomically when running from an AppImage and
// returns shouldQuit=true. Otherwise it marks the downloaded file executable
// and opens its containing directory via xdg-open.
func Apply(downloadedPath string) (shouldQuit bool, err error) {
	if strings.HasSuffix(strings.ToLower(downloadedPath), ".appimage") {
		if err := os.Chmod(downloadedPath, 0o755); err != nil {
			return false, err
		}
		if target := os.Getenv("APPIMAGE"); target != "" {
			if err := replaceFile(downloadedPath, target); err != nil {
				return false, err
			}
			_ = exec.Command(target).Start()
			return true, nil
		}
	}
	if err := exec.Command("xdg-open", filepath.Dir(downloadedPath)).Start(); err != nil {
		return false, err
	}
	return false, nil
}

func replaceFile(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	dir := filepath.Dir(dst)
	tmp, err := os.CreateTemp(dir, ".w4l-appimage-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	in, err := os.Open(src)
	if err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	_, cerr := io.Copy(tmp, in)
	_ = in.Close()
	if err := errors.Join(cerr, tmp.Close()); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Chmod(tmpPath, 0o755); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, dst); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	_ = os.Remove(src)
	return nil
}
