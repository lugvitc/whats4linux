package desktop

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lugvitc/whats4linux/packaging"
)

func put(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestAppImageUsesPersistentPath(t *testing.T) {
	root := t.TempDir()
	image := filepath.Join(root, "a $\"quote`\\100%.AppImage")
	bundle := filepath.Join(root, "mount")
	share := filepath.Join(bundle, "usr", "share")
	put(t, image, []byte("AppImage"))
	put(t, filepath.Join(share, "applications", AppID+".desktop"), []byte("bundled"))
	env := map[string]string{
		"HOME": root, "XDG_DATA_HOME": "relative", "XDG_DATA_DIRS": share,
		"APPIMAGE": image, "APPDIR": bundle, "TMPDIR": filepath.Join(root, "tmp"),
	}
	if err := integrate(envOf(env), func() (string, error) {
		t.Fatal("must not use the temporary AppImage loader")
		return "", nil
	}); err != nil {
		t.Fatal(err)
	}
	entry, err := os.ReadFile(filepath.Join(root, ".local", "share", "applications", AppID+".desktop"))
	if err != nil {
		t.Fatal(err)
	}
	want := `Exec=/bin/sh -c "exec \\"\\$0\\"" ` + QuoteExecArg(image) + "\n"
	if !strings.Contains(string(entry), want) || bytes.Contains(entry, []byte(bundle)) {
		t.Fatalf("invalid AppImage launcher:\n%s", entry)
	}
}

func TestSkipTransientAndPackagedLaunchers(t *testing.T) {
	root := t.TempDir()
	share := filepath.Join(root, "package", "share")
	other := filepath.Join(root, "other")
	put(t, filepath.Join(share, "applications", AppID+".desktop"), []byte("vendor launcher"))
	for _, tc := range []struct{ name, exe, dirs string }{
		{"go run", "go-build1234/b001/exe/whats4linux", other},
		{"temporary", "tmp/whats4linux", other},
		{"wrapped", "package/bin/.whats4linux-wrapped", other},
		{"XDG launcher", "bin/whats4linux", other + ":" + share},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := filepath.Join(t.TempDir(), "data")
			env := map[string]string{
				"XDG_DATA_HOME": data, "XDG_DATA_DIRS": tc.dirs,
				"TMPDIR": filepath.Join(root, "tmp"),
			}
			if err := integrate(envOf(env), func() (string, error) { return filepath.Join(root, tc.exe), nil }); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(data); !os.IsNotExist(err) {
				t.Fatalf("unexpected desktop installation for %s: %v", tc.exe, err)
			}
		})
	}
}

func TestIntegratePreservesUserFiles(t *testing.T) {
	for _, name := range []string{"hidden", "empty", "edited", "edited without icon", "custom icon", "changed icon", "symlink"} {
		t.Run(name, func(t *testing.T) {
			data := t.TempDir()
			env := envOf(map[string]string{"XDG_DATA_HOME": data, "XDG_DATA_DIRS": t.TempDir()})
			entry := filepath.Join(data, "applications", AppID+".desktop")
			icon := filepath.Join(data, "icons", "hicolor", "512x512", "apps", AppID+".png")
			old := []byte(desktopEntry("/opt/old", icon))
			switch name {
			case "hidden":
				put(t, entry, []byte("[Desktop Entry]\nHidden=true\n"))
			case "empty":
				put(t, entry, nil)
			case "edited":
				put(t, entry, bytes.Replace(old, []byte("Name=Whats4Linux"), []byte("Name=Custom"), 1))
				put(t, icon, packaging.Icon)
			case "edited without icon":
				put(t, entry, append(old, "NoDisplay=true\n"...))
			case "custom icon":
				put(t, icon, []byte("custom"))
			case "changed icon":
				put(t, entry, old)
				put(t, icon, []byte("custom"))
			case "symlink":
				put(t, entry+".target", old)
				if err := os.Symlink(entry+".target", entry); err != nil {
					t.Fatal(err)
				}
			}
			beforeEntry, _ := os.Lstat(entry)
			beforeIcon, _ := os.Lstat(icon)
			if err := integrate(env, func() (string, error) { return "/opt/new", nil }); err != nil {
				t.Fatal(err)
			}
			for path, before := range map[string]os.FileInfo{entry: beforeEntry, icon: beforeIcon} {
				after, err := os.Lstat(path)
				if before == nil && os.IsNotExist(err) {
					continue
				}
				if before == nil || err != nil || !os.SameFile(before, after) {
					t.Errorf("changed %s", path)
				}
			}
		})
	}
}
