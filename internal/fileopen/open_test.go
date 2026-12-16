package fileopen

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestNoFollow(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "data with spaces.txt")
	if err := os.WriteFile(name, []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	f, err := NoFollow(name)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(f)
	f.Close()
	if err != nil || string(got) != "data" {
		t.Fatalf("read %q: %v", got, err)
	}
	if _, err := NoFollow(filepath.Join(dir, "missing")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing file: %v", err)
	}
	t.Run("symlink", func(t *testing.T) {
		link := filepath.Join(dir, "link")
		if err := os.Symlink(name, link); err != nil {
			t.Skipf("cannot create symlink: %v", err)
		}
		if f, err := NoFollow(link); !errors.Is(err, syscall.ELOOP) {
			if f != nil {
				f.Close()
			}
			t.Fatalf("expected ELOOP, got %v", err)
		}
	})
}

func TestLock(t *testing.T) {
	name := filepath.Join(t.TempDir(), "instance.lock")
	first, err := Lock(name)
	if err != nil {
		t.Fatal(err)
	}
	if second, err := Lock(name); err == nil {
		second.Close()
		first.Close()
		t.Fatal("two instances acquired the same lock")
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	next, err := Lock(name)
	if err != nil {
		t.Fatal(err)
	}
	next.Close()
}
