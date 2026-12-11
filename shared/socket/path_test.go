package socket

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// M2: the socket lives in $XDG_RUNTIME_DIR, else the user cache dir, never
// directly in the shared temp dir.
func TestDefaultUDSPath(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	cache := func(dir string, err error) func() (string, error) { return func() (string, error) { return dir, err } }

	if got := defaultUDSPath(env(map[string]string{"XDG_RUNTIME_DIR": "/run/user/1000"}), cache("/home/u/.cache", nil)); got != "/run/user/1000/whats4linux.sock" {
		t.Fatalf("runtime dir: %q", got)
	}
	if got := defaultUDSPath(env(nil), cache("/home/u/.cache", nil)); got != "/home/u/.cache/whats4linux/whats4linux.sock" {
		t.Fatalf("cache fallback: %q", got)
	}
	// A relative XDG_RUNTIME_DIR is invalid per the spec and ignored.
	if got := defaultUDSPath(env(map[string]string{"XDG_RUNTIME_DIR": "run"}), cache("/c", nil)); got != "/c/whats4linux/whats4linux.sock" {
		t.Fatalf("relative runtime dir: %q", got)
	}
	want := filepath.Join(os.TempDir(), fmt.Sprintf("whats4linux-%d.sock", os.Getuid()))
	if got := defaultUDSPath(env(nil), cache("", errors.New("no home"))); got != want {
		t.Fatalf("last resort: %q, want %q", got, want)
	}
	if got := defaultUDSPath(env(nil), cache("rel", nil)); got != want {
		t.Fatalf("relative cache dir: %q", got)
	}
	if strings.HasPrefix(UDSPath, filepath.Join(os.TempDir(), "whats4linux.sock")) {
		t.Fatalf("UDSPath still in the temp dir: %q", UDSPath)
	}
}

// M2: listening creates a missing (cache) directory 0700 and the socket 0600.
func TestListenCreatesPrivateDirAndSocket(t *testing.T) {
	original := UDSPath
	t.Cleanup(func() { UDSPath = original })
	dir := filepath.Join(t.TempDir(), "cache", "whats4linux")
	UDSPath = filepath.Join(dir, sockName)
	s, _ := NewUnixSocket()
	done := make(chan error, 1)
	go func() { done <- s.ListenAndServe() }()
	deadline := time.Now().Add(time.Second)
	for {
		if _, err := os.Stat(UDSPath); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("socket listener did not start")
		}
		time.Sleep(time.Millisecond)
	}
	if fi, err := os.Stat(dir); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("socket dir %v %v", fi, err)
	}
	if fi, err := os.Stat(UDSPath); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("socket %v %v", fi, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	// A file where the directory should be fails ListenAndServe.
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	UDSPath = filepath.Join(blocker, sockName)
	s2, _ := NewUnixSocket()
	if err := s2.ListenAndServe(); err == nil {
		t.Fatal("listen under a file succeeded")
	}
}
