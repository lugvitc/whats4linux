package cmd

import (
	"bytes"
	"database/sql"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lugvitc/whats4linux/internal/store"
	"github.com/lugvitc/whats4linux/internal/updater"
)

func TestNewUpdates(t *testing.T) {
	prev := detectTarget
	t.Cleanup(func() { detectTarget = prev })
	detectTarget = func() updater.Target { return updater.Target{Method: updater.AppImage, Path: "/x"} }
	log := newTextLogger(io.Discard, "", "ERROR")
	for _, c := range []struct {
		build, screenshot string
		want              updater.Channel // "" = no updater
	}{
		{"release", "", updater.Stable},
		{"nightly", "", updater.Nightly},
		{"snapshot", "", ""},
		{"nix", "", ""},
		{"", "", ""},
		{"release", "x.png", ""},
	} {
		m := newUpdates(BuildArgs{BuildType: c.build, Version: "0.1.0"}, c.screenshot, t.TempDir(), log)
		if c.want == "" {
			if m != nil {
				t.Errorf("%+v: has an updater", c)
			}
		} else if m == nil || m.Build() != c.want || !m.CanInstall() {
			t.Errorf("%+v: %+v", c, m)
		}
	}
}

// A demo run never looks at GitHub.
func TestFakeRunUsesFakeUpdates(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	runs := stubFakeUI(t, 0)
	if err := runRoot(t, "--fake", "empty"); err != nil {
		t.Fatal(err)
	}
	got := (*runs)[0]
	if got.Updates == nil || got.AutoUpdateCheck {
		t.Fatalf("updates %v, automatic %v", got.Updates, got.AutoUpdateCheck)
	}
	got.Updates.Check(t.Context())
	if s := got.Updates.Snapshot(); s.Release.Version != "9.9.9" {
		t.Fatalf("not the fake source: %+v", s)
	}
}

// The new version upgrades the database, fails, and the old one returns.
func TestKeepWayBack(t *testing.T) {
	root := t.TempDir()
	dirs := dataDirs{config: filepath.Join(root, "config"), cache: filepath.Join(root, "cache")}
	if err := os.Mkdir(dirs.config, 0o700); err != nil {
		t.Fatal(err)
	}
	data, kept := filepath.Join(dirs.config, "data.db"), filepath.Join(updatesDir(dirs.cache), "data.db")
	exists := func(path string) bool { _, err := os.Stat(path); return err == nil }
	version := func(v int) int {
		t.Helper()
		db, err := sql.Open("sqlite3", data)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if v != 0 {
			if _, err := db.Exec(fmt.Sprintf("PRAGMA user_version = %d", v)); err != nil {
				t.Fatal(err)
			}
		}
		if err := db.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	var out bytes.Buffer
	log := newTextLogger(&out, "", "WARN")
	start := func(updated, restored string) {
		t.Helper()
		t.Setenv("W4L_UPDATED", updated)
		t.Setenv("W4L_UPDATE_RESTORED", restored)
		keepWayBack(dirs, log)
	}

	start("/mark", "") // nothing there yet
	if exists(data) || exists(kept) || out.Len() != 0 {
		t.Fatalf("first use: %s", &out)
	}
	s, err := store.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	now := version(0)
	version(now - 1)
	start("", "")
	if exists(kept) {
		t.Error("a copy without an update")
	}
	start("/mark", "")
	if !exists(kept) {
		t.Fatalf("no copy: %s", &out)
	}
	version(now + 1)
	start("", "1")
	if got := version(0); got != now-1 || exists(kept) || !strings.Contains(out.String(), "returned to the database") {
		t.Errorf("version %d, want %d; %s", got, now-1, &out)
	}

	// The user closed the new version before it counted as working.
	start("/mark", "")
	start("", "")
	if exists(kept) {
		t.Error("the copy stays for ever")
	}

	// Errors are only logged.
	if err := os.WriteFile(data, []byte("this is not a database, but a longer text"), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	start("/mark", "")
	start("", "1")
	if n := strings.Count(out.String(), "\n"); n != 2 {
		t.Errorf("logged %d lines: %s", n, &out)
	}
}
