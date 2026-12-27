//go:build linux

package updater

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

func detectInstalled() bool {
	return os.Getenv("APPIMAGE") != ""
}

// Apply replaces $APPIMAGE atomically (keeping a .bak backup for rollback),
// waits for the current process to exit before launching the replacement so
// single-instance locks never collide, and returns any launch failure while
// restoring the backup. For non-AppImage downloads it reveals the directory.
func Apply(downloadedPath string) (shouldQuit bool, err error) {
	if strings.HasSuffix(strings.ToLower(downloadedPath), ".appimage") {
		if err := os.Chmod(downloadedPath, 0o755); err != nil {
			return false, err
		}
		if target := os.Getenv("APPIMAGE"); target != "" {
			backupPath := target + ".bak"
			if err := copyFile(target, backupPath); err != nil {
				return false, fmt.Errorf("updater: backup current AppImage: %w", err)
			}
			if err := replaceFile(downloadedPath, target); err != nil {
				return false, fmt.Errorf("updater: replace AppImage: %w", err)
			}
			pid := strconv.Itoa(os.Getpid())
			cmd := exec.Command("sh", "-c", `while kill -0 "$1" 2>/dev/null; do sleep 0.1; done; exec "$2"`, "_", pid, target)
			if err := cmd.Start(); err != nil {
				// Restore previous AppImage so the user is never left broken.
				_ = replaceFile(backupPath, target)
				return false, fmt.Errorf("updater: restart failed (previous version restored): %w", err)
			}
			return true, nil
		}
	}
	if err := exec.Command("xdg-open", filepath.Dir(downloadedPath)).Start(); err != nil {
		return false, err
	}
	return false, nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".w4l-bak-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	_, cerr := io.Copy(tmp, in)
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
	return nil
}

func replaceFile(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return os.Chmod(dst, 0o755)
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
