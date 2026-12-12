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
	// No runtime or cache dir: no fixed path (Listen makes a private one).
	if got := defaultUDSPath(env(nil), cache("", errors.New("no home"))); got != "" {
		t.Fatalf("last resort: %q", got)
	}
	if got := defaultUDSPath(env(nil), cache("rel", nil)); got != "" {
		t.Fatalf("relative cache dir: %q", got)
	}
	// L4: the app ignores $WHATS4LINUX_SOCKET (only the helper honours it).
	if got := defaultUDSPath(env(map[string]string{EnvPath: "/tmp/elsewhere.sock", "XDG_RUNTIME_DIR": "/run/user/1"}),
		cache("/c", nil)); got != "/run/user/1/whats4linux.sock" {
		t.Fatalf("app took the helper's env path: %q", got)
	}
	// The helper is handed the app's path, which wins over its own default.
	if got := helperPath(env(map[string]string{EnvPath: "/tmp/whats4linux-x1/./whats4linux.sock"}), "/run/user/1/whats4linux.sock"); got != "/tmp/whats4linux-x1/whats4linux.sock" {
		t.Fatalf("helper env path: %q", got)
	}
	if got := helperPath(env(map[string]string{EnvPath: "relative.sock"}), "/run/user/1/whats4linux.sock"); got != "/run/user/1/whats4linux.sock" {
		t.Fatalf("relative env path accepted: %q", got)
	}
	if got := helperPath(env(nil), "/x.sock"); got != "/x.sock" {
		t.Fatalf("helper default: %q", got)
	}
	if HelperPath() == "" && UDSPath != "" && os.Getenv(EnvPath) == "" {
		t.Fatal("HelperPath")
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

// Last resort: a fresh 0700 directory with an unpredictable name in the
// temp dir, removed again by Close; never a fixed /tmp/whats4linux-<uid>.sock.
func TestListenLastResortPrivateDir(t *testing.T) {
	original := UDSPath
	t.Cleanup(func() { UDSPath = original })
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	var dirs []string
	for range 2 {
		UDSPath = ""
		s, _ := NewUnixSocket()
		if err := s.Listen(); err != nil {
			t.Fatal(err)
		}
		dir := filepath.Dir(UDSPath)
		if filepath.Dir(dir) != tmp || !strings.HasPrefix(filepath.Base(dir), "whats4linux-") || filepath.Base(UDSPath) != sockName {
			t.Fatalf("socket %q not in a private temp dir under %q", UDSPath, tmp)
		}
		fi, err := os.Stat(dir)
		if err != nil || fi.Mode().Perm() != 0o700 {
			t.Fatalf("dir mode %v %v", fi, err)
		}
		dirs = append(dirs, dir)
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Fatalf("temp dir left after Close: %v", err)
		}
		if UDSPath != "" {
			t.Fatalf("removed temp path kept for reuse: %q", UDSPath)
		}
	}
	if dirs[0] == dirs[1] {
		t.Fatalf("predictable directory %q", dirs[0])
	}
	if _, err := os.Stat(filepath.Join(tmp, fmt.Sprintf("whats4linux-%d.sock", os.Getuid()))); err == nil {
		t.Fatal("fixed temp socket created")
	}
}

func TestListenLastResortErrors(t *testing.T) {
	original, origMk := UDSPath, mkdirTemp
	t.Cleanup(func() { UDSPath, mkdirTemp = original, origMk })
	UDSPath = ""
	mkdirTemp = func(string, string) (string, error) { return "", errors.New("no temp dir") }
	s, _ := NewUnixSocket()
	if err := s.Listen(); err == nil {
		t.Fatal("temp dir failure swallowed")
	}
	if UDSPath != "" {
		t.Fatalf("path set after a failure: %q", UDSPath)
	}
	// A directory whose mode cannot be set is removed again.
	mkdirTemp = func(string, string) (string, error) { return filepath.Join(t.TempDir(), "gone"), nil }
	if err := s.Listen(); err == nil {
		t.Fatal("chmod failure swallowed")
	}
	_ = s.Close()
}
