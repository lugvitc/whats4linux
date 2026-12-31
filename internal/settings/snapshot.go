package settings

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"

	"github.com/lugvitc/whats4linux/internal/fileopen"
	"github.com/lugvitc/whats4linux/internal/misc"
)

// showPreviewsKey is the app_settings.json key of the notification
// preview switch (React's "showPreviews").
const showPreviewsKey = "showPreviews"

// customCSSFile is the custom stylesheet in the config dir.
const customCSSFile = "custom.css"

// MaxCustomCSSFile bounds what ReadCustomCSS and WriteCustomCSS accept
// (the UI's own limit, model.MaxCustomCSS, is enforced by the backend).
const MaxCustomCSSFile = 4 << 20 // bytes

// ErrSymlink is returned when custom.css (or its target path) is a
// symbolic link: the stylesheet is never read or written through one.
var ErrSymlink = errors.New("settings: refusing to follow a symlink")

// ErrTooLarge is returned when a settings or custom.css file exceeds the
// limit for its kind (MaxCustomCSSFile for custom.css, maxAppSettingsFile
// and maxSettingsFile for the JSON configs).
var ErrTooLarge = errors.New("settings: file too large")

// showPreviews caches the preview switch for the notify path (atomic, like
// notificationsEnabled).
var showPreviews atomic.Bool

// cssMu serialises custom.css reads and writes.
var cssMu sync.Mutex

// File operations of WriteCustomCSS (tests substitute failures).
var (
	cssChmod  = os.Chmod
	cssRename = os.Rename
)

func init() { showPreviews.Store(true) }

// refreshCaches re-derives every cached switch from data. The caller holds
// settingsInstance.mu (or owns data exclusively).
func refreshCaches(data map[string]any) {
	notificationsEnabled.Store(notificationsEnabledFrom(data))
	showPreviews.Store(showPreviewsFrom(data))
}

// showPreviewsFrom extracts the preview switch, defaulting to true when
// unset or of an unexpected type.
func showPreviewsFrom(data map[string]any) bool {
	if b, ok := data[showPreviewsKey].(bool); ok {
		return b
	}
	return true
}

// Snapshot returns a locked shallow copy of the app_settings.json data:
// never the live map, never nil. Nested values (maps, slices) are shared
// with the store and must be treated as read-only.
func Snapshot() map[string]any {
	settingsInstance.mu.Lock()
	defer settingsInstance.mu.Unlock()
	cp := make(map[string]any, len(settingsInstance.data))
	maps.Copy(cp, settingsInstance.data)
	return cp
}

// Update edits the settings copy-on-write under the store lock: f gets a
// private copy, which is persisted atomically and only then installed. On
// a write error (or a nil f) nothing changes in memory or on disk. The
// notifications_enabled switch is kept unless f sets it.
func Update(f func(m map[string]any)) error {
	if f == nil {
		return errors.New("settings: nil update")
	}
	settingsInstance.mu.Lock()
	defer settingsInstance.mu.Unlock()
	cur := settingsInstance.data
	cp := make(map[string]any, len(cur)+1)
	maps.Copy(cp, cur)
	f(cp)
	if _, ok := cp[notificationsKey]; !ok {
		if v, had := cur[notificationsKey]; had {
			cp[notificationsKey] = v
		}
	}
	if err := settingsInstance.writeLocked(cp); err != nil {
		return err
	}
	settingsInstance.data = cp
	refreshCaches(cp)
	return nil
}

// ShowPreviews reports whether notifications may show the message text.
// Safe for concurrent use; true until a loaded or saved "showPreviews"
// says otherwise.
func ShowPreviews() bool { return showPreviews.Load() }

// customCSSPath is custom.css in the config dir.
func customCSSPath() (string, error) {
	if misc.ConfigDir == "" {
		return "", errors.New("settings: no config directory")
	}
	return filepath.Join(misc.ConfigDir, customCSSFile), nil
}

// readRegularFileNoFollow reads path without following a final symlink,
// refusing non-regular files and files larger than maxBytes. Missing files
// return fs.ErrNotExist; symlinks return ErrSymlink; oversized files return
// ErrTooLarge.
func readRegularFileNoFollow(path string, maxBytes int64) ([]byte, error) {
	fi, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, err
	case err != nil:
		return nil, err
	case fi.Mode()&fs.ModeSymlink != 0:
		return nil, fmt.Errorf("%w: %s", ErrSymlink, path)
	case !fi.Mode().IsRegular():
		return nil, fmt.Errorf("settings: %s is not a regular file", path)
	case fi.Size() > maxBytes:
		return nil, fmt.Errorf("%w: %s", ErrTooLarge, path)
	}
	// O_NOFOLLOW refuses a symlink at open (no Lstat/Open race);
	// O_NONBLOCK keeps a FIFO planted there from blocking the open.
	f, err := fileopen.NoFollow(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, err
	case errors.Is(err, syscall.ELOOP):
		return nil, fmt.Errorf("%w: %s", ErrSymlink, path)
	case err != nil:
		return nil, err
	}
	defer f.Close()
	fi, err = f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("settings: %s is not a regular file", path)
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > maxBytes {
		return nil, fmt.Errorf("%w: %s", ErrTooLarge, path)
	}
	return raw, nil
}

// ReadCustomCSS returns the custom stylesheet: "" when there is none. A
// symlink is refused (ErrSymlink), as is anything but a regular file or a
// file over MaxCustomCSSFile (ErrTooLarge).
func ReadCustomCSS() (string, error) {
	path, err := customCSSPath()
	if err != nil {
		return "", err
	}
	cssMu.Lock()
	defer cssMu.Unlock()
	raw, err := readRegularFileNoFollow(path, MaxCustomCSSFile)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// WriteCustomCSS replaces custom.css atomically (temp file, fsync, 0600,
// rename). A symlinked or non-regular target is refused (ErrSymlink /
// error) and left alone; so is css over MaxCustomCSSFile (ErrTooLarge).
func WriteCustomCSS(css string) error {
	if len(css) > MaxCustomCSSFile {
		return ErrTooLarge
	}
	path, err := customCSSPath()
	if err != nil {
		return err
	}
	cssMu.Lock()
	defer cssMu.Unlock()
	dir := filepath.Dir(path)
	if err := misc.EnsurePrivateDir(dir); err != nil {
		return err
	}
	switch fi, err := os.Lstat(path); {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return err
	case fi.Mode()&fs.ModeSymlink != 0:
		return fmt.Errorf("%w: %s", ErrSymlink, path)
	case !fi.Mode().IsRegular():
		return fmt.Errorf("settings: %s is not a regular file", path)
	}
	tmp, err := os.CreateTemp(dir, ".custom-*.css.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, werr := tmp.WriteString(css)
	serr := tmp.Sync()
	cerr := tmp.Close()
	if err := errors.Join(werr, serr, cerr); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := cssChmod(name, misc.PrivateFileMode); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := cssRename(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}
	if d, err := os.Open(dir); err == nil { // persist the rename (best effort)
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}
