package desktop

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/lugvitc/whats4linux/packaging"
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
	if !bytes.Equal(icon, packaging.Icon) {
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

// A new version brings its icon along, also where an older one put its own.
func TestIntegrateUpdatesTheIcon(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux desktop integration")
	}
	data := t.TempDir()
	env := envOf(map[string]string{"XDG_DATA_HOME": data, "XDG_DATA_DIRS": t.TempDir()})
	run := func() (icon, entry string) {
		t.Helper()
		if err := integrate(env, func() (string, error) { return "/opt/w4l", nil }); err != nil {
			t.Fatal(err)
		}
		i, err := os.ReadFile(filepath.Join(data, "icons", "hicolor", "512x512", "apps", AppID+".png"))
		if err != nil {
			t.Fatal(err)
		}
		e, err := os.ReadFile(filepath.Join(data, "applications", AppID+".desktop"))
		if err != nil {
			t.Fatal(err)
		}
		return string(i), string(e)
	}
	now := packaging.Icon
	t.Cleanup(func() { packaging.Icon = now })
	packaging.Icon = []byte("the older icon")
	if icon, _ := run(); icon != "the older icon" {
		t.Fatalf("installed %q", icon)
	}
	packaging.Icon = now
	icon, entry := run()
	if icon != string(now) {
		t.Fatal("the older icon stayed")
	}
	if !managed([]byte(entry), []byte(icon)) {
		t.Fatal("the next version would take the icon for the user's own")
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

// The builds for other systems make their icons from this copy.
func TestBuildIconMatchesPackaged(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "build", "appicon.png"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, packaging.Icon) {
		t.Fatal("build/appicon.png differs from the packaged icon")
	}
}

// A standalone build installs the launcher of the packages; only the paths
// are its own.
func TestDesktopEntryIsThePackagedOne(t *testing.T) {
	got, mark, ok := strings.Cut(desktopEntry("/opt/w4l", "/icons/w4l.png"), marker)
	if !ok || strings.Count(mark, "\n") != 1 {
		t.Fatalf("no marker line: %q", mark)
	}
	want, own := strings.Split(packaging.DesktopEntry, "\n"), strings.Split(got, "\n")
	if len(own) != len(want) || want[len(want)-1] != "" {
		t.Fatalf("%d lines, packaged %d:\n%s", len(own), len(want), got)
	}
	changed := map[string]string{}
	for i := range want {
		if own[i] != want[i] {
			changed[want[i]] = own[i]
		}
	}
	if len(changed) != 2 || changed["Exec=whats4linux"] != `Exec="/opt/w4l"` && changed["Exec=whats4linux"] != "Exec=/opt/w4l" ||
		changed["Icon="+AppID] != "Icon=/icons/w4l.png" {
		t.Fatalf("changed lines: %q", changed)
	}
}
