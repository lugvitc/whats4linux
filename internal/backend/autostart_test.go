package backend

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/lugvitc/whats4linux/internal/desktop"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/settings"
)

// m6sTestEnv is a getenv over a fixed map.
func m6sTestEnv(env map[string]string) func(string) string {
	return func(k string) string { return env[k] }
}

// m6sTestAutostart points newAutostartFn at a temp config home with a
// stable (non-temporary) program path; it returns the manager.
func m6sTestAutostart(t *testing.T) autostart {
	t.Helper()
	home := t.TempDir()
	getenv := m6sTestEnv(map[string]string{"XDG_CONFIG_HOME": home, "TMPDIR": "/nonexistent-tmp"})
	a := newAutostart(getenv, func() (string, error) { return "/opt/Whats 4 Linux/whats4linux", nil })
	orig := newAutostartFn
	newAutostartFn = func() autostart { return a }
	t.Cleanup(func() { newAutostartFn = orig })
	return a
}

func TestNewAutostartDir(t *testing.T) {
	exe := func() (string, error) { return "/x", nil }
	for _, c := range []struct {
		env  map[string]string
		want string
	}{
		{map[string]string{"XDG_CONFIG_HOME": "/cfg", "HOME": "/home/u"}, "/cfg/autostart"},
		{map[string]string{"XDG_CONFIG_HOME": "rel/cfg", "HOME": "/home/u"}, "/home/u/.config/autostart"},
		{map[string]string{"HOME": "/home/u"}, "/home/u/.config/autostart"},
		{map[string]string{"HOME": "relative"}, ""},
		{map[string]string{}, ""},
	} {
		a := newAutostart(m6sTestEnv(c.env), exe)
		if a.dir != c.want {
			t.Errorf("%v → %q, want %q", c.env, a.dir, c.want)
		}
		if c.want == "" {
			if a.Path() != "" || a.Enabled() || a.Set(true) == nil || a.Set(false) == nil {
				t.Errorf("no home: path %q", a.Path())
			}
		} else if a.Path() != filepath.Join(c.want, "net.lugvitc.whats4linux.desktop") {
			t.Errorf("path %q", a.Path())
		}
	}
	if real := newAutostartFn(); real.exe == nil || real.getenv == nil {
		t.Error("production autostart not wired")
	}
}

func TestAutostartExec(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin", "whats4linux")
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(bin, link); err != nil {
		t.Fatal(err)
	}
	appimage := filepath.Join(dir, "My Apps", "W4L.AppImage")
	if err := os.MkdirAll(filepath.Dir(appimage), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(appimage, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	notTmp := "/nonexistent-tmp" // so t.TempDir paths count as installed
	none := func(string) bool { return false }
	exe := func(p string) func() (string, error) { return func() (string, error) { return p, nil } }
	for _, c := range []struct {
		name    string
		env     map[string]string
		exe     func() (string, error)
		exists  func(string) bool
		want    string
		wantErr error
	}{
		{"plain binary", map[string]string{"TMPDIR": notTmp}, exe(bin), none, bin, nil},
		{"symlinked binary resolves", map[string]string{"TMPDIR": notTmp}, exe(link), none, bin, nil},
		{"missing binary kept as is", map[string]string{"TMPDIR": notTmp}, exe("/usr/bin/whats4linux"), none, "/usr/bin/whats4linux", nil},
		{"$APPIMAGE wins", map[string]string{"TMPDIR": notTmp, "APPIMAGE": appimage}, exe(bin), autostartExists, `"` + appimage + `"`, nil},
		{"relative $APPIMAGE ignored", map[string]string{"TMPDIR": notTmp, "APPIMAGE": "W4L.AppImage"}, exe(bin), func(string) bool { return true }, "flatpak run net.lugvitc.whats4linux", nil},
		{"missing $APPIMAGE ignored", map[string]string{"TMPDIR": notTmp, "APPIMAGE": "/gone.AppImage"}, exe(bin), none, bin, nil},
		{"invalid UTF-8 $APPIMAGE ignored", map[string]string{"TMPDIR": notTmp, "APPIMAGE": "/x\xff"}, exe(bin), func(p string) bool { return p != "/.flatpak-info" }, bin, nil},
		{"flatpak by info file", map[string]string{"TMPDIR": notTmp}, exe(bin), func(p string) bool { return p == "/.flatpak-info" }, "flatpak run net.lugvitc.whats4linux", nil},
		{"flatpak by env", map[string]string{"TMPDIR": notTmp, "FLATPAK_ID": "net.lugvitc.whats4linux"}, exe(bin), none, "flatpak run net.lugvitc.whats4linux", nil},
		{"temp dir binary", map[string]string{"TMPDIR": dir}, exe(bin), none, "", model.ErrUnsupported},
		{"default /tmp", map[string]string{}, exe("/tmp/x/whats4linux"), none, "", model.ErrUnsupported},
		{"relative TMPDIR means /tmp", map[string]string{"TMPDIR": "tmp"}, exe("/tmp/whats4linux"), none, "", model.ErrUnsupported},
		{"/tmp itself is not inside", map[string]string{}, exe("/tmpfoo/whats4linux"), none, "/tmpfoo/whats4linux", nil},
		{"go-build cache", map[string]string{"TMPDIR": notTmp}, exe("/home/u/.cache/go-build1234/b001/exe/main"), none, "", model.ErrUnsupported},
		{"relative program", map[string]string{"TMPDIR": notTmp}, exe("whats4linux"), none, "", model.ErrUnsupported},
		{"invalid UTF-8 program", map[string]string{"TMPDIR": notTmp}, exe("/opt/w\xff/x"), none, "", model.ErrUnsupported},
		{"executable unknown", map[string]string{"TMPDIR": notTmp}, func() (string, error) { return "", errors.New("no /proc") }, none, "", nil},
		{"spaces quoted", map[string]string{"TMPDIR": notTmp}, exe("/opt/Whats 4 Linux/w4l"), none, `"/opt/Whats 4 Linux/w4l"`, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := autostartExec(m6sTestEnv(c.env), c.exe, c.exists)
			if c.wantErr != nil || c.name == "executable unknown" {
				if err == nil || (c.wantErr != nil && !errors.Is(err, c.wantErr)) {
					t.Fatalf("got %q %v, want %v", got, err, c.wantErr)
				}
				return
			}
			if err != nil || got != c.want {
				t.Fatalf("got %q %v, want %q", got, err, c.want)
			}
		})
	}
	// The real /tmp, reached through a symlinked TMPDIR, still counts.
	tl := filepath.Join(dir, "tmplink")
	if err := os.Symlink(dir, tl); err == nil {
		if _, err := autostartExec(m6sTestEnv(map[string]string{"TMPDIR": tl}), exe(bin), none); !errors.Is(err, model.ErrUnsupported) {
			t.Fatalf("symlinked TMPDIR: %v", err)
		}
	}
}

func TestDesktopEntryQuoting(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"/usr/bin/whats4linux", "/usr/bin/whats4linux"},
		{"", `""`},
		{"/opt/a b/w", `"/opt/a b/w"`},
		{`/opt/a"b/w`, `"/opt/a\\"b/w"`},
		{"/opt/a`b/w", "\"/opt/a\\\\`b/w\""},
		{"/opt/$HOME/w", `"/opt/\\$HOME/w"`},
		{`/opt/a\b/w`, `"/opt/a\\\\b/w"`},
		{"/opt/100%/w", "/opt/100%%/w"},
		{"/opt/100% x/w", `"/opt/100%% x/w"`},
		{"/opt/%f", "/opt/%%f"},
		{"/opt/a'b", `"/opt/a'b"`},
		{"/opt/a;b&c|d", `"/opt/a;b&c|d"`},
		{"/opt/ünïcödé/✓", "/opt/ünïcödé/✓"},
		{"/opt/a\nb", `"/opt/a\nb"`},
		{"/opt/a\tb", `"/opt/a\tb"`},
		{"/opt/a\rb", "/opt/a\\rb"},
		{"/opt/~user/(x)*?#<>", `"/opt/~user/(x)*?#<>"`},
	} {
		if got := desktop.QuoteExecArg(c.in); got != c.want {
			t.Errorf("QuoteExecArg(%q) = %s, want %s", c.in, got, c.want)
		}
	}
	e := desktopEntry(`"/opt/a b/w"`)
	for _, line := range []string{"[Desktop Entry]", "Type=Application", "Name=Whats4Linux", `Exec="/opt/a b/w"`,
		"Icon=net.lugvitc.whats4linux", "Terminal=false", "X-GNOME-Autostart-enabled=true", "X-Whats4Linux-Autostart=true"} {
		if !strings.Contains(e, line+"\n") {
			t.Errorf("entry lacks %q:\n%s", line, e)
		}
	}
	if !strings.HasPrefix(e, "[Desktop Entry]\n") || strings.Count(e, "\n") != 8 {
		t.Errorf("entry shape:\n%s", e)
	}
}

func TestAutostartSetEnabled(t *testing.T) {
	a := m6sTestAutostart(t)
	if a.Enabled() {
		t.Fatal("enabled before Set")
	}
	if err := a.Set(false); err != nil {
		t.Fatalf("off when absent: %v", err)
	}
	if err := a.Set(true); err != nil {
		t.Fatal(err)
	}
	if !a.Enabled() {
		t.Fatal("not enabled after Set(true)")
	}
	raw, err := os.ReadFile(a.Path())
	if err != nil || !strings.Contains(string(raw), `Exec="/opt/Whats 4 Linux/whats4linux"`+"\n") {
		t.Fatalf("entry %s %v", raw, err)
	}
	fi, _ := os.Stat(a.Path())
	di, _ := os.Stat(a.dir)
	if fi.Mode().Perm() != 0o644 || di.Mode().Perm() != 0o755 {
		t.Fatalf("modes %v %v", fi.Mode(), di.Mode())
	}
	if err := a.Set(true); err != nil || !a.Enabled() {
		t.Fatalf("idempotent on: %v", err)
	}
	ents, _ := os.ReadDir(a.dir)
	if len(ents) != 1 {
		t.Fatalf("stray files %v", ents)
	}
	if err := a.Set(false); err != nil || a.Enabled() {
		t.Fatalf("off: %v", err)
	}
	if _, err := os.Stat(a.Path()); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("file not removed")
	}
	if err := a.Set(false); err != nil {
		t.Fatalf("idempotent off: %v", err)
	}
	// A foreign file with our name is neither reported nor removed.
	foreign := "[Desktop Entry]\nExec=whats4linux --minimized\n# X-Whats4Linux-Autostart=true is not on its own line\n"
	if err := os.WriteFile(a.Path(), []byte(foreign), 0o644); err != nil {
		t.Fatal(err)
	}
	if a.Enabled() {
		t.Fatal("foreign file reported enabled")
	}
	if err := a.Set(false); !errors.Is(err, errAutostartForeign) {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(a.Path()); string(raw) != foreign {
		t.Fatal("foreign file removed")
	}
	// Turning it on does not take the name over (TestAutostartForeignEntryKept).
	if err := a.Set(true); !errors.Is(err, errAutostartForeign) || a.Enabled() {
		t.Fatalf("take over: %v", err)
	}
	// A directory with our name is neither ours nor writable.
	_ = os.Remove(a.Path())
	if err := os.Mkdir(a.Path(), 0o755); err != nil {
		t.Fatal(err)
	}
	if a.Enabled() || a.Set(true) == nil {
		t.Fatal("directory accepted")
	}
	if err := a.Set(false); !errors.Is(err, errAutostartForeign) {
		t.Fatal(err)
	}
	_ = os.Remove(a.Path())
	// A temporary build is refused, nothing written.
	tmpA := a
	tmpA.exe = func() (string, error) { return "/tmp/go-build1/exe/main", nil }
	if err := tmpA.Set(true); !errors.Is(err, model.ErrUnsupported) {
		t.Fatalf("temp build: %v", err)
	}
	if a.Enabled() {
		t.Fatal("entry written for a temp build")
	}
}

func TestAutostartWriteFailures(t *testing.T) {
	a := m6sTestAutostart(t)
	// The autostart dir cannot be created (its parent is a file).
	blocked := a
	parent := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(parent, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	blocked.dir = filepath.Join(parent, "autostart")
	if err := blocked.Set(true); err == nil {
		t.Fatal("dir under a file")
	}
	if err := os.MkdirAll(a.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	boom := errors.New("boom")
	orig := autostartWrite
	autostartWrite = func(string, string, string) error { return boom }
	err := a.Set(true)
	autostartWrite = orig
	if !errors.Is(err, boom) || a.Enabled() {
		t.Fatalf("write failure: %v", err)
	}
	// The real writer's own failures leave no temp file.
	if err := autostartWrite(filepath.Join(a.dir, "missing"), a.Path(), "x"); err == nil {
		t.Fatal("temp in a missing dir")
	}
	if err := autostartWrite(a.dir, filepath.Join(a.dir, "missing", "x.desktop"), "x"); err == nil {
		t.Fatal("rename into a missing dir")
	}
	if ents, _ := os.ReadDir(a.dir); len(ents) != 0 {
		t.Fatalf("leftovers %v", ents)
	}
	if runtime.GOOS != "linux" || os.Getuid() == 0 {
		return
	}
	// Unremovable entry: Set(false) reports it.
	if err := a.Set(true); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(a.dir, 0o555); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(a.dir, 0o755)
	if err := a.Set(false); err == nil {
		t.Fatal("remove in a read-only dir")
	}
	// Unsearchable dir: the target cannot be checked.
	if err := os.Chmod(a.dir, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := a.Set(true); err == nil {
		t.Fatal("unsearchable dir")
	}
}

func TestAutostartRefusesSymlink(t *testing.T) {
	a := m6sTestAutostart(t)
	elsewhere := filepath.Join(t.TempDir(), "elsewhere.desktop")
	if err := os.WriteFile(elsewhere, []byte(desktopEntry("x")), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(a.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, a.Path()); err != nil {
		t.Fatal(err)
	}
	if a.Enabled() {
		t.Fatal("symlink reported enabled")
	}
	if err := a.Set(true); !errors.Is(err, settings.ErrSymlink) {
		t.Fatalf("on through symlink: %v", err)
	}
	if err := a.Set(false); !errors.Is(err, settings.ErrSymlink) {
		t.Fatalf("off with a symlink: %v", err)
	}
	if fi, err := os.Lstat(a.Path()); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("symlink touched")
	}
	if raw, _ := os.ReadFile(elsewhere); string(raw) != desktopEntry("x") {
		t.Fatal("symlink target changed")
	}
	// A symlinked autostart directory.
	b := m6sTestAutostart(t)
	realDir := t.TempDir()
	if err := os.MkdirAll(filepath.Dir(b.dir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realDir, b.dir); err != nil {
		t.Fatal(err)
	}
	if err := b.Set(true); !errors.Is(err, settings.ErrSymlink) {
		t.Fatalf("symlinked dir: %v", err)
	}
	if ents, _ := os.ReadDir(realDir); len(ents) != 0 {
		t.Fatal("wrote through the symlinked dir")
	}
}

func TestDesktopIDMatchesPackaging(t *testing.T) {
	for _, p := range []string{
		"../../packaging/AppImage/AppDir/net.lugvitc.whats4linux.desktop",
		"../../packaging/AppImage/AppDir/usr/share/applications/net.lugvitc.whats4linux.desktop",
	} {
		if filepath.Base(p) != desktopID+".desktop" {
			t.Fatalf("id %s", desktopID)
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("packaged entry: %v", err)
		}
		if !strings.Contains(string(raw), "\nIcon="+desktopID+"\n") || !strings.Contains(string(raw), "\nName=Whats4Linux\n") {
			t.Fatalf("packaged entry differs from ours:\n%s", raw)
		}
	}
}
