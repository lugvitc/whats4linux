package settings

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// I8: a .env in the working directory sets only DEBUG and LOG_LEVEL, and
// never touches the process environment (APPDIR picks the tray helper).
func TestDotenvOnlyLoggingKeys(t *testing.T) {
	dir := t.TempDir()
	env := "DEBUG=true\nLOG_LEVEL=WARN\nAPPDIR=/tmp/evil\nXDG_CONFIG_HOME=/tmp/evil\nGSK_RENDERER=vulkan\n"
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(env), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	for _, k := range []string{"DEBUG", "LOG_LEVEL", "APPDIR", "XDG_CONFIG_HOME", "GSK_RENDERER"} {
		if v, ok := os.LookupEnv(k); ok {
			t.Setenv(k, v)
			os.Unsetenv(k) // restored by t.Setenv's cleanup
		}
	}
	var cfg _settings
	cfg.setupEnvVars()
	if !cfg.Debug || cfg.LogLevel != "WARN" {
		t.Fatalf(".env logging keys not applied: %+v", cfg)
	}
	for _, k := range []string{"APPDIR", "XDG_CONFIG_HOME", "GSK_RENDERER", "DEBUG", "LOG_LEVEL"} {
		if v, ok := os.LookupEnv(k); ok {
			t.Errorf(".env leaked %s=%q into the process environment", k, v)
		}
	}
}

// The process environment wins over .env; other keys never come from it.
func TestDotenvLookup(t *testing.T) {
	env := func(m map[string]string) func(string) (string, bool) {
		return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
	}
	file := map[string]string{"DEBUG": "true", "LOG_LEVEL": "WARN", "APPDIR": "/evil"}
	look := dotenvLookup(env(map[string]string{"LOG_LEVEL": "ERROR"}), file)
	if v, ok := look("LOG_LEVEL"); !ok || v != "ERROR" {
		t.Fatalf("process env must win: %q %v", v, ok)
	}
	if v, ok := look("DEBUG"); !ok || v != "true" {
		t.Fatalf("file DEBUG: %q %v", v, ok)
	}
	if _, ok := look("APPDIR"); ok {
		t.Fatal("APPDIR taken from .env")
	}
	if _, ok := dotenvLookup(env(nil), nil)("DEBUG"); ok {
		t.Fatal("no file, no value")
	}
}

// A missing or unreadable .env is ignored.
func TestDotenvReadError(t *testing.T) {
	orig := readDotenv
	t.Cleanup(func() { readDotenv = orig })
	readDotenv = func() (map[string]string, error) { return nil, errors.New("unreadable") }
	t.Setenv("LOG_LEVEL", "ERROR")
	var cfg _settings
	cfg.setupEnvVars()
	if cfg.LogLevel != "ERROR" {
		t.Fatalf("env lost on a .env error: %+v", cfg)
	}
}
