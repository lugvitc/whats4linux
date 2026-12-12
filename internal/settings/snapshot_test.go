package settings

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/lugvitc/whats4linux/internal/misc"
)

// withLoaded is withConfigDir plus LoadSettings, resetting the preview
// cache afterwards.
func withLoaded(t *testing.T) string {
	t.Helper()
	dir := withConfigDir(t)
	LoadSettings()
	t.Cleanup(func() { showPreviews.Store(true) })
	return dir
}

func TestSnapshotIsCopy(t *testing.T) {
	withLoaded(t)
	if s := Snapshot(); s == nil || len(s) != 0 {
		t.Fatalf("empty snapshot %v", s)
	}
	if err := SaveSettings(map[string]any{"theme": "dark"}); err != nil {
		t.Fatal(err)
	}
	s := Snapshot()
	s["theme"] = "light"
	s["new"] = 1
	if got := Snapshot(); got["theme"] != "dark" || got["new"] != nil {
		t.Fatalf("snapshot aliases the store: %v", got)
	}
	// Before any load the (empty) map is still copied, never nil.
	settingsInstance.mu.Lock()
	settingsInstance.data = nil
	settingsInstance.mu.Unlock()
	if s := Snapshot(); s == nil {
		t.Fatal("nil snapshot")
	}
}

func TestUpdateCopyOnWriteAndPersist(t *testing.T) {
	dir := withLoaded(t)
	if err := Update(nil); err == nil {
		t.Fatal("nil update accepted")
	}
	if err := Update(func(m map[string]any) { m["theme"] = "dark"; m["fontScale"] = 110 }); err != nil {
		t.Fatal(err)
	}
	if s := Snapshot(); s["theme"] != "dark" || s["fontScale"] != 110 {
		t.Fatalf("memory %v", s)
	}
	file := filepath.Join(dir, "app_settings.json")
	raw, err := os.ReadFile(file)
	if err != nil || !bytes.Contains(raw, []byte(`"theme":"dark"`)) {
		t.Fatalf("file %s %v", raw, err)
	}
	if fi, _ := os.Stat(file); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode())
	}
	// A failed write leaves memory and file untouched.
	before := Snapshot()
	settingsInstance.mu.Lock()
	settingsInstance.path = filepath.Join(dir, "missing-dir", "x", "app_settings.json")
	settingsInstance.mu.Unlock()
	if err := os.WriteFile(filepath.Join(dir, "missing-dir"), []byte("file, not dir"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Update(func(m map[string]any) { m["theme"] = "light" }); err == nil {
		t.Fatal("write into a file-as-dir succeeded")
	}
	if s := Snapshot(); s["theme"] != before["theme"] {
		t.Fatalf("memory changed after failed write: %v", s)
	}
	raw2, _ := os.ReadFile(file)
	if !bytes.Equal(raw, raw2) {
		t.Fatalf("file changed: %s", raw2)
	}
	// Not loaded at all: refused.
	_ = CloseSettings()
	if err := Update(func(map[string]any) {}); err == nil {
		t.Fatal("update after close succeeded")
	}
	// A panicking f releases the lock.
	func() {
		defer func() { _ = recover() }()
		_ = Update(func(map[string]any) { panic("boom") })
	}()
	_ = Snapshot() // would deadlock if the lock leaked
}

func TestUpdateKeepsNotificationSwitch(t *testing.T) {
	withLoaded(t)
	if err := SetNotificationsEnabled(false); err != nil {
		t.Fatal(err)
	}
	// f deleting the key does not reset the switch.
	if err := Update(func(m map[string]any) { delete(m, notificationsKey); m["x"] = 1 }); err != nil {
		t.Fatal(err)
	}
	if GetNotificationsEnabled() || Snapshot()[notificationsKey] != false {
		t.Fatalf("switch lost: %v", Snapshot())
	}
	// f setting it wins.
	if err := Update(func(m map[string]any) { m[notificationsKey] = true }); err != nil {
		t.Fatal(err)
	}
	if !GetNotificationsEnabled() {
		t.Fatal("switch set by f ignored")
	}
	// Never persisted: f deleting it leaves it absent (default on).
	_ = CloseSettings()
	settingsInstance.data = map[string]any{}
	LoadSettings()
	if err := Update(func(m map[string]any) { delete(m, notificationsKey) }); err != nil {
		t.Fatal(err)
	}
	if !GetNotificationsEnabled() {
		t.Fatal("default switch")
	}
}

func TestShowPreviewsCached(t *testing.T) {
	dir := withLoaded(t)
	if !ShowPreviews() {
		t.Fatal("default previews off")
	}
	if err := Update(func(m map[string]any) { m[showPreviewsKey] = false }); err != nil {
		t.Fatal(err)
	}
	if ShowPreviews() {
		t.Fatal("Update did not refresh the cache")
	}
	if err := SaveSettings(map[string]any{showPreviewsKey: true}); err != nil {
		t.Fatal(err)
	}
	if !ShowPreviews() {
		t.Fatal("SaveSettings did not refresh the cache")
	}
	if err := os.WriteFile(filepath.Join(dir, "app_settings.json"), []byte(`{"showPreviews":false}`), 0o600); err != nil {
		t.Fatal(err)
	}
	LoadSettings()
	if ShowPreviews() {
		t.Fatal("LoadSettings did not refresh the cache")
	}
	// A wrong type falls back to on.
	if err := Update(func(m map[string]any) { m[showPreviewsKey] = "no" }); err != nil {
		t.Fatal(err)
	}
	if !ShowPreviews() {
		t.Fatal("wrong type not defaulted")
	}
	// SetNotificationsEnabled leaves it alone.
	if err := Update(func(m map[string]any) { m[showPreviewsKey] = false }); err != nil {
		t.Fatal(err)
	}
	if err := SetNotificationsEnabled(false); err != nil || ShowPreviews() {
		t.Fatalf("switch toggled previews: %v", err)
	}
}

func TestCustomCSSSymlinkRefused(t *testing.T) {
	dir := withLoaded(t)
	if css, err := ReadCustomCSS(); err != nil || css != "" {
		t.Fatalf("missing file: %q %v", css, err)
	}
	real := filepath.Join(t.TempDir(), "elsewhere.css")
	if err := os.WriteFile(real, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, customCSSFile)
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadCustomCSS(); !errors.Is(err, ErrSymlink) {
		t.Fatalf("read through symlink: %v", err)
	}
	if err := WriteCustomCSS("x{}"); !errors.Is(err, ErrSymlink) {
		t.Fatalf("write through symlink: %v", err)
	}
	if raw, _ := os.ReadFile(real); string(raw) != "secret" {
		t.Fatalf("symlink target overwritten: %q", raw)
	}
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("symlink replaced")
	}
	// A dangling symlink is refused too.
	_ = os.Remove(link)
	if err := os.Symlink(filepath.Join(dir, "nowhere"), link); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadCustomCSS(); !errors.Is(err, ErrSymlink) {
		t.Fatalf("dangling read: %v", err)
	}
	if err := WriteCustomCSS("x"); !errors.Is(err, ErrSymlink) {
		t.Fatalf("dangling write: %v", err)
	}
}

func TestCustomCSSNotRegular(t *testing.T) {
	dir := withLoaded(t)
	path := filepath.Join(dir, customCSSFile)
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadCustomCSS(); err == nil {
		t.Fatal("read a directory")
	}
	if err := WriteCustomCSS("x"); err == nil {
		t.Fatal("wrote over a directory")
	}
	_ = os.Remove(path)
	// A FIFO neither blocks nor reads.
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	if _, err := ReadCustomCSS(); err == nil || errors.Is(err, ErrSymlink) {
		t.Fatalf("fifo: %v", err)
	}
}

func TestWriteCustomCSSAtomic0600(t *testing.T) {
	dir := withLoaded(t)
	css := "/* ünïcödé ✓ */\nwindow { color: red; }\n"
	if err := WriteCustomCSS(css); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, customCSSFile)
	fi, err := os.Stat(path)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v %v", fi, err)
	}
	if got, err := ReadCustomCSS(); err != nil || got != css {
		t.Fatalf("round trip %q %v", got, err)
	}
	// Overwrite with empty; no temp files left behind.
	if err := WriteCustomCSS(""); err != nil {
		t.Fatal(err)
	}
	if got, _ := ReadCustomCSS(); got != "" {
		t.Fatalf("empty %q", got)
	}
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		if strings.Contains(e.Name(), ".tmp") {
			t.Fatalf("temp file left: %s", e.Name())
		}
	}
	// Size limit on both sides.
	big := strings.Repeat("a", MaxCustomCSSFile)
	if err := WriteCustomCSS(big); err != nil {
		t.Fatalf("at limit: %v", err)
	}
	if got, err := ReadCustomCSS(); err != nil || len(got) != MaxCustomCSSFile {
		t.Fatalf("read at limit %d %v", len(got), err)
	}
	if err := WriteCustomCSS(big + "a"); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("over limit: %v", err)
	}
	if err := os.WriteFile(path, []byte(big+"a"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadCustomCSS(); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("read over limit: %v", err)
	}
}

func TestCustomCSSErrors(t *testing.T) {
	withLoaded(t)
	orig := misc.ConfigDir
	misc.ConfigDir = ""
	if _, err := ReadCustomCSS(); err == nil {
		t.Error("read without config dir")
	}
	if err := WriteCustomCSS("x"); err == nil {
		t.Error("write without config dir")
	}
	// Config dir is a file: neither the dir nor the temp file can be made.
	f := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(f, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	misc.ConfigDir = f
	if err := WriteCustomCSS("x"); err == nil {
		t.Error("write under a file")
	}
	if _, err := ReadCustomCSS(); err == nil {
		t.Error("read under a file")
	}
	misc.ConfigDir = orig
	if os.Getuid() == 0 {
		t.Skip("root ignores permissions")
	}
	// Read-only config dir: the temp file cannot be created; the old file stays.
	ro := t.TempDir()
	misc.ConfigDir = ro
	defer func() { misc.ConfigDir = orig }()
	if err := WriteCustomCSS("old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(ro, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(ro, 0o700)
	if err := WriteCustomCSS("new"); err == nil {
		t.Error("write into a read-only dir")
	}
	if got, _ := ReadCustomCSS(); got != "old" {
		t.Errorf("old file changed: %q", got)
	}
	// Unreadable file.
	_ = os.Chmod(ro, 0o700)
	p := filepath.Join(ro, customCSSFile)
	_ = os.Chmod(p, 0o000)
	if _, err := ReadCustomCSS(); err == nil {
		t.Error("read an unreadable file")
	}
}

func TestSnapshotConcurrent(t *testing.T) {
	withLoaded(t)
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Add(3)
		go func() {
			defer wg.Done()
			for range 50 {
				m := Snapshot()
				m["mutate"] = i // never visible to others
				_ = ShowPreviews()
				_ = GetNotificationsEnabled()
			}
		}()
		go func() {
			defer wg.Done()
			for j := range 20 {
				_ = SetNotificationsEnabled(j%2 == 0)
			}
		}()
		go func() {
			defer wg.Done()
			for j := range 20 {
				_ = Update(func(m map[string]any) { m[showPreviewsKey] = j%2 == 0; m["n"] = j })
			}
		}()
	}
	wg.Wait()
	if _, ok := Snapshot()["mutate"]; ok {
		t.Fatal("a snapshot write leaked into the store")
	}
}

func TestWriteCustomCSSStepFailures(t *testing.T) {
	dir := withLoaded(t)
	if err := WriteCustomCSS("old"); err != nil {
		t.Fatal(err)
	}
	boom := errors.New("boom")
	for name, set := range map[string]func(){
		"chmod":  func() { cssChmod = func(string, os.FileMode) error { return boom } },
		"rename": func() { cssRename = func(string, string) error { return boom } },
	} {
		t.Run(name, func(t *testing.T) {
			set()
			defer func() { cssChmod, cssRename = os.Chmod, os.Rename }()
			if err := WriteCustomCSS("new"); !errors.Is(err, boom) {
				t.Fatalf("err %v", err)
			}
			if got, _ := ReadCustomCSS(); got != "old" {
				t.Fatalf("old file changed: %q", got)
			}
			ents, _ := os.ReadDir(dir)
			for _, e := range ents {
				if strings.Contains(e.Name(), ".tmp") {
					t.Fatalf("temp file left: %s", e.Name())
				}
			}
		})
	}
	if os.Getuid() == 0 {
		t.Skip("root ignores permissions")
	}
	// A config dir without search permission: the target cannot be checked.
	if err := os.Chmod(dir, 0o600); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0o700)
	if err := WriteCustomCSS("x"); err == nil || errors.Is(err, ErrSymlink) {
		t.Fatalf("unsearchable dir: %v", err)
	}
}
