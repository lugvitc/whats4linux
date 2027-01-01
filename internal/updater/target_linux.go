package updater

import (
	"debug/elf"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// Detect returns the installation this process runs from.
func Detect() Target { return detect(os.Getenv, os.Executable) }

// detect trusts $APPIMAGE only if this process really runs from that file:
// every program started from a terminal inside another AppImage inherits that
// one's $APPIMAGE, and an update would overwrite it.
func detect(getenv func(string) string, executable func() (string, error)) Target {
	image, dir := getenv("APPIMAGE"), getenv("APPDIR")
	if !filepath.IsAbs(image) || !filepath.IsAbs(dir) {
		return Target{}
	}
	exe, err := executable()
	if err != nil || !inside(exe, dir) {
		return Target{}
	}
	// A link stays a link: the file it leads to is replaced.
	if image, err = filepath.EvalSymlinks(image); err != nil || !isOurAppImage(image) {
		return Target{}
	}
	if unix.Access(filepath.Dir(image), unix.W_OK) != nil {
		return Target{}
	}
	return Target{Method: AppImage, Path: image}
}

// inside reports whether path is below dir, also through symbolic links.
func inside(path, dir string) bool {
	if p, err := filepath.EvalSymlinks(path); err == nil {
		path = p
	}
	if d, err := filepath.EvalSymlinks(dir); err == nil {
		dir = d
	}
	rel, err := filepath.Rel(dir, path)
	return err == nil && filepath.IsLocal(rel) && rel != "."
}

// isOurAppImage looks at the update address scripts/build-appimage.sh writes
// into every AppImage.
func isOurAppImage(path string) bool {
	f, err := elf.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	s := f.Section(".upd_info")
	if s == nil || s.Size > 64<<10 {
		return false
	}
	info, err := s.Data()
	if err != nil {
		return false
	}
	address, _, _ := strings.Cut(string(info), "\x00")
	return strings.HasSuffix(address, "/"+appImageName+indexExt) || strings.HasSuffix(address, "|"+appImageName+indexExt)
}

// restartScript waits for this process to end and runs the new version. If
// that fails before it is up (Client.Started), the old version returns and
// starts. It runs in the host's shell: this program's own files are gone once
// the old AppImage is unmounted.
const restartScript = `pid=$1 app=$2 old=$3 up=$4
shift 4
n=0
while kill -0 "$pid" 2>/dev/null && [ "$n" -lt 600 ]; do
	n=$((n + 1))
	sleep 0.1
done
` + envUpdated + `="$up" "$app" "$@"
code=$?
if [ "$code" -eq 0 ] || [ -e "$up" ] || [ ! -e "$old" ]; then
	rm -f "$up"
	exit "$code"
fi
mv -f "$old" "$app"
` + envRestored + `=1 exec "$app" "$@"
`

// Restart exchanges the AppImage for file and arranges that it starts when
// this process ends. On an error the old one is back in place.
func (c *Client) Restart(file string) error {
	if c.Target.Method != AppImage {
		return errors.New("updater: this installation is not an AppImage")
	}
	app, old := c.Target.Path, previousPath(c.Target.Path)
	if err := exchange(file, app, old); err != nil {
		return fmt.Errorf("updater: %w", err)
	}
	up := filepath.Join(c.Dir, startedPrefix+strconv.Itoa(ownPID()))
	_ = os.Remove(up)
	args := append([]string{"-c", restartScript, "whats4linux-update", strconv.Itoa(ownPID()), app, old, up}, restartArgs()...)
	cmd := exec.Command(hostShell, args...)
	cmd.Env = withoutBundle(os.Environ(), os.Getenv("APPDIR"))
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		if back := os.Rename(old, app); back != nil {
			c.logf("updater: %v", back)
		}
		return fmt.Errorf("updater: %w", err)
	}
	return cmd.Process.Release()
}

// Seams for tests.
var (
	ownPID      = os.Getpid
	restartArgs = func() []string { return os.Args[1:] }
	hostShell   = "/bin/sh"
	hardLink    = os.Link
)

// exchange puts file in the place of app and keeps app as old. At every
// moment app is a complete program.
func exchange(file, app, old string) error {
	fi, err := os.Stat(app)
	if err != nil {
		return err
	}
	next, err := copyBeside(file, app, fi.Mode().Perm()|0o100)
	if err != nil {
		return err
	}
	defer os.Remove(next) // gone already after the rename
	if err := os.Remove(old); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := hardLink(app, old); err != nil {
		// A file system without hard links.
		kept, err := copyBeside(app, app, fi.Mode().Perm())
		if err != nil {
			return err
		}
		if err := os.Rename(kept, old); err != nil {
			os.Remove(kept)
			return err
		}
	}
	if err := os.Rename(next, app); err != nil {
		os.Remove(old)
		return err
	}
	return nil
}

// copyBeside copies src to a new hidden file in the folder of app.
func copyBeside(src, app string, mode os.FileMode) (_ string, err error) {
	in, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer in.Close()
	out, err := os.CreateTemp(filepath.Dir(app), ".whats4linux-update-*")
	if err != nil {
		return "", err
	}
	defer func() {
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			os.Remove(out.Name())
		}
	}()
	if _, err := io.Copy(out, in); err != nil {
		return "", err
	}
	if err := out.Chmod(mode); err != nil {
		return "", err
	}
	return out.Name(), out.Sync()
}

// withoutBundle removes what AppRun and the AppImage runtime added to env:
// those paths end with the old version's mount, and some of them (such as
// SSL_CERT_FILE) AppRun would keep.
func withoutBundle(env []string, dir string) []string {
	var out []string
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		switch k {
		case "APPIMAGE", "APPDIR", "ARGV0", "OWD", envUpdated, envRestored:
			continue
		}
		if dir != "" && strings.Contains(v, dir) {
			var keep []string
			for p := range strings.SplitSeq(v, ":") {
				if p != dir && !strings.HasPrefix(p, dir+"/") {
					keep = append(keep, p)
				}
			}
			if len(keep) == 0 {
				continue
			}
			kv = k + "=" + strings.Join(keep, ":")
		}
		out = append(out, kv)
	}
	return out
}
