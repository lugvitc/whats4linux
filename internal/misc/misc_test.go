package misc

import (
	"os"
	"path/filepath"
	"testing"
)

func perm(t *testing.T, p string) os.FileMode {
	t.Helper()
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Mode().Perm()
}

// I3: resolving the config dir never creates it (it used to be created
// world-readable at import time).
func TestDefaultConfigDirDoesNotCreate(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", home)
	got := defaultConfigDir()
	if got != filepath.Join(home, APP_NAME) {
		t.Fatalf("config dir %q", got)
	}
	if _, err := os.Stat(got); !os.IsNotExist(err) {
		t.Fatalf("config dir created at resolve time: %v", err)
	}
	if a := GetSQLiteAddress("x.db"); a != "file:"+filepath.Join(ConfigDir, "x.db")+"?_foreign_keys=on" {
		t.Fatalf("sqlite address %q", a)
	}
}

func TestEnsurePrivateDir(t *testing.T) {
	root := t.TempDir()
	d := filepath.Join(root, "a", "b")
	if err := EnsurePrivateDir(d); err != nil {
		t.Fatal(err)
	}
	if m := perm(t, d); m != 0o700 {
		t.Fatalf("new dir %o", m)
	}
	if err := os.Chmod(d, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := EnsurePrivateDir(d); err != nil {
		t.Fatal(err)
	}
	if m := perm(t, d); m != 0o700 {
		t.Fatalf("broad dir not tightened: %o", m)
	}
	// Narrower is left alone.
	if err := os.Chmod(d, 0o500); err != nil {
		t.Fatal(err)
	}
	if err := EnsurePrivateDir(d); err != nil {
		t.Fatal(err)
	}
	if m := perm(t, d); m != 0o500 {
		t.Fatalf("narrow dir changed: %o", m)
	}
	_ = os.Chmod(d, 0o700)
	// A file in the way fails.
	f := filepath.Join(root, "file")
	if err := os.WriteFile(f, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := EnsurePrivateDir(filepath.Join(f, "sub")); err == nil {
		t.Fatal("dir under a file accepted")
	}
}

func TestEnsurePrivateFile(t *testing.T) {
	root := t.TempDir()
	db := filepath.Join(root, "x.db")
	if err := EnsurePrivateFile(db); err != nil {
		t.Fatal(err)
	}
	if m := perm(t, db); m != 0o600 {
		t.Fatalf("new file %o", m)
	}
	if err := os.WriteFile(db, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{db, db + "-wal", db + "-shm", db + "-journal"} {
		if err := os.WriteFile(p, []byte("keep"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, 0o664); err != nil {
			t.Fatal(err)
		}
	}
	if err := EnsurePrivateFile(db); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{db, db + "-wal", db + "-shm", db + "-journal"} {
		if m := perm(t, p); m != 0o600 {
			t.Fatalf("%s not tightened: %o", p, m)
		}
	}
	if b, _ := os.ReadFile(db); string(b) != "keep" {
		t.Fatalf("existing file truncated: %q", b)
	}
	// A symlink is not followed: its target keeps its mode.
	target := filepath.Join(root, "target")
	if err := os.WriteFile(target, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Chmod(target, 0o644)
	link := filepath.Join(root, "link.db")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if err := EnsurePrivateFile(link); err != nil {
		t.Fatal(err)
	}
	if m := perm(t, target); m != 0o644 {
		t.Fatalf("symlink target changed: %o", m)
	}
	// A missing parent fails.
	if err := EnsurePrivateFile(filepath.Join(root, "missing", "x.db")); err == nil {
		t.Fatal("file in a missing dir accepted")
	}
}
