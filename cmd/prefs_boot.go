package cmd

// prefs_boot.go: the saved preferences that must act before GTK starts.
// Only the renderer is read here: GTK picks its renderer when it creates
// the first window, before the backend (and its SettingsService) exists.
// The saved language and theme are applied by the UI itself (gtkui
// loadSavedSettings, before the window is built), from the backend.

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"syscall"

	"github.com/lugvitc/whats4linux/internal/misc"
	"github.com/lugvitc/whats4linux/internal/model"
)

// bootPrefsMax bounds app_settings.json as read at boot (the settings
// package writes far less; a larger file is not ours to parse).
const bootPrefsMax = 1 << 20

// bootPrefs are the preferences applied before GTK starts.
type bootPrefs struct {
	Renderer string // one of model.Renderers; "" = unset or invalid
}

// bootPrefsFile is app_settings.json in the config dir.
func bootPrefsFile() string { return filepath.Join(misc.ConfigDir, "app_settings.json") }

// readBootPrefs reads path (app_settings.json). Anything wrong — missing,
// a symlink or other non-regular file, larger than bootPrefsMax,
// unreadable, not a JSON object, a value of the wrong type or not one of
// model.Renderers — leaves the field empty: a broken file never stops
// the app from starting. Disk I/O; called before the GTK main loop.
func readBootPrefs(path string) bootPrefs {
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > bootPrefsMax {
		return bootPrefs{}
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return bootPrefs{}
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		return bootPrefs{} // swapped after the Lstat
	}
	data, err := io.ReadAll(io.LimitReader(f, bootPrefsMax+1))
	if err != nil || len(data) > bootPrefsMax {
		return bootPrefs{}
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(data, &m) != nil {
		return bootPrefs{}
	}
	var p bootPrefs
	var r string
	if json.Unmarshal(m["renderer"], &r) == nil && slices.Contains(model.Renderers, r) {
		p.Renderer = r
	}
	return p
}

// bootRealOptions applies the boot preferences of the real run to cfg
// (fake runs keep GTK's automatic choice, for reproducible screenshots).
func bootRealOptions(cfg *gtkConfig) {
	applyDefaultRenderer(&cfg.opts, readBootPrefs(bootPrefsFile()).Renderer, lookupEnv, setEnv)
}
