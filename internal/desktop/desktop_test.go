package desktop

import (
	"bytes"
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
	env := map[string]string{"XDG_DATA_HOME": data, "XDG_DATA_DIRS": t.TempDir()}
	exe := "/opt/Whats 4 Linux/whats4linux"
	if err := integrate(envOf(env), func() (string, error) { return exe, nil }); err != nil {
		t.Fatal(err)
	}
	desktopPath := filepath.Join(data, "applications", AppID+".desktop")
	got, err := os.ReadFile(desktopPath)
	if err != nil {
		t.Fatal(err)
	}
	iconPath := filepath.Join(data, "icons", "hicolor", "512x512", "apps", AppID+".png")
	if want := desktopEntry(exe, iconPath); string(got) != want {
		t.Fatalf("desktop entry = %q, want %q", got, want)
	}
	if !strings.Contains(string(got), "Exec=\"/opt/Whats 4 Linux/whats4linux\"\n") {
		t.Fatalf("desktop entry did not quote Exec:\n%s", got)
	}
	if !strings.Contains(string(got), "Icon="+iconPath+"\n") {
		t.Fatalf("desktop entry does not point Icon at the installed file:\n%s", got)
	}
	icon, err := os.ReadFile(iconPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(icon, appIcon) {
		t.Fatal("installed icon does not match the embedded icon")
	}

	// A second run with the same paths is idempotent.
	if err := integrate(envOf(env), func() (string, error) { return exe, nil }); err != nil {
		t.Fatal(err)
	}
	gotAgain, err := os.ReadFile(desktopPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotAgain) != string(got) {
		t.Fatalf("second run rewrote the entry: %q", gotAgain)
	}

	// A moved binary updates the entry.
	moved := "/opt/Whats 4 Linux/whats%4linux"
	if err := integrate(envOf(env), func() (string, error) { return moved, nil }); err != nil {
		t.Fatal(err)
	}
	got, err = os.ReadFile(desktopPath)
	if err != nil {
		t.Fatal(err)
	}
	if want := desktopEntry(moved, iconPath); string(got) != want {
		t.Fatalf("updated entry = %q, want %q", got, want)
	}
}

func TestIntegrateLeavesCachesUntouched(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux desktop integration")
	}
	data := t.TempDir()
	cache := t.TempDir()
	env := map[string]string{"XDG_DATA_HOME": data, "XDG_CACHE_HOME": cache, "XDG_DATA_DIRS": t.TempDir()}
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
	if err := integrate(envOf(env), func() (string, error) { return "/opt/whats4linux", nil }); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"icon-cache.kcache", "ksycoca6_en_test", "ksycoca5_en_test", "kiconcache/icon"} {
		got, err := os.ReadFile(filepath.Join(cache, name))
		if err != nil {
			t.Errorf("%s was removed: %v", name, err)
			continue
		}
		if string(got) != "stale" {
			t.Errorf("%s was modified: %q", name, got)
		}
	}
}

func TestIntegrateHomeFallback(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux desktop integration")
	}
	home := t.TempDir()
	env := map[string]string{"HOME": home, "XDG_DATA_HOME": "relative", "XDG_DATA_DIRS": t.TempDir()}
	if err := integrate(envOf(env), func() (string, error) { return "/opt/whats4linux", nil }); err != nil {
		t.Fatal(err)
	}
	desktopPath := filepath.Join(home, ".local", "share", "applications", AppID+".desktop")
	got, err := os.ReadFile(desktopPath)
	if err != nil {
		t.Fatal(err)
	}
	iconPath := filepath.Join(home, ".local", "share", "icons", "hicolor", "512x512", "apps", AppID+".png")
	if !strings.Contains(string(got), "Icon="+iconPath+"\n") {
		t.Fatalf("desktop entry does not point Icon at the home fallback path:\n%s", got)
	}
	if _, err := os.Stat(iconPath); err != nil {
		t.Fatal(err)
	}
}

func TestIntegrateSkips(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux desktop integration")
	}
	for name, env := range map[string]map[string]string{
		"missing image": {"XDG_DATA_HOME": t.TempDir(), "APPIMAGE": filepath.Join(t.TempDir(), "missing.AppImage")},
		"bundle loader": {"XDG_DATA_HOME": t.TempDir(), "APPDIR": t.TempDir()},
		"snap":          {"XDG_DATA_HOME": t.TempDir(), "SNAP": "/snap/whats4linux"},
		"flatpak":       {"XDG_DATA_HOME": t.TempDir(), "FLATPAK_ID": AppID},
		"relative home": {"HOME": "relative", "XDG_DATA_HOME": "relative"},
		"opt-out":       {"XDG_DATA_HOME": t.TempDir(), "WHATS4LINUX_NO_DESKTOP_INTEGRATION": "1"},
		"no home":       {},
	} {
		t.Run(name, func(t *testing.T) {
			called := false
			err := integrate(envOf(env), func() (string, error) {
				called = true
				return "/usr/bin/whats4linux", nil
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
