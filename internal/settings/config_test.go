package settings

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestLoadSettingsFile(t *testing.T) {
	// Registered with t.Setenv first so the originals come back afterwards.
	for _, k := range []string{"DEBUG", "LOG_LEVEL"} {
		t.Setenv(k, "")
		if err := os.Unsetenv(k); err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	var cfg _settings
	cfg.load(dir) // missing file: defaults
	if cfg.GetDebug() || cfg.LogLevel != "" {
		t.Fatalf("defaults %+v", cfg)
	}
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"debug":true,"log_level":"WARN"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg.load(dir)
	if !cfg.GetDebug() || cfg.LogLevel != "WARN" {
		t.Fatalf("loaded %+v", cfg)
	}
	// An invalid file is ignored.
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{not json`), 0o600); err != nil {
		t.Fatal(err)
	}
	var bad _settings
	bad.load(dir)
	if bad.Debug || bad.LogLevel != "" {
		t.Fatalf("invalid file applied %+v", bad)
	}
}

func TestLoadSettingsFileHardening(t *testing.T) {
	for _, k := range []string{"DEBUG", "LOG_LEVEL"} {
		t.Setenv(k, "")
		if err := os.Unsetenv(k); err != nil {
			t.Fatal(err)
		}
	}
	secret := filepath.Join(t.TempDir(), "secret.json")
	if err := os.WriteFile(secret, []byte(`{"debug":true,"log_level":"ERROR"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// Symlink is refused -> defaults.
	symDir := t.TempDir()
	if err := os.Symlink(secret, filepath.Join(symDir, "settings.json")); err != nil {
		t.Fatal(err)
	}
	var symCfg _settings
	symCfg.load(symDir)
	if symCfg.Debug || symCfg.LogLevel != "" {
		t.Fatalf("symlink followed: %+v", symCfg)
	}

	// Oversized file is refused -> defaults.
	bigDir := t.TempDir()
	big := append([]byte(`{"debug":true,"pad":"`), bytes.Repeat([]byte("a"), maxSettingsFile)...)
	big = append(big, '"', '}')
	if err := os.WriteFile(filepath.Join(bigDir, "settings.json"), big, 0o600); err != nil {
		t.Fatal(err)
	}
	var bigCfg _settings
	bigCfg.load(bigDir)
	if bigCfg.Debug || bigCfg.LogLevel != "" {
		t.Fatalf("oversized file loaded: %+v", bigCfg)
	}

	// Non-regular file (directory) is refused -> defaults.
	nonRegDir := t.TempDir()
	if err := os.Mkdir(filepath.Join(nonRegDir, "settings.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	var dirCfg _settings
	dirCfg.load(nonRegDir)
	if dirCfg.Debug || dirCfg.LogLevel != "" {
		t.Fatalf("directory loaded: %+v", dirCfg)
	}

	// Unreadable file is refused -> defaults (skip as root).
	if os.Geteuid() != 0 {
		unrDir := t.TempDir()
		p := filepath.Join(unrDir, "settings.json")
		if err := os.WriteFile(p, []byte(`{"debug":true}`), 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(p, 0o600) })
		var unrCfg _settings
		unrCfg.load(unrDir)
		if unrCfg.Debug || unrCfg.LogLevel != "" {
			t.Fatalf("unreadable file loaded: %+v", unrCfg)
		}
	}
}

func TestLegacyCustomCSSHardening(t *testing.T) {
	dir := withConfigDir(t)
	target := filepath.Join(t.TempDir(), "target.css")
	if err := os.WriteFile(target, []byte("secret{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "custom.css")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if got := GetCustomCSS(); got != "" {
		t.Fatalf("GetCustomCSS followed symlink: %q", got)
	}
	if err := SetCustomCSS("evil{}"); !errors.Is(err, ErrSymlink) {
		t.Fatalf("SetCustomCSS on symlink: %v, want ErrSymlink", err)
	}
	if raw, _ := os.ReadFile(target); string(raw) != "secret{}" {
		t.Fatalf("symlink target modified: %q", raw)
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}

	// Oversized file refused by GetCustomCSS and oversized payload by SetCustomCSS.
	oversized := bytes.Repeat([]byte("a"), MaxCustomCSSFile+1)
	if err := os.WriteFile(link, oversized, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := GetCustomCSS(); got != "" {
		t.Fatalf("GetCustomCSS returned oversized content (len %d)", len(got))
	}
	if err := SetCustomCSS(string(oversized)); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("SetCustomCSS oversized: %v, want ErrTooLarge", err)
	}
}

func TestEnvOverrides(t *testing.T) {
	t.Setenv("DEBUG", "true")
	t.Setenv("LOG_LEVEL", "ERROR")
	var cfg _settings
	cfg.setupEnvVars()
	if !cfg.Debug || cfg.LogLevel != "ERROR" {
		t.Fatalf("env not applied %+v", cfg)
	}
	var typed struct {
		RetryCount int
		Name       string
		Enabled    bool
		Ratio      float64 // unsupported kinds are left alone
		Missing    string
	}
	t.Setenv("RETRY_COUNT", "42")
	t.Setenv("NAME", "w4l")
	t.Setenv("ENABLED", "1")
	t.Setenv("RATIO", "0.5")
	applyEnv(&typed)
	if typed.RetryCount != 42 || typed.Name != "w4l" || !typed.Enabled || typed.Ratio != 0 || typed.Missing != "" {
		t.Fatalf("typed %+v", typed)
	}
	// Unparsable numbers and booleans become zero values.
	t.Setenv("RETRY_COUNT", "many")
	t.Setenv("ENABLED", "maybe")
	applyEnv(&typed)
	if typed.RetryCount != 0 || typed.Enabled {
		t.Fatalf("unparsable %+v", typed)
	}
	for in, want := range map[string]string{"LogLevel": "LOG_LEVEL", "Debug": "DEBUG", "HTTPServer": "HTTP_SERVER", "retryCount": "RETRY_COUNT"} {
		if got := toUpperSnakeCase(in); got != want {
			t.Errorf("toUpperSnakeCase(%q) = %q, want %q", in, got, want)
		}
	}
}
