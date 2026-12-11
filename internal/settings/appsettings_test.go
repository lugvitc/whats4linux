package settings

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/lugvitc/whats4linux/internal/misc"
)

func withConfigDir(t *testing.T) string {
	t.Helper()
	orig := misc.ConfigDir
	misc.ConfigDir = t.TempDir()
	t.Cleanup(func() {
		_ = CloseSettings()
		settingsInstance.data = map[string]any{}
		notificationsEnabled.Store(true)
		misc.ConfigDir = orig
	})
	return misc.ConfigDir
}

func TestAppSettingsRoundTrip(t *testing.T) {
	dir := withConfigDir(t)
	if err := SetNotificationsEnabled(false); err == nil {
		t.Fatal("write before LoadSettings succeeded")
	}
	LoadSettings()
	if !GetNotificationsEnabled() {
		t.Fatal("notifications default to enabled")
	}
	if err := SetNotificationsEnabled(false); err != nil {
		t.Fatal(err)
	}
	// A UI snapshot without the backend-owned key keeps it.
	if err := SaveSettings(map[string]any{"theme": "dark"}); err != nil {
		t.Fatal(err)
	}
	if GetNotificationsEnabled() || GetSettings()["theme"] != "dark" {
		t.Fatalf("settings %+v", GetSettings())
	}
	raw, err := os.ReadFile(filepath.Join(dir, "app_settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	var onDisk map[string]any
	if err := json.Unmarshal(raw, &onDisk); err != nil || onDisk[notificationsKey] != false || onDisk["theme"] != "dark" {
		t.Fatalf("on disk %s %v", raw, err)
	}
	if err := CloseSettings(); err != nil {
		t.Fatal(err)
	}
	if err := CloseSettings(); err != nil {
		t.Fatal("second close")
	}
	// Reload picks the persisted switch up.
	notificationsEnabled.Store(true)
	LoadSettings()
	if GetNotificationsEnabled() {
		t.Fatal("persisted switch not loaded")
	}
}

func TestNotificationsEnabledFrom(t *testing.T) {
	cases := []struct {
		in   map[string]any
		want bool
	}{
		{nil, true},
		{map[string]any{notificationsKey: false}, false},
		{map[string]any{notificationsKey: true}, true},
		{map[string]any{notificationsKey: "no"}, true},
	}
	for _, c := range cases {
		if got := notificationsEnabledFrom(c.in); got != c.want {
			t.Errorf("%v -> %v", c.in, got)
		}
	}
}

func TestCustomCSSAndLogLevel(t *testing.T) {
	withConfigDir(t)
	if GetCustomCSS() != "" {
		t.Fatal("no custom.css yet")
	}
	if err := SetCustomCSS("window { color: red; }"); err != nil {
		t.Fatal(err)
	}
	if GetCustomCSS() != "window { color: red; }" {
		t.Fatal("custom.css round trip")
	}
	orig := s
	t.Cleanup(func() { s = orig })
	s = _settings{Debug: true}
	if GetLogLevel() != "DEBUG" || !s.GetDebug() {
		t.Error("debug")
	}
	s = _settings{}
	if GetLogLevel() != "INFO" {
		t.Error("default level")
	}
	s = _settings{LogLevel: "WARN"}
	if GetLogLevel() != "WARN" {
		t.Error("explicit level")
	}
}

func TestFailedWritesChangeNothing(t *testing.T) {
	withConfigDir(t)
	LoadSettings()
	if err := SaveSettings(map[string]any{"theme": "light"}); err != nil {
		t.Fatal(err)
	}
	// Make the next write fail: close the file behind the store's back.
	if err := settingsInstance.f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := SetNotificationsEnabled(false); err == nil {
		t.Fatal("write to a closed file succeeded")
	}
	if !GetNotificationsEnabled() || GetSettings()[notificationsKey] != nil {
		t.Fatal("failed SetNotificationsEnabled changed state")
	}
	if err := SaveSettings(map[string]any{"theme": "dark", notificationsKey: false}); err == nil {
		t.Fatal("write to a closed file succeeded")
	}
	if GetSettings()["theme"] != "light" || !GetNotificationsEnabled() {
		t.Fatalf("failed SaveSettings changed state: %+v", GetSettings())
	}
	settingsInstance.f = nil
}
