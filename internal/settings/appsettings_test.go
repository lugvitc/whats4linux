package settings

import (
	"bytes"
	"encoding/json"
	"errors"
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
	if err := SetNotificationsEnabled(true); err == nil {
		t.Fatal("write after close succeeded")
	}
	// Reload picks the persisted switch up.
	notificationsEnabled.Store(true)
	LoadSettings()
	if GetNotificationsEnabled() {
		t.Fatal("persisted switch not loaded")
	}
}

func TestLoadSettingsReadError(t *testing.T) {
	dir := withConfigDir(t)
	LoadSettings()
	settingsInstance.data["theme"] = "dark"
	if err := os.Mkdir(filepath.Join(dir, "app_settings.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := LoadSettings(); err == nil {
		t.Fatal("directory in place of settings file was accepted")
	}
	if GetSettings()["theme"] != "dark" {
		t.Fatal("read error changed the current settings")
	}
}

func TestLoadSettingsHardening(t *testing.T) {
	dir := withConfigDir(t)
	if err := LoadSettings(); err != nil {
		t.Fatal(err)
	}
	settingsInstance.data["theme"] = "dark"
	path := filepath.Join(dir, "app_settings.json")

	// Symlink refused; current settings untouched.
	target := filepath.Join(t.TempDir(), "secret.json")
	if err := os.WriteFile(target, []byte(`{"theme":"leaked"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	if err := LoadSettings(); !errors.Is(err, ErrSymlink) {
		t.Fatalf("symlink app_settings.json: %v, want ErrSymlink", err)
	}
	if GetSettings()["theme"] != "dark" {
		t.Fatal("symlink error changed current settings")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}

	// Oversized file refused; current settings untouched.
	big := append([]byte(`{"theme":"big","pad":"`), bytes.Repeat([]byte("x"), maxAppSettingsFile)...)
	big = append(big, '"', '}')
	if err := os.WriteFile(path, big, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := LoadSettings(); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("oversized app_settings.json: %v, want ErrTooLarge", err)
	}
	if GetSettings()["theme"] != "dark" {
		t.Fatal("oversized error changed current settings")
	}

	// Malformed JSON falls back to defaults without error/panic.
	if err := os.WriteFile(path, []byte(`{not json`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := LoadSettings(); err != nil {
		t.Fatalf("malformed app_settings.json returned error: %v", err)
	}
	if len(GetSettings()) != 0 {
		t.Fatalf("expected defaults for malformed JSON, got %+v", GetSettings())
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
	dir := withConfigDir(t)
	LoadSettings()
	if err := SaveSettings(map[string]any{"theme": "light"}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "app_settings.json")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// An unencodable value fails before anything touches the disk.
	if err := SaveSettings(map[string]any{"theme": "dark", "bad": make(chan int)}); err == nil {
		t.Fatal("unencodable settings saved")
	}
	after, _ := os.ReadFile(path)
	if string(after) != string(before) || GetSettings()["theme"] != "light" {
		t.Fatalf("failed encode changed state: %s %+v", after, GetSettings())
	}
	// A write that cannot create its temp file leaves file and state as they were.
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if os.Geteuid() != 0 {
		if err := SetNotificationsEnabled(false); err == nil {
			t.Fatal("write into a read-only dir succeeded")
		}
		if !GetNotificationsEnabled() || GetSettings()[notificationsKey] != nil {
			t.Fatal("failed SetNotificationsEnabled changed state")
		}
		if after, _ := os.ReadFile(path); string(after) != string(before) {
			t.Fatalf("old file changed: %s", after)
		}
	}
	_ = os.Chmod(dir, 0o700)
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("temp files left behind: %v", entries)
	}
	// The rename target being a directory fails after the temp file is written.
	if err := CloseSettings(); err != nil {
		t.Fatal(err)
	}
	if err := SaveSettings(map[string]any{"x": 1}); err == nil {
		t.Fatal("write after CloseSettings succeeded")
	}
	other := filepath.Join(t.TempDir(), "cfg")
	if err := os.MkdirAll(filepath.Join(other, "app_settings.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	misc.ConfigDir = other
	if err := LoadSettings(); err == nil {
		t.Error("unreadable app_settings.json was accepted")
	}
	settingsInstance.path = filepath.Join(other, "app_settings.json")
	if err := SetNotificationsEnabled(false); err == nil {
		t.Fatal("rename onto a directory succeeded")
	}
	if entries, _ := os.ReadDir(other); len(entries) != 1 {
		t.Fatalf("temp file left after a failed rename: %v", entries)
	}
}

// I3: the first settings write creates a missing config dir private (0700),
// and a custom.css write does too.
func TestSettingsWriteCreatesPrivateConfigDir(t *testing.T) {
	withConfigDir(t)
	cfg := filepath.Join(misc.ConfigDir, "fresh")
	misc.ConfigDir = cfg
	LoadSettings()
	if err := SetNotificationsEnabled(false); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(cfg)
	if err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("config dir %v %v", fi, err)
	}
	css := filepath.Join(t.TempDir(), "css-cfg")
	misc.ConfigDir = css
	if err := SetCustomCSS("a{}"); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(css); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("css config dir %v %v", fi, err)
	}
	// A file where the dir should be fails cleanly.
	blocked := filepath.Join(t.TempDir(), "blocked")
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	misc.ConfigDir = filepath.Join(blocked, "sub")
	if err := SetCustomCSS("a{}"); err == nil {
		t.Fatal("custom.css written under a file")
	}
	settingsInstance.path = filepath.Join(blocked, "sub", "app_settings.json")
	if err := SetNotificationsEnabled(true); err == nil {
		t.Fatal("settings written under a file")
	}
}

// app_settings.json and custom.css are private to the user (0600), and a
// custom.css left world-readable by an older version is narrowed.
func TestSettingsFilesArePrivate(t *testing.T) {
	dir := withConfigDir(t)
	LoadSettings()
	if err := SetNotificationsEnabled(false); err != nil {
		t.Fatal(err)
	}
	css := filepath.Join(dir, "custom.css")
	if err := os.WriteFile(css, []byte("old{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(css, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := SetCustomCSS("a{}"); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{filepath.Join(dir, "app_settings.json"), css} {
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if m := fi.Mode().Perm(); m != 0o600 {
			t.Errorf("%s: mode %o, want 600", p, m)
		}
	}
	if GetCustomCSS() != "a{}" {
		t.Fatalf("css %q", GetCustomCSS())
	}
	// custom.css that cannot be written (a directory) fails cleanly.
	misc.ConfigDir = t.TempDir()
	if err := os.Mkdir(filepath.Join(misc.ConfigDir, "custom.css"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := SetCustomCSS("a{}"); err == nil {
		t.Fatal("custom.css written over a directory")
	}
}
