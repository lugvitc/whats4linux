package updater

import (
	"bytes"
	"crypto/sha256"
	"debug/elf"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

const ourAddress = "gh-releases-zsync|lugvitc|whats4linux|latest|" + appImageName + indexExt

// elfWith returns an ELF file with a .upd_info section, as the AppImage
// runtime has one. section "" leaves it out.
func elfWith(t *testing.T, section, info string) []byte {
	t.Helper()
	names := "\x00.shstrtab\x00" + section + "\x00"
	data := make([]byte, 1024)
	copy(data, info)
	const head, sect = 64, 64
	var b bytes.Buffer
	h := elf.Header64{
		Type: uint16(elf.ET_EXEC), Machine: uint16(elf.EM_X86_64), Version: 1,
		Shoff: uint64(head + len(names) + len(data)), Ehsize: head, Shentsize: sect, Shnum: 3, Shstrndx: 1,
	}
	copy(h.Ident[:], "\x7fELF\x02\x01\x01")
	sections := []elf.Section64{
		{},
		{Name: 1, Type: uint32(elf.SHT_STRTAB), Off: head, Size: uint64(len(names))},
		{Name: 11, Type: uint32(elf.SHT_PROGBITS), Off: uint64(head + len(names)), Size: uint64(len(data))},
	}
	for _, v := range []any{h, []byte(names), data, sections} {
		if err := binary.Write(&b, binary.LittleEndian, v); err != nil {
			t.Fatal(err)
		}
	}
	return b.Bytes()
}

func TestDetect(t *testing.T) {
	root := t.TempDir()
	write := func(name string, data []byte) string {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o755); err != nil {
			t.Fatal(err)
		}
		return path
	}
	link := func(to, name string) string {
		path := filepath.Join(root, name)
		if err := os.Symlink(to, path); err != nil {
			t.Fatal(err)
		}
		return path
	}
	ours := write("apps/W4L.AppImage", elfWith(t, ".upd_info", ourAddress))
	plain := write("apps/plain.AppImage", elfWith(t, ".upd_info", "zsync|https://github.com/lugvitc/whats4linux/releases/download/nightly/"+appImageName+indexExt))
	other := write("apps/Editor.AppImage", elfWith(t, ".upd_info", "gh-releases-zsync|a|editor|latest|Editor.AppImage.zsync"))
	alike := write("apps/Alike.AppImage", elfWith(t, ".upd_info", "zsync|https://x/Not"+appImageName+indexExt))
	none := write("apps/Old.AppImage", elfWith(t, ".upd_info", ""))
	bare := write("apps/Bare.AppImage", elfWith(t, ".other", ourAddress))
	text := write("apps/Text.AppImage", []byte("#!/bin/sh\n"))
	exe := write("mount/usr/lib/ld-linux-x86-64.so.2", nil)
	mount := filepath.Join(root, "mount")
	elsewhere := write("usr/bin/whats4linux", nil)
	sibling := write("mount2/whats4linux", nil)
	locked := write("locked/W4L.AppImage", elfWith(t, ".upd_info", ourAddress))

	for _, c := range []struct {
		name, image, dir, exe string
		want                  string // the target's path, "" = none
	}{
		{"ours", ours, mount, exe, ours},
		{"older address form", plain, mount, exe, plain},
		{"through links", link(ours, "W4L"), link(mount, "mnt"), exe, ours},
		{"not an AppImage", "", "", elsewhere, ""},
		{"no mount", ours, "", exe, ""},
		{"relative paths", "W4L.AppImage", "mount", exe, ""},
		// Started from a terminal that runs inside another AppImage.
		{"inherited, another program", other, mount, elsewhere, ""},
		{"inherited, even ours", ours, mount, elsewhere, ""},
		{"folder with the same beginning", ours, mount, sibling, ""},
		{"another program's AppImage", other, mount, exe, ""},
		{"similar name", alike, mount, exe, ""},
		{"built without an address", none, mount, exe, ""},
		{"no section", bare, mount, exe, ""},
		{"not a program", text, mount, exe, ""},
		{"gone", filepath.Join(root, "gone"), mount, exe, ""},
		{"a folder", filepath.Join(root, "apps"), mount, exe, ""},
		{"read-only folder", locked, mount, exe, ""},
	} {
		if c.name == "read-only folder" {
			if os.Geteuid() == 0 {
				continue // root writes everywhere
			}
			if err := os.Chmod(filepath.Dir(locked), 0o555); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.Chmod(filepath.Dir(locked), 0o755) })
		}
		env := map[string]string{"APPIMAGE": c.image, "APPDIR": c.dir}
		got := detect(func(k string) string { return env[k] }, func() (string, error) { return c.exe, nil })
		if got.Path != c.want || (got.Method == AppImage) != (c.want != "") {
			t.Errorf("%s: %+v, want %q", c.name, got, c.want)
		}
	}
	env := map[string]string{"APPIMAGE": ours, "APPDIR": mount}
	if got := detect(func(k string) string { return env[k] }, func() (string, error) { return "", os.ErrNotExist }); got.Method != NoMethod {
		t.Errorf("unknown program: %+v", got)
	}
	if got := Detect(); got.Method != NoMethod {
		t.Errorf("the test program: %+v", got)
	}
}

func TestWithoutBundle(t *testing.T) {
	const dir = "/tmp/.mount_W4L"
	got := withoutBundle([]string{
		"HOME=/home/x", "APPIMAGE=/x", "APPDIR=" + dir, "ARGV0=x", "OWD=/", envUpdated + "=-", envRestored + "=1",
		"PATH=" + dir + "/usr/bin:/usr/bin:/bin", "XDG_DATA_DIRS=" + dir + "/usr/share:/usr/share",
		"SSL_CERT_FILE=" + dir + "/etc/ca.pem", "GIO_MODULE_DIR=" + dir, "OTHER=" + dir + "2/x", "EMPTY=", "ODD",
	}, dir)
	want := []string{"HOME=/home/x", "PATH=/usr/bin:/bin", "XDG_DATA_DIRS=/usr/share", "OTHER=" + dir + "2/x", "EMPTY=", "ODD"}
	if !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
	if got := withoutBundle([]string{"A=b"}, ""); len(got) != 1 {
		t.Errorf("no mount: %q", got)
	}
}

// program is a shell script that stands for an AppImage: it notes that it ran
// (its name, its arguments, what it was told) and does body.
func program(name, body string) []byte {
	return []byte("#!/bin/sh\n" +
		`[ ! -e "/proc/self/fd/$KEEP" ] || echo leaked >>"$RAN"` + "\n" +
		`echo "` + name + ` [$*] updated=${` + envUpdated + `:+yes} restored=$` + envRestored + ` appdir=$APPDIR" >>"$RAN"` + "\n" + body + "\n")
}

// The script runs for real: the "app" is a process that ends, then the new
// version starts, or fails and the old one returns.
func TestRestart(t *testing.T) {
	const up = `: >"$` + envUpdated + `"`
	for _, c := range []struct {
		name, next string
		want       []string // what ran
		old        bool     // the old version is in place at the end
	}{
		{"works", up, []string{"new [--tray a b] updated=yes restored= appdir="}, false},
		{"works, crashes later", up + "\nexit 3", []string{"new [--tray a b] updated=yes restored= appdir="}, false},
		{"closed before it was up", "exit 0", []string{"new [--tray a b] updated=yes restored= appdir="}, false},
		{"does not start", "exit 1", []string{"new [--tray a b] updated=yes restored= appdir=", "old [--tray a b] updated= restored=1 appdir="}, true},
		{"crashes long after it came up, without a word", "sleep 2\nexit 1", []string{"new [--tray a b] updated=yes restored= appdir="}, false},
		{"killed", "kill -9 $$", []string{"new [--tray a b] updated=yes restored= appdir=", "old [--tray a b] updated= restored=1 appdir="}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			ran := filepath.Join(dir, "ran")
			t.Setenv("RAN", ran)
			t.Setenv("APPDIR", "/tmp/.mount_old")
			app := filepath.Join(dir, "my apps", "W4L $x.AppImage") // needs quoting
			os.Mkdir(filepath.Dir(app), 0o755)
			old, next := program("old", ""), program("new", c.next)
			file := filepath.Join(dir, "download")
			if err := errors.Join(os.WriteFile(app, old, 0o750), os.WriteFile(file, next, 0o600)); err != nil {
				t.Fatal(err)
			}
			running := exec.Command("sleep", "60")
			if err := running.Start(); err != nil {
				t.Fatal(err)
			}
			// Like the pipe of the AppImage runtime: open in whatever we start.
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			defer w.Close()
			keep, err := syscall.Dup(int(w.Fd()))
			if err != nil {
				t.Fatal(err)
			}
			defer syscall.Close(keep)
			t.Setenv("KEEP", strconv.Itoa(keep))
			patience := goBackWithin
			goBackWithin = time.Second
			t.Cleanup(func() { goBackWithin = patience })
			pid, args := ownPID, restartArgs
			ownPID = func() int { return running.Process.Pid }
			restartArgs = func() []string { return []string{"--tray", "a b"} }
			t.Cleanup(func() { ownPID, restartArgs = pid, args })

			cl := &Client{Target: Target{Method: AppImage, Path: app}, Dir: dir, Log: t.Logf, sum: sumOfBytes(next)}
			if err := cl.Restart(file); err != nil {
				t.Fatal(err)
			}
			if got, _ := os.ReadFile(app); !bytes.Equal(got, next) {
				t.Error("the new version is not in place")
			}
			if fi, err := os.Stat(app); err != nil || fi.Mode().Perm() != 0o750 {
				t.Errorf("mode %v %v", fi.Mode(), err)
			}
			if got, _ := os.ReadFile(previousPath(app)); !bytes.Equal(got, old) {
				t.Error("the old version was not kept")
			}
			time.Sleep(300 * time.Millisecond)
			if _, err := os.Stat(ran); err == nil {
				t.Error("started while the old version still ran")
			}
			running.Process.Kill()
			running.Wait()

			lines := waitFor(t, ran, len(c.want))
			if !slices.Equal(lines, c.want) {
				t.Errorf("ran %q, want %q", lines, c.want)
			}
			wantNow := next
			if c.old {
				wantNow = old
			}
			if got, _ := os.ReadFile(app); !bytes.Equal(got, wantNow) {
				t.Error("wrong version in place")
			}
			if c.name == "crashes long after it came up, without a word" {
				waitGone(t, previousPath(app))
				if again := waitFor(t, ran, len(c.want)); !slices.Equal(again, c.want) {
					t.Errorf("after the crash: %q", again)
				}
			}
			if rest, _ := filepath.Glob(filepath.Join(filepath.Dir(app), ".whats4linux-update-*")); len(rest) != 0 {
				t.Errorf("left behind: %v", rest)
			}
		})
	}
}

func sumOfBytes(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func waitGone(t *testing.T, path string) {
	t.Helper()
	for range 100 {
		if _, err := os.Stat(path); err != nil {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Errorf("%s stays", filepath.Base(path))
}

// A program that unpacked itself does so again: there may be no FUSE.
func TestRestartWithoutFUSE(t *testing.T) {
	for dir, want := range map[string]string{t.TempDir(): "1", "/proc": "", "": ""} {
		ran := filepath.Join(t.TempDir(), "ran")
		t.Setenv("RAN", ran)
		t.Setenv("APPDIR", dir)
		app, next := filepath.Join(t.TempDir(), "app"), []byte("#!/bin/sh\necho \"extract=$APPIMAGE_EXTRACT_AND_RUN\" >>\"$RAN\"\n")
		file := filepath.Join(t.TempDir(), "download")
		if err := errors.Join(os.WriteFile(app, []byte("old"), 0o755), os.WriteFile(file, next, 0o600)); err != nil {
			t.Fatal(err)
		}
		pid := ownPID
		ownPID = func() int { return 1 << 30 } // ended already
		t.Cleanup(func() { ownPID = pid })
		cl := &Client{Target: Target{Method: AppImage, Path: app}, Dir: t.TempDir(), Log: t.Logf, sum: sumOfBytes(next)}
		if err := cl.Restart(file); err != nil {
			t.Fatal(err)
		}
		if got := waitFor(t, ran, 1); got[0] != "extract="+want {
			t.Errorf("APPDIR %q: %q", dir, got)
		}
	}
}

// waitFor returns the lines of the file once it has n, and a moment later.
func waitFor(t *testing.T, path string, n int) []string {
	t.Helper()
	for range 100 {
		if b, _ := os.ReadFile(path); bytes.Count(b, []byte("\n")) >= n {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond)
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

func TestRestartFails(t *testing.T) {
	dir := t.TempDir()
	app, file := filepath.Join(dir, "app"), filepath.Join(dir, "download")
	if err := errors.Join(os.WriteFile(app, []byte("old"), 0o755), os.WriteFile(file, []byte("new"), 0o600)); err != nil {
		t.Fatal(err)
	}
	same := func(what string) {
		t.Helper()
		if got, _ := os.ReadFile(app); string(got) != "old" {
			t.Errorf("%s: the program is now %q", what, got)
		}
		if rest, _ := filepath.Glob(filepath.Join(dir, ".*")); len(rest) != 0 {
			t.Errorf("%s: left behind %v", what, rest)
		}
	}
	if err := (&Client{Dir: dir}).Restart(file); err == nil {
		t.Error("replaced a package")
	}
	c := &Client{Target: Target{Method: AppImage, Path: app}, Dir: dir, Log: t.Logf, sum: sumOfBytes([]byte("something else"))}
	if err := c.Restart(file); !errors.Is(err, ErrChecksum) {
		t.Errorf("the download changed: %v", err)
	}
	same("the download changed")
	c.sum = sumOfBytes([]byte("new"))
	if err := c.Restart(filepath.Join(dir, "gone")); err == nil {
		t.Error("no download: no error")
	}
	same("no download")

	shell := hostShell
	hostShell = filepath.Join(dir, "no-shell")
	if err := c.Restart(file); err == nil {
		t.Error("no shell: no error")
	}
	hostShell = shell
	same("no shell")

	c.Target.Path = filepath.Join(dir, "gone")
	if err := c.Restart(file); err == nil {
		t.Error("program gone: no error")
	}
	same("program gone")

	if err := os.Mkdir(previousPath(app), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(previousPath(app), "x"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	c.Target.Path = app
	if err := c.Restart(file); err == nil {
		t.Error("the old version cannot be kept: no error")
	}
	if got, _ := os.ReadFile(app); string(got) != "old" {
		t.Errorf("replaced without a way back: %q", got)
	}
}

func TestExchangeWithoutHardLinks(t *testing.T) {
	dir := t.TempDir()
	app, file, old := filepath.Join(dir, "app"), filepath.Join(dir, "download"), filepath.Join(dir, "old")
	if err := errors.Join(os.WriteFile(app, []byte("old"), 0o755), os.WriteFile(file, []byte("new"), 0o600), os.WriteFile(old, []byte("older"), 0o600)); err != nil {
		t.Fatal(err)
	}
	prev := hardLink
	t.Cleanup(func() { hardLink = prev })
	hardLink = func(string, string) error { return os.ErrPermission }
	if err := exchange(file, sumOfBytes([]byte("new")), app, old); err != nil {
		t.Fatal(err)
	}
	a, _ := os.ReadFile(app)
	b, _ := os.ReadFile(old)
	fi, err := os.Stat(old)
	if string(a) != "new" || string(b) != "old" || err != nil || fi.Mode().Perm() != 0o755 {
		t.Errorf("app %q, kept %q, %v %v", a, b, fi, err)
	}
}

func TestStarted(t *testing.T) {
	dir := t.TempDir()
	app := filepath.Join(dir, "W4L.AppImage")
	c := &Client{Target: Target{Method: AppImage, Path: app}, Dir: filepath.Join(dir, "updates"), Log: t.Logf}
	if err := os.Mkdir(c.Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	exists := func(path string) bool { _, err := os.Stat(path); return err == nil }
	prepare := func() {
		for _, p := range []string{previousPath(app), filepath.Join(c.Dir, "download")} {
			if err := os.WriteFile(p, nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}

	half, other := filepath.Join(dir, copyPrefix+"123"), filepath.Join(dir, ".another-file")
	if err := errors.Join(os.WriteFile(half, nil, 0o600), os.WriteFile(other, nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	if CanGoBack() || WentBack() {
		t.Error("an ordinary start")
	}
	prepare()
	mark := filepath.Join(c.Dir, startedPrefix+strconv.Itoa(1))
	t.Setenv(envUpdated, mark)
	t.Setenv(envRestored, "")
	if !CanGoBack() || WentBack() {
		t.Error("first start of a new version: no way back")
	}
	if c.Started() || !exists(mark) || exists(previousPath(app)) || exists(filepath.Join(c.Dir, "download")) {
		t.Error("first start of a new version: no mark, or something is left")
	}
	if exists(half) || !exists(other) {
		t.Error("half a copy stays, or a file of somebody else is gone")
	}
	if os.Getenv(envUpdated) != "" || CanGoBack() {
		t.Error("programs we start inherit the mark")
	}
	prepare()
	if c.Started() || exists(mark) || exists(previousPath(app)) || !exists(filepath.Join(c.Dir, "download")) {
		t.Error("ordinary start: an old mark stays, or the download is gone")
	}
	t.Setenv(envRestored, "1")
	if !WentBack() || !c.Started() || os.Getenv(envRestored) != "" || c.Started() {
		t.Error("the returned version is not told, or twice")
	}
	if exists(filepath.Join(c.Dir, "download")) {
		t.Error("the version that did not start is kept")
	}
	t.Setenv(envUpdated, "-")
	if CanGoBack() || c.Started() || exists("-") {
		t.Error("a file for a start without a mark")
	}
	t.Setenv(envUpdated, filepath.Join(dir, "no", "folder"))
	if c.Started() {
		t.Error("restored")
	}
}
