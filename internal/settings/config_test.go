package settings

import (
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
	// Unparsable numbers and booleans are ignored, preserving existing values.
	t.Setenv("RETRY_COUNT", "many")
	t.Setenv("ENABLED", "maybe")
	applyEnv(&typed)
	if typed.RetryCount != 42 || !typed.Enabled {
		t.Fatalf("unparsable %+v", typed)
	}
	for in, want := range map[string]string{"LogLevel": "LOG_LEVEL", "Debug": "DEBUG", "HTTPServer": "HTTP_SERVER", "retryCount": "RETRY_COUNT"} {
		if got := toUpperSnakeCase(in); got != want {
			t.Errorf("toUpperSnakeCase(%q) = %q, want %q", in, got, want)
		}
	}
}
