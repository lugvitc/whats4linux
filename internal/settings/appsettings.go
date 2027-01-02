package settings

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"

	"github.com/lugvitc/whats4linux/internal/misc"
)

// notificationsKey is the app_settings.json key for the global
// notifications on/off switch.
const notificationsKey = "notifications_enabled"

// notificationsEnabled caches the global notification switch so the hot
// notify path can read it without touching the settings map (which is not
// safe for concurrent access).
var notificationsEnabled atomic.Bool

func init() {
	// Default to enabled until LoadSettings reads the persisted value.
	notificationsEnabled.Store(true)
}

type settings struct {
	mu   sync.Mutex
	path string // app_settings.json; "" until LoadSettings
	data map[string]any
}

var settingsInstance = &settings{
	data: make(map[string]any),
}

// maxAppSettingsFile bounds app_settings.json (matches cmd.bootPrefsMax).
const maxAppSettingsFile = 1 << 20

// LoadSettings reads app_settings.json from the config dir (a missing or
// unparsable file means defaults). A read error (including a symlink,
// non-regular, or oversized file) leaves the current settings intact.
func LoadSettings() error {
	settingsInstance.mu.Lock()
	defer settingsInstance.mu.Unlock()
	path := filepath.Join(misc.ConfigDir, "app_settings.json")
	raw, err := readRegularFileNoFollow(path, maxAppSettingsFile)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	data := map[string]any{}
	_ = json.Unmarshal(raw, &data) // fail silently: defaults
	settingsInstance.path, settingsInstance.data = path, data
	refreshCaches(data)
	return nil
}

func GetSettings() map[string]any {
	return settingsInstance.data
}

// SaveSettings replaces the UI settings snapshot and persists it. Nothing
// changes in memory when the write fails.
func SaveSettings(data map[string]any) error {
	settingsInstance.mu.Lock()
	defer settingsInstance.mu.Unlock()

	// The UI saves its own settings snapshot, which doesn't include
	// backend-owned keys — carry them over so a generic save can't clobber
	// them (that reset the notification switch back to its default).
	newData := make(map[string]any, len(data)+1)
	for k, v := range data {
		newData[k] = v
	}
	for _, k := range []string{notificationsKey, updateChannelKey, autoCheckUpdatesKey, lastUpdateCheckKey} {
		if _, ok := newData[k]; !ok {
			if cur, ok := settingsInstance.data[k]; ok {
				newData[k] = cur
			}
		}
	}
	if err := settingsInstance.writeLocked(newData); err != nil {
		return err
	}
	settingsInstance.data = newData
	// Keep the cached switches in sync with the replaced map.
	refreshCaches(newData)
	return nil
}

// GetNotificationsEnabled reports the global notification switch. Safe for
// concurrent use; defaults to true when the setting was never persisted.
func GetNotificationsEnabled() bool {
	return notificationsEnabled.Load()
}

// SetNotificationsEnabled persists the global notification switch to
// app_settings.json, then updates the cached value. Nothing changes in
// memory when the write fails.
func SetNotificationsEnabled(enabled bool) error {
	settingsInstance.mu.Lock()
	defer settingsInstance.mu.Unlock()

	// Copy-on-write so concurrent GetSettings readers never observe a map
	// mutation mid-flight.
	newData := make(map[string]any, len(settingsInstance.data)+1)
	for k, v := range settingsInstance.data {
		newData[k] = v
	}
	newData[notificationsKey] = enabled
	if err := settingsInstance.writeLocked(newData); err != nil {
		return err
	}
	settingsInstance.data = newData
	notificationsEnabled.Store(enabled)
	return nil
}

// notificationsEnabledFrom extracts the switch from a settings map, defaulting
// to true when unset or of an unexpected type.
func notificationsEnabledFrom(data map[string]any) bool {
	if v, ok := data[notificationsKey]; ok {
		if b, ok := v.(bool); ok {
			return b
		}
	}
	return true
}

// writeLocked persists data to disk atomically: it encodes first, writes a
// temp file in the same directory, fsyncs it and renames it over
// app_settings.json, so a failure at any step leaves the old file intact.
// The caller must hold settingsInstance.mu.
func (s *settings) writeLocked(data map[string]any) error {
	if s.path == "" {
		return errors.New("settings store is not initialised")
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	dir := filepath.Dir(s.path)
	if err := misc.EnsurePrivateDir(dir); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".app_settings-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, werr := tmp.Write(append(raw, '\n'))
	serr := tmp.Sync()
	cerr := tmp.Close()
	if err := errors.Join(werr, serr, cerr); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Chmod(name, 0o600); err != nil { // private to the user
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, s.path); err != nil {
		_ = os.Remove(name)
		return err
	}
	if d, err := os.Open(dir); err == nil { // persist the rename (best effort)
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}

// CloseSettings detaches the settings file; later writes fail until the
// next LoadSettings.
func CloseSettings() error {
	settingsInstance.mu.Lock()
	defer settingsInstance.mu.Unlock()
	settingsInstance.path = ""
	return nil
}
