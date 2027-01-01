// Package desktop installs the Linux desktop entry and icon used by Plasma
// and other Wayland compositors to match a window to its application icon.
package desktop

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/packaging"
)

// AppID is the desktop file name and the GTK application ID.
const AppID = "net.lugvitc.whats4linux"

// Integrate registers a standalone Linux executable or AppImage. Native
// packages supply their own launcher, sometimes pointing to a wrapper.
func Integrate() error {
	return integrate(os.Getenv, os.Executable)
}

func integrate(getenv func(string) string, executable func() (string, error)) error {
	if runtime.GOOS != "linux" || getenv("WHATS4LINUX_NO_DESKTOP_INTEGRATION") != "" ||
		getenv("FLATPAK_ID") != "" || getenv("SNAP") != "" {
		return nil
	}
	if _, err := os.Stat("/.flatpak-info"); err == nil {
		return nil
	}
	data := dataDir(getenv)
	if data == "" || !utf8.ValidString(data) {
		return nil
	}
	// AppRun invokes the bundled loader. Only APPIMAGE, never that
	// loader or its temporary mount, should appear in the launcher.
	execPath := getenv("APPIMAGE")
	if execPath == "" {
		if getenv("APPDIR") != "" {
			return nil
		}
		var err error
		execPath, err = executable()
		if err != nil {
			return fmt.Errorf("locate executable: %w", err)
		}
	} else if fi, err := os.Stat(execPath); err != nil || !fi.Mode().IsRegular() {
		return nil
	}
	if !filepath.IsAbs(execPath) || !utf8.ValidString(execPath) || TemporaryExecutable(execPath, getenv) {
		return nil
	}
	if packaged(getenv, data, execPath) {
		return nil
	}

	apps := filepath.Join(data, "applications")
	icons := filepath.Join(data, "icons", "hicolor", "512x512", "apps")
	iconPath := filepath.Join(icons, AppID+".png")
	desktopPath := filepath.Join(apps, AppID+".desktop")
	desktopData := []byte(desktopEntry(execPath, iconPath))
	entry, ok, err := existing(desktopPath)
	if !ok || err != nil {
		return err
	}
	icon, ok, err := existing(iconPath)
	if !ok || err != nil {
		return err
	}
	if bytes.Equal(entry, desktopData) && bytes.Equal(icon, packaging.Icon) {
		return nil
	}
	// Preserve an existing pair if either file was edited. A previously
	// installed identical icon can be reused when the launcher is missing.
	if entry != nil {
		if !managed(entry, icon) {
			return nil
		}
	} else if icon != nil && !bytes.Equal(icon, packaging.Icon) {
		return nil
	}
	// Publish the launcher last. Desktop watchers can load the icon as
	// soon as the new entry becomes visible.
	if !bytes.Equal(icon, packaging.Icon) {
		if err := writeAtomic(iconPath, packaging.Icon, 0o644); err != nil {
			return fmt.Errorf("write icon: %w", err)
		}
	}
	if !bytes.Equal(entry, desktopData) {
		return writeAtomic(desktopPath, desktopData, 0o644)
	}
	return nil
}

// A user entry would take precedence over an installed package, including
// a Nix profile's wrapper. Ignore the private data directory AppRun adds.
func packaged(getenv func(string) string, data, exe string) bool {
	dirs := getenv("XDG_DATA_DIRS")
	if dirs == "" {
		dirs = "/usr/local/share:/usr/share"
	}
	search := filepath.SplitList(dirs)
	if bin := filepath.Dir(exe); filepath.Base(bin) == "bin" {
		search = append(search, filepath.Join(filepath.Dir(bin), "share"))
	}
	bundle := filepath.Join(getenv("APPDIR"), "usr", "share")
	for _, dir := range search {
		dir = filepath.Clean(dir)
		if !filepath.IsAbs(dir) || dir == data || dir == bundle {
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, "applications", AppID+".desktop")); err == nil {
			return true
		}
	}
	return false
}

func dataDir(getenv func(string) string) string {
	if data := getenv("XDG_DATA_HOME"); filepath.IsAbs(data) {
		return filepath.Clean(data)
	}
	if home := getenv("HOME"); filepath.IsAbs(home) {
		return filepath.Join(home, ".local", "share")
	}
	return ""
}

const marker = "X-Whats4Linux-Managed="

// desktopEntry is the launcher of the packages for this executable and icon.
func desktopEntry(execPath, iconPath string) string {
	var b strings.Builder
	for line := range strings.Lines(packaging.DesktopEntry) {
		switch key, _, _ := strings.Cut(line, "="); key {
		case "Exec":
			line = "Exec=" + ExecCommand(execPath) + "\n"
		case "Icon":
			line = "Icon=" + escapeDesktopString(iconPath) + "\n"
		}
		b.WriteString(line)
	}
	body := b.String()
	return body + marker + digest([]byte(body)) + ":" + digest(packaging.Icon) + "\n"
}

func digest(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

// A marker alone survives manual edits. Remember both original files so
// a move or an upgrade can refresh only an unmodified installation.
func managed(entry, icon []byte) bool {
	body, hashes, ok := strings.Cut(string(entry), "\n"+marker)
	if !ok {
		return false
	}
	entryHash, iconHash, ok := strings.Cut(strings.TrimSuffix(hashes, "\n"), ":")
	return ok && len(iconHash) == 2*sha256.Size && entryHash == digest([]byte(body+"\n")) &&
		(icon == nil || iconHash == digest(icon))
}

// escapeDesktopString encodes a Desktop Entry string value: backslashes, the
// control characters the key file format escapes, and leading whitespace.
func escapeDesktopString(s string) string {
	s = strings.NewReplacer(`\`, `\\`, "\n", `\n`, "\t", `\t`, "\r", `\r`).Replace(s)
	if strings.HasPrefix(s, " ") {
		s = `\s` + s[1:]
	}
	return s
}

// Missing is distinct from an empty file. Leave symlinks, non-regular
// files and anything larger than our generated files alone.
func existing(path string) (data []byte, ok bool, err error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, true, nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > 1<<20 {
		return nil, false, err
	}
	data, err = os.ReadFile(path)
	return data, err == nil, err
}

func writeAtomic(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Rename(name, path)
	}
	if werr != nil {
		os.Remove(name)
	}
	return werr
}
