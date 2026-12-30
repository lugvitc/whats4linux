package desktop

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func envOf(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestIntegrate(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux desktop integration")
	}
	data := t.TempDir()
	env := map[string]string{"XDG_DATA_HOME": data}
	exe := "/opt/Whats 4 Linux/whats4linux"
	refreshes := 0
	refresh := func() error {
		refreshes++
		return nil
	}
	if err := integrate(envOf(env), func() (string, error) { return exe, nil }, refresh); err != nil {
		t.Fatal(err)
	}
	desktopPath := filepath.Join(data, "applications", AppID+".desktop")
	got, err := os.ReadFile(desktopPath)
	if err != nil {
		t.Fatal(err)
	}
	if want := desktopEntry(exe); string(got) != want {
		t.Fatalf("desktop entry = %q, want %q", got, want)
	}
	if !strings.Contains(string(got), "Exec=\"/opt/Whats 4 Linux/whats4linux\"\n") {
		t.Fatalf("desktop entry did not quote Exec:\n%s", got)
	}
	if !strings.Contains(string(got), integrationMarker+"\n") {
		t.Fatalf("desktop entry lacks marker:\n%s", got)
	}
	icon, err := os.ReadFile(filepath.Join(data, "icons", "hicolor", "512x512", "apps", AppID+".png"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(icon, appIcon) {
		t.Fatal("installed icon does not match the embedded icon")
	}
	if refreshes != 1 {
		t.Fatalf("refreshes = %d, want 1", refreshes)
	}

	// A second run with the same paths changes nothing and skips the cache refresh.
	if err := integrate(envOf(env), func() (string, error) { return exe, nil }, refresh); err != nil {
		t.Fatal(err)
	}
	if refreshes != 1 {
		t.Fatalf("refreshes after unchanged run = %d, want 1", refreshes)
	}

	// A moved binary updates the entry and refreshes the cache.
	moved := "/opt/Whats 4 Linux/whats%4linux"
	if err := integrate(envOf(env), func() (string, error) { return moved, nil }, refresh); err != nil {
		t.Fatal(err)
	}
	got, err = os.ReadFile(desktopPath)
	if err != nil {
		t.Fatal(err)
	}
	if want := desktopEntry(moved); string(got) != want {
		t.Fatalf("updated entry = %q, want %q", got, want)
	}
	if refreshes != 2 {
		t.Fatalf("refreshes after move = %d, want 2", refreshes)
	}
}

func TestIntegrateClearsKDECaches(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux desktop integration")
	}
	data := t.TempDir()
	cache := t.TempDir()
	env := map[string]string{"XDG_DATA_HOME": data, "XDG_CACHE_HOME": cache}
	for _, name := range []string{"icon-cache.kcache", "ksycoca6_en_test", "ksycoca5_en_test"} {
		if err := os.WriteFile(filepath.Join(cache, name), []byte("stale"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(cache, "kiconcache"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cache, "kiconcache", "icon"), []byte("stale"), 0o600); err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(cache, "unrelated.cache")
	if err := os.WriteFile(keep, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := integrate(envOf(env), func() (string, error) { return "/usr/bin/whats4linux", nil }, nil); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"icon-cache.kcache", "ksycoca6_en_test", "ksycoca5_en_test", "kiconcache"} {
		if _, err := os.Lstat(filepath.Join(cache, name)); err == nil {
			t.Errorf("%s was not cleared", name)
		}
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("unrelated cache removed: %v", err)
	}
}

func TestIntegrateHomeFallback(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux desktop integration")
	}
	home := t.TempDir()
	env := map[string]string{"HOME": home}
	if err := integrate(envOf(env), func() (string, error) { return "/usr/bin/whats4linux", nil }, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, ".local", "share", "applications", AppID+".desktop")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, ".local", "share", "icons", "hicolor", "512x512", "apps", AppID+".png")); err != nil {
		t.Fatal(err)
	}
}

func TestIntegrateSkips(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux desktop integration")
	}
	for name, env := range map[string]map[string]string{
		"appimage": {"XDG_DATA_HOME": t.TempDir(), "APPIMAGE": "/tmp/Whats4Linux.AppImage"},
		"opt-out":  {"XDG_DATA_HOME": t.TempDir(), "WHATS4LINUX_NO_DESKTOP_INTEGRATION": "1"},
		"no home":  {},
	} {
		t.Run(name, func(t *testing.T) {
			called := false
			err := integrate(envOf(env), func() (string, error) {
				called = true
				return "/usr/bin/whats4linux", nil
			}, func() error {
				t.Fatal("cache refreshed")
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if called {
				t.Fatal("executable lookup ran for a skipped integration")
			}
			if data := env["XDG_DATA_HOME"]; data != "" {
				if _, err := os.Stat(filepath.Join(data, "applications")); err == nil {
					t.Fatalf("integration wrote under %s", data)
				}
			}
		})
	}
}

func TestIntegrateRefreshError(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux desktop integration")
	}
	data := t.TempDir()
	env := map[string]string{"XDG_DATA_HOME": data}
	want := errors.New("no bus")
	err := integrate(envOf(env), func() (string, error) { return "/usr/bin/whats4linux", nil }, func() error { return want })
	if !errors.Is(err, want) {
		t.Fatalf("err = %v, want %v", err, want)
	}
}

func TestAppIconMatchesSource(t *testing.T) {
	for _, path := range []string{
		filepath.Join("..", "..", "build", "appicon.png"),
		filepath.Join("..", "..", "packaging", "AppImage", "AppDir", "usr", "share", "hicolor", "512x512", "apps", AppID+".png"),
	} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(data, appIcon) {
			t.Fatalf("%s differs from embedded appicon.png", path)
		}
	}
}
