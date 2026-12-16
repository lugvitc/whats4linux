package backend

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/fileopen"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/settings"
)

// desktopID is the application ID (== gtkui.AppID and the packaged
// net.lugvitc.whats4linux.desktop).
const desktopID = "net.lugvitc.whats4linux"

// autostartMarker marks the autostart entry as ours: only a file carrying
// it is reported enabled or removed.
const autostartMarker = "X-Whats4Linux-Autostart=true"

// autostartMaxRead bounds how much of an existing entry Enabled reads.
const autostartMaxRead = 64 << 10

// autostart manages the XDG autostart entry
// ($XDG_CONFIG_HOME/autostart/net.lugvitc.whats4linux.desktop).
type autostart struct {
	dir    string                 // $XDG_CONFIG_HOME/autostart (absolute) or ~/.config/autostart; "" = no home
	exe    func() (string, error) // os.Executable
	getenv func(string) string
}

// newAutostart resolves the autostart directory: an absolute
// $XDG_CONFIG_HOME (a relative one is invalid per the XDG spec), else
// $HOME/.config.
func newAutostart(getenv func(string) string, exe func() (string, error)) autostart {
	if runtime.GOOS != "linux" {
		return autostart{}
	}
	base := getenv("XDG_CONFIG_HOME")
	if !filepath.IsAbs(base) {
		base = ""
		if home := getenv("HOME"); filepath.IsAbs(home) {
			base = filepath.Join(home, ".config")
		}
	}
	a := autostart{exe: exe, getenv: getenv}
	if base != "" {
		a.dir = filepath.Join(base, "autostart")
	}
	return a
}

// Path is the entry's file ("" without a home directory).
func (a autostart) Path() string {
	if a.dir == "" {
		return ""
	}
	return filepath.Join(a.dir, desktopID+".desktop")
}

// errAutostartForeign is returned by Set when a file of our entry's name
// exists that we did not write (no marker line): it is neither replaced
// nor removed. It wraps model.ErrNotAllowed.
var errAutostartForeign = fmt.Errorf("an entry Whats4Linux did not create: %w", model.ErrNotAllowed)

// autostartEntry is what lies at the entry's path.
type autostartEntry int

const (
	entryAbsent  autostartEntry = iota // nothing
	entryOurs                          // a regular file with our marker line
	entryForeign                       // anything else that is not a symlink
	entrySymlink                       // a symlink (dangling or not)
)

// entry classifies the file at Path. An error means it could not be told
// (unreadable, unsearchable directory): callers then touch nothing.
func (a autostart) entry() (autostartEntry, error) {
	p := a.Path()
	fi, err := os.Lstat(p)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return entryAbsent, nil
	case err != nil:
		return entryAbsent, fmt.Errorf("autostart: %w", err)
	case fi.Mode()&fs.ModeSymlink != 0:
		return entrySymlink, nil
	case !fi.Mode().IsRegular():
		return entryForeign, nil
	}
	f, err := fileopen.NoFollow(p)
	if err != nil {
		return entryAbsent, fmt.Errorf("autostart: %w", err)
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		return entryForeign, nil // swapped since the Lstat
	}
	raw, err := io.ReadAll(io.LimitReader(f, autostartMaxRead))
	if err != nil {
		return entryAbsent, fmt.Errorf("autostart: %w", err)
	}
	if autostartOurs(string(raw)) {
		return entryOurs, nil
	}
	return entryForeign, nil
}

// Enabled reports whether our entry exists: a regular file (not a
// symlink) carrying the X-Whats4Linux-Autostart=true line.
func (a autostart) Enabled() bool {
	if a.Path() == "" {
		return false
	}
	e, err := a.entry()
	return err == nil && e == entryOurs
}

// entryWritable reports whether Set may replace or remove the entry: nil
// when it is absent or ours; settings.ErrSymlink for a symlink;
// errAutostartForeign for anything else of that name; the error when it
// cannot be told.
func (a autostart) entryWritable() (autostartEntry, error) {
	e, err := a.entry()
	switch {
	case err != nil:
		return e, err
	case e == entrySymlink:
		return e, fmt.Errorf("autostart: %w: %s", settings.ErrSymlink, a.Path())
	case e == entryForeign:
		return e, fmt.Errorf("autostart: %s left untouched, it is %w", a.Path(), errAutostartForeign)
	}
	return e, nil
}

// autostartOurs reports whether an entry's text carries our marker line.
func autostartOurs(text string) bool {
	for line := range strings.Lines(text) {
		if strings.TrimSpace(line) == autostartMarker {
			return true
		}
	}
	return false
}

// Set writes (on) or removes (off) the entry. On: the directory is
// created 0755, the entry written to a temp file and renamed into place
// 0644; a symlinked directory is refused (settings.ErrSymlink), and a
// binary that cannot be started at login is model.ErrUnsupported. Only an
// entry we wrote (marker line) is ever replaced or removed: a symlink of
// that name is settings.ErrSymlink and any other file or directory
// errAutostartForeign (model.ErrNotAllowed), both for on and off, and it
// stays untouched. Both are idempotent.
//
// The check and the rename are not atomic: a foreign file created in
// between is replaced (only a process of the same user can do that).
func (a autostart) Set(on bool) error {
	p := a.Path()
	if p == "" {
		return errors.New("autostart: no home directory")
	}
	if !on {
		e, err := a.entryWritable()
		if err != nil || e == entryAbsent {
			return err
		}
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("autostart: %w", err)
		}
		return nil
	}
	exec, err := autostartExec(a.getenv, a.exe, autostartExists)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(a.dir, 0o755); err != nil {
		return fmt.Errorf("autostart: %w", err)
	}
	if fi, err := os.Lstat(a.dir); err != nil {
		return fmt.Errorf("autostart: %w", err)
	} else if fi.Mode()&fs.ModeSymlink != 0 {
		return fmt.Errorf("autostart: %w: %s", settings.ErrSymlink, a.dir)
	}
	if _, err := a.entryWritable(); err != nil {
		return err
	}
	return autostartWrite(a.dir, p, desktopEntry(exec))
}

// autostartWrite replaces p atomically with text (0644).
var autostartWrite = func(dir, p, text string) error {
	tmp, err := os.CreateTemp(dir, ".whats4linux-autostart-*.tmp")
	if err != nil {
		return fmt.Errorf("autostart: %w", err)
	}
	name := tmp.Name()
	_, werr := tmp.WriteString(text)
	serr := tmp.Sync()
	cerr := tmp.Close()
	err = errors.Join(werr, serr, cerr)
	if err == nil {
		err = os.Chmod(name, 0o644)
	}
	if err == nil {
		err = os.Rename(name, p)
	}
	if err != nil {
		_ = os.Remove(name)
		return fmt.Errorf("autostart: %w", err)
	}
	return nil
}

// autostartExists reports whether p exists (any file type).
func autostartExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// autostartExec is the Exec value that starts this app at login:
// $APPIMAGE (absolute, exists) wins; inside Flatpak (/.flatpak-info or
// FLATPAK_ID) → "flatpak run net.lugvitc.whats4linux"; else the resolved
// os.Executable(). A binary under the temp dir ($TMPDIR, else /tmp) or in
// `go run`'s work directory (…/go-build<digits>/…/exe/<name>, wherever
// GOTMPDIR puts it) would be gone after a reboot: model.ErrUnsupported.
func autostartExec(getenv func(string) string, exe func() (string, error), exists func(string) bool) (string, error) {
	if ai := getenv("APPIMAGE"); ai != "" && filepath.IsAbs(ai) && utf8.ValidString(ai) && exists(ai) {
		return quoteExecArg(filepath.Clean(ai)), nil
	}
	if exists("/.flatpak-info") || getenv("FLATPAK_ID") != "" {
		return "flatpak run " + desktopID, nil
	}
	p, err := exe()
	if err != nil {
		return "", fmt.Errorf("autostart: locate the program: %w", err)
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		p = r
	}
	if !filepath.IsAbs(p) {
		return "", fmt.Errorf("autostart: program path %q is not absolute: %w", p, model.ErrUnsupported)
	}
	if !utf8.ValidString(p) {
		return "", fmt.Errorf("autostart: program path %q is not valid UTF-8: %w", p, model.ErrUnsupported)
	}
	if autostartTemporary(p, getenv) {
		return "", fmt.Errorf("autostart: %s is a temporary build (go run?); start a built or installed copy: %w", p, model.ErrUnsupported)
	}
	return quoteExecArg(p), nil
}

// autostartTemporary reports whether p lies in the temp dir or is a
// `go run` binary.
func autostartTemporary(p string, getenv func(string) string) bool {
	if autostartGoRun(p) {
		return true
	}
	tmp := getenv("TMPDIR")
	if !filepath.IsAbs(tmp) {
		tmp = "/tmp"
	}
	tmps := []string{filepath.Clean(tmp)}
	if r, err := filepath.EvalSymlinks(tmp); err == nil {
		tmps = append(tmps, r)
	}
	for _, t := range tmps {
		if rel, err := filepath.Rel(t, p); err == nil && rel != ".." && !strings.HasPrefix(rel, "../") {
			return true
		}
	}
	return false
}

// autostartGoRun reports whether p has the layout `go run` builds into:
// a "go-build<digits>" work directory (under GOTMPDIR or the temp dir),
// then the binary as <…>/exe/<name>. A directory merely named
// "go-build…" (go-build-tools, go-builder, the build cache "go-build")
// does not count.
func autostartGoRun(p string) bool {
	els := strings.Split(filepath.ToSlash(p), "/")
	n := len(els)
	if n < 3 || els[n-2] != "exe" || els[n-1] == "" {
		return false
	}
	for _, el := range els[:n-2] {
		if digits, ok := strings.CutPrefix(el, "go-build"); ok && digits != "" && strings.Trim(digits, "0123456789") == "" {
			return true
		}
	}
	return false
}

// execReserved are the characters that force quoting in an Exec argument
// (Desktop Entry spec, "The Exec key").
const execReserved = " \t\n\"'\\><~|&;$*?#()`"

// quoteExecArg encodes one Exec argument: quoted when it has reserved
// characters (inside quotes " ` $ \ are backslash-escaped), then every %
// doubled (field codes), then string-escaped for the key file (\ → \\,
// newline/tab/CR → \n \t \r).
func quoteExecArg(s string) string {
	if s == "" {
		s = `""`
	} else if strings.ContainsAny(s, execReserved) {
		var q strings.Builder
		q.WriteByte('"')
		for i := 0; i < len(s); i++ { // bytes: the escaped characters are ASCII
			if strings.IndexByte("\"`$\\", s[i]) >= 0 {
				q.WriteByte('\\')
			}
			q.WriteByte(s[i])
		}
		q.WriteByte('"')
		s = q.String()
	}
	s = strings.ReplaceAll(s, "%", "%%")
	return strings.NewReplacer(`\`, `\\`, "\n", `\n`, "\t", `\t`, "\r", `\r`).Replace(s)
}

// desktopEntry is our autostart entry for exec.
func desktopEntry(exec string) string {
	return "[Desktop Entry]\n" +
		"Type=Application\n" +
		"Name=Whats4Linux\n" +
		"Exec=" + exec + "\n" +
		"Icon=" + desktopID + "\n" +
		"Terminal=false\n" +
		"X-GNOME-Autostart-enabled=true\n" +
		autostartMarker + "\n"
}
