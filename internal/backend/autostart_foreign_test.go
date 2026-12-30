package backend

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/lugvitc/whats4linux/internal/desktop"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/settings"
)

func TestAutostartTemporaryGoBuild(t *testing.T) {
	env := m6sTestEnv(map[string]string{"TMPDIR": "/nonexistent-tmp"})
	for p, want := range map[string]bool{
		// `go run` layout: <GOTMPDIR or TMPDIR>/go-build<digits>/b<digits>/exe/<name>.
		"/home/u/.cache/go-build1234/b001/exe/main":    true,
		"/var/tmp/go-build998877/b001/exe/whats4linux": true,
		"/srv/build/go-build42/b123/exe/w4l":           true,
		"/srv/go-build7/nested/b001/exe/w4l":           true,
		"/srv/go-build1/exe/w4l":                       true,
		// Not the go run layout: installed paths that merely start with go-build.
		"/home/u/go-build-tools/bin/whats4linux":        false,
		"/opt/go-builder/whats4linux":                   false,
		"/home/u/go-build/whats4linux":                  false,
		"/home/u/go-build123/whats4linux":               false,
		"/home/u/go-build123/exe":                       false,
		"/home/u/go-buildx1/b001/exe/main":              false,
		"/home/u/go-build12a/b001/exe/main":             false,
		"/home/u/go-build/b001/exe/main":                false,
		"/home/u/exe/go-build1/main":                    false,
		"/usr/bin/whats4linux":                          false,
		"/home/u/projects/go-build99-notes/exe/whats4l": false,
	} {
		if got := desktop.TemporaryExecutable(p, env); got != want {
			t.Errorf("desktop.TemporaryExecutable(%q) = %v, want %v", p, got, want)
		}
	}
}

func TestAutostartForeignEntryKept(t *testing.T) {
	a := m6sTestAutostart(t)
	if err := os.MkdirAll(a.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	foreign := "[Desktop Entry]\nExec=whats4linux --minimized\n# X-Whats4Linux-Autostart=true is not on its own line\n"
	if err := os.WriteFile(a.Path(), []byte(foreign), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, on := range []bool{true, false} {
		err := a.Set(on)
		if !errors.Is(err, errAutostartForeign) || !errors.Is(err, model.ErrNotAllowed) {
			t.Fatalf("Set(%v) over a foreign entry: %v", on, err)
		}
		if raw, _ := os.ReadFile(a.Path()); string(raw) != foreign {
			t.Fatalf("Set(%v) changed the foreign entry", on)
		}
		if fi, _ := os.Stat(a.Path()); fi.Mode().Perm() != 0o600 {
			t.Fatalf("Set(%v) changed its mode", on)
		}
	}
	if a.Enabled() {
		t.Fatal("foreign entry reported enabled")
	}
	// An empty file is foreign too.
	if err := os.WriteFile(a.Path(), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := a.Set(true); !errors.Is(err, errAutostartForeign) {
		t.Fatalf("empty foreign file: %v", err)
	}
	// A directory with our name.
	_ = os.Remove(a.Path())
	if err := os.Mkdir(a.Path(), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, on := range []bool{true, false} {
		if err := a.Set(on); !errors.Is(err, errAutostartForeign) {
			t.Fatalf("Set(%v) on a directory: %v", on, err)
		}
	}
	if fi, err := os.Stat(a.Path()); err != nil || !fi.IsDir() {
		t.Fatal("directory touched")
	}
	// Once the user removes it, ours can be written and removed again.
	_ = os.Remove(a.Path())
	if err := a.Set(true); err != nil || !a.Enabled() {
		t.Fatalf("after removal: %v", err)
	}
	if err := a.Set(false); err != nil || a.Enabled() {
		t.Fatalf("off: %v", err)
	}
}

func TestAutostartForeignSymlinkKept(t *testing.T) {
	a := m6sTestAutostart(t)
	elsewhere := filepath.Join(t.TempDir(), "x.desktop")
	if err := os.WriteFile(elsewhere, []byte(desktopEntry("x")), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(a.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, a.Path()); err != nil {
		t.Fatal(err)
	}
	for _, on := range []bool{true, false} {
		if err := a.Set(on); !errors.Is(err, settings.ErrSymlink) {
			t.Fatalf("Set(%v) on a symlink: %v", on, err)
		}
	}
	if fi, err := os.Lstat(a.Path()); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("symlink touched")
	}
	// A dangling symlink is still not ours.
	_ = os.Remove(elsewhere)
	if err := a.Set(false); !errors.Is(err, settings.ErrSymlink) {
		t.Fatalf("dangling symlink: %v", err)
	}
}

func TestAutostartEntryUnreadable(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads anything")
	}
	a := m6sTestAutostart(t)
	if err := a.Set(true); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(a.Path(), 0o000); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(a.Path(), 0o644)
	// Cannot tell whose it is: neither replaced nor removed.
	for _, on := range []bool{true, false} {
		if err := a.Set(on); err == nil {
			t.Fatalf("Set(%v) on an unreadable entry", on)
		}
	}
	if _, err := os.Lstat(a.Path()); err != nil {
		t.Fatal("unreadable entry removed")
	}
	if a.Enabled() {
		t.Fatal("unreadable entry reported enabled")
	}
}
