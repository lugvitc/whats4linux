package cmd

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/backend"
	"github.com/lugvitc/whats4linux/internal/fileopen"
	"github.com/lugvitc/whats4linux/internal/misc"
	"github.com/lugvitc/whats4linux/internal/model"
	gtkui "github.com/lugvitc/whats4linux/internal/ui/gtk"
)

// stubSeams replaces the GTK runner and settings loading for one test. The
// runner calls open like the primary instance does, then returns code.
func stubSeams(t *testing.T, code int) *[]gtkui.Options {
	t.Helper()
	var runs []gtkui.Options
	prevRun, prevLoad, prevNew, prevIntegrate := runGTK, loadAppSettings, newBackend, integrateDesktop
	t.Cleanup(func() {
		runGTK, loadAppSettings, newBackend, integrateDesktop = prevRun, prevLoad, prevNew, prevIntegrate
	})
	integrateDesktop = func() error { return nil }
	loadAppSettings = func() error { return nil }
	runGTK = func(open func() (model.Backend, error), opts gtkui.Options) int {
		runs = append(runs, opts)
		if _, err := open(); err != nil {
			return 1
		}
		return code
	}
	return &runs
}

func writeTestFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestRunRealCleansThenOpens: legacy files go before the backend opens its
// databases in the same dirs; settings files stay; the run is unique.
func TestRunRealCleansThenOpens(t *testing.T) {
	runs := stubSeams(t, 0)
	installed := 0
	integrateDesktop = func() error {
		installed++
		return errors.New("read-only desktop")
	}
	root := t.TempDir()
	dirs := dataDirs{config: filepath.Join(root, "config"), cache: filepath.Join(root, "cache")}
	for _, n := range []string{"messages.db", "session.wa", "app.db", "app.db-wal"} {
		writeTestFile(t, filepath.Join(dirs.config, n))
	}
	writeTestFile(t, filepath.Join(dirs.config, "app_settings.json"))
	writeTestFile(t, filepath.Join(dirs.cache, "idxdb"))

	var logs strings.Builder
	log := newTextLogger(&logs, "Main", "INFO")
	if code := runReal(gtkConfig{}, dirs, log); code != 0 {
		t.Fatalf("code = %d\n%s", code, logs.String())
	}
	if len(*runs) != 1 || !(*runs)[0].Unique {
		t.Fatalf("runs = %+v, want one unique run", *runs)
	}
	if installed != 1 || !strings.Contains(logs.String(), "desktop integration: read-only desktop") {
		t.Fatalf("expected one non-fatal desktop integration attempt, got %d\n%s", installed, logs.String())
	}
	for _, n := range []string{"messages.db", "session.wa", "app.db", "app.db-wal"} {
		if _, err := os.Lstat(filepath.Join(dirs.config, n)); err == nil {
			t.Errorf("%s not removed", n)
		}
	}
	for _, p := range []string{filepath.Join(dirs.config, "app_settings.json"), filepath.Join(dirs.config, "data.db"), filepath.Join(dirs.config, "session.db")} {
		if _, err := os.Lstat(p); err != nil {
			t.Errorf("%s missing: %v", p, err)
		}
	}
	if !strings.Contains(logs.String(), "removed legacy data: "+filepath.Join(dirs.config, "messages.db")) {
		t.Fatalf("removals not logged:\n%s", logs.String())
	}
	// A screenshot run skips integration and the legacy data is already gone.
	logs.Reset()
	cfg := gtkConfig{opts: gtkui.Options{Screenshot: "test.png"}}
	if code := runReal(cfg, dirs, log); code != 0 || installed != 1 || strings.Contains(logs.String(), "removed legacy") {
		t.Fatalf("second run: %d\n%s", code, logs.String())
	}
}

func TestRunRealOpenError(t *testing.T) {
	stubSeams(t, 0)
	newBackend = func(backend.Options) (model.Backend, error) { return nil, errors.New("boom") }
	var logs strings.Builder
	root := t.TempDir()
	// A symlinked legacy name is reported as a warning, not fatal.
	if err := os.MkdirAll(filepath.Join(root, "c"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "elsewhere"), filepath.Join(root, "c", "messages.db")); err != nil {
		t.Fatal(err)
	}
	code := runReal(gtkConfig{}, dataDirs{config: filepath.Join(root, "c"), cache: filepath.Join(root, "k")}, newTextLogger(&logs, "Main", "DEBUG"))
	if code != 1 {
		t.Fatalf("code = %d", code)
	}
	if !strings.Contains(logs.String(), "[Main INFO] legacy data cleanup: backend: legacy path is a symlink") || strings.Contains(logs.String(), "WARN") {
		t.Fatalf("symlink refusal not logged at INFO:\n%s", logs.String())
	}
	if _, err := openReal(dataDirs{config: filepath.Join(root, "c"), cache: filepath.Join(root, "k")}, newTextLogger(&logs, "Main", "INFO")); err == nil || !strings.Contains(err.Error(), "open backend: boom") {
		t.Fatalf("openReal error = %v", err)
	}
}

func TestOpenRealSettingsError(t *testing.T) {
	stubSeams(t, 0)
	loadAppSettings = func() error { return errors.New("unreadable settings") }
	newBackend = func(backend.Options) (model.Backend, error) {
		t.Fatal("opened backend after settings read failed")
		return nil, nil
	}
	_, err := openReal(dataDirs{config: t.TempDir(), cache: t.TempDir()}, newTextLogger(&strings.Builder{}, "Main", "INFO"))
	if err == nil || !strings.Contains(err.Error(), "unreadable settings") {
		t.Fatalf("openReal error = %v", err)
	}
}

func TestRunRealRefusesLockedAccount(t *testing.T) {
	stubSeams(t, 0)
	integrateDesktop = func() error {
		t.Fatal("changed desktop while another instance held the account lock")
		return nil
	}
	root := t.TempDir()
	dirs := dataDirs{config: filepath.Join(root, "config"), cache: filepath.Join(root, "cache")}
	if err := os.MkdirAll(dirs.config, 0o700); err != nil {
		t.Fatal(err)
	}
	lock, err := fileopen.Lock(filepath.Join(dirs.config, "instance.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	newBackend = func(backend.Options) (model.Backend, error) {
		t.Fatal("opened backend while another instance held the account lock")
		return nil, nil
	}
	if code := runReal(gtkConfig{}, dirs, newTextLogger(&strings.Builder{}, "Main", "INFO")); code != 1 {
		t.Fatalf("code = %d, want lock failure", code)
	}
}

// closeErrBackend fails Close.
type closeErrBackend struct{ model.Backend }

func (closeErrBackend) Close() error { return errors.New("close failed") }

func TestRunRealCloseErrorLogged(t *testing.T) {
	stubSeams(t, 3)
	newBackend = func(backend.Options) (model.Backend, error) { return closeErrBackend{}, nil }
	var logs strings.Builder
	root := t.TempDir()
	code := runReal(gtkConfig{}, dataDirs{config: filepath.Join(root, "c"), cache: filepath.Join(root, "k")}, newTextLogger(&logs, "Main", "INFO"))
	if code != 3 || !strings.Contains(logs.String(), "close backend: close failed") {
		t.Fatalf("code=%d logs:\n%s", code, logs.String())
	}
}

func TestDefaultDataDirs(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", "/tmp/x-cache")
	d, err := defaultDataDirs()
	if err != nil {
		t.Fatal(err)
	}
	if d.cache != filepath.Join("/tmp/x-cache", "whats4linux") || d.config != misc.ConfigDir {
		t.Fatalf("dirs = %+v", d)
	}
	t.Setenv("XDG_CACHE_HOME", "")
	t.Setenv("HOME", "")
	if _, err := defaultDataDirs(); err == nil {
		t.Fatal("no cache dir: want error")
	}
}

func TestStartRealWithoutDirs(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", "")
	t.Setenv("HOME", "")
	stubSeams(t, 0)
	if code := startReal(gtkConfig{}); code != 1 {
		t.Fatalf("code = %d", code)
	}
}

func TestTextLogger(t *testing.T) {
	var b strings.Builder
	l := newTextLogger(&b, "Main", "warn").(*textLogger)
	l.now = func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 6e6, time.UTC) }
	l.Debugf("d")
	l.Infof("i")
	l.Warnf("w %d", 1)
	sub := l.Sub("Client")
	sub.Errorf("e %s", "x")
	want := "03:04:05.006 [Main WARN] w 1\n03:04:05.006 [Main/Client ERROR] e x\n"
	if b.String() != want {
		t.Fatalf("got %q, want %q", b.String(), want)
	}
	b.Reset()
	all := newTextLogger(&b, "M", "bogus") // unknown level → INFO
	all.Debugf("hidden")
	all.Infof("shown")
	if !strings.HasSuffix(b.String(), "[M INFO] shown\n") || strings.Contains(b.String(), "hidden") {
		t.Fatalf("got %q", b.String())
	}
	b.Reset()
	dbg := newTextLogger(&b, "M", "DEBUG")
	dbg.Debugf("x")
	if !strings.Contains(b.String(), "[M DEBUG] x") {
		t.Fatalf("got %q", b.String())
	}
}

func TestLogCleanupErrors(t *testing.T) {
	var b strings.Builder
	log := newTextLogger(&b, "M", "INFO")
	logCleanupErrors(log, nil)
	if b.Len() != 0 {
		t.Fatalf("nil error logged: %q", b.String())
	}
	sym := fmt.Errorf("%w: /x/app.db", backend.ErrSymlinkRefused)
	logCleanupErrors(log, errors.Join(sym, errors.New("permission denied")))
	logCleanupErrors(log, errors.New("single"))
	want := []string{
		"[M INFO] legacy data cleanup: backend: legacy path is a symlink; left alone: /x/app.db",
		"[M WARN] legacy data cleanup: permission denied",
		"[M WARN] legacy data cleanup: single",
	}
	for _, w := range want {
		if !strings.Contains(b.String(), w) {
			t.Errorf("missing %q in\n%s", w, b.String())
		}
	}
	// A WARN-level logger hides the symlink notice.
	b.Reset()
	logCleanupErrors(newTextLogger(&b, "M", "WARN"), sym)
	if b.Len() != 0 {
		t.Fatalf("symlink notice shown at WARN level: %q", b.String())
	}
}
