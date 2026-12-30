// Package desktop installs the Linux desktop entry and icon used by Plasma
// and other Wayland compositors to match a window to its application icon.
package desktop

import (
	"bytes"
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// AppID is the desktop file name and the GTK application ID.
const AppID = "net.lugvitc.whats4linux"

//go:embed appicon.png
var appIcon []byte

// Integrate writes the user's desktop entry and icon when needed. It is a
// no-op for AppImages, which AppRun integrates, and on non-Linux systems.
func Integrate() error {
	return integrate(os.Getenv, os.Executable)
}

func integrate(getenv func(string) string, executable func() (string, error)) error {
	if runtime.GOOS != "linux" {
		return nil
	}
	if getenv("APPIMAGE") != "" || getenv("WHATS4LINUX_NO_DESKTOP_INTEGRATION") != "" {
		return nil
	}
	data := dataDir(getenv)
	if data == "" {
		return nil
	}
	execPath, err := executable()
	if err != nil {
		return fmt.Errorf("desktop integration: locate executable: %w", err)
	}
	if execPath == "" {
		return nil
	}
	execPath, err = filepath.Abs(execPath)
	if err != nil {
		return fmt.Errorf("desktop integration: resolve executable: %w", err)
	}

	apps := filepath.Join(data, "applications")
	icons := filepath.Join(data, "icons", "hicolor", "512x512", "apps")
	if err := os.MkdirAll(apps, 0o755); err != nil {
		return fmt.Errorf("desktop integration: %w", err)
	}
	if err := os.MkdirAll(icons, 0o755); err != nil {
		return fmt.Errorf("desktop integration: %w", err)
	}

	iconPath := filepath.Join(icons, AppID+".png")
	desktopPath := filepath.Join(apps, AppID+".desktop")
	desktopData := []byte(desktopEntry(execPath, iconPath))
	if !hasContent(desktopPath, desktopData) {
		if err := writeAtomic(desktopPath, desktopData, 0o644); err != nil {
			return fmt.Errorf("desktop integration: write entry: %w", err)
		}
	}
	if !hasContent(iconPath, appIcon) {
		if err := writeAtomic(iconPath, appIcon, 0o644); err != nil {
			return fmt.Errorf("desktop integration: write icon: %w", err)
		}
	}
	return nil
}

func dataDir(getenv func(string) string) string {
	if data := getenv("XDG_DATA_HOME"); filepath.IsAbs(data) {
		return data
	}
	if home := getenv("HOME"); filepath.IsAbs(home) {
		return filepath.Join(home, ".local", "share")
	}
	return ""
}

func desktopEntry(execPath, iconPath string) string {
	return "[Desktop Entry]\n" +
		"Type=Application\n" +
		"Name=Whats4Linux\n" +
		"Comment=Send messages and make calls from your desktop\n" +
		"Exec=" + QuoteExecArg(execPath) + "\n" +
		"Icon=" + escapeDesktopString(iconPath) + "\n" +
		"Terminal=false\n" +
		"Categories=Network;InstantMessaging;Chat;\n" +
		"StartupNotify=true\n" +
		"StartupWMClass=whats4linux\n"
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

func hasContent(path string, want []byte) bool {
	got, err := os.ReadFile(path)
	return err == nil && bytes.Equal(got, want)
}

func writeAtomic(path string, data []byte, mode os.FileMode) error {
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

// execReserved are the characters that force quoting in an Exec argument
// (Desktop Entry spec, "The Exec key").
const execReserved = " \t\n\"'\\><~|&;$*?#()`"

// QuoteExecArg encodes one Exec argument: quoted when it has reserved
// characters (inside quotes " ` $ \ are backslash-escaped), then every %
// doubled (field codes), then string-escaped for the key file (\ → \\,
// newline/tab/CR → \n \t \r).
func QuoteExecArg(s string) string {
	if s == "" {
		s = `""`
	} else if strings.ContainsAny(s, execReserved) {
		var q strings.Builder
		q.WriteByte('"')
		for i := 0; i < len(s); i++ { // bytes: the escaped characters are ASCII
			if strings.IndexByte("\"`$\\", s[i]) >= 0 {
				q.WriteByte('\\')
			}
			q.WriteByte(s[i])
		}
		q.WriteByte('"')
		s = q.String()
	}
	s = strings.ReplaceAll(s, "%", "%%")
	return strings.NewReplacer(`\`, `\\`, "\n", `\n`, "\t", `\t`, "\r", `\r`).Replace(s)
}
