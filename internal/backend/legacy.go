package backend

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Data of the Wails app that the rewrite discards once (the account it
// belonged to no longer exists; user approved). Everything else in the
// config and cache directories is left alone: app_settings.json,
// settings.json, custom.css, session.db, data.db and the new cache layout
// (assets/, images/, media/, thumbs/, avatars/).
var (
	// legacyConfigDBs are SQLite databases in the config dir; their
	// -wal/-shm/-journal sidecars go with them.
	legacyConfigDBs = []string{"messages.db", "session.wa", "app.db"}
	// legacyCacheDBs is the old image index in the cache dir (plus sidecars).
	legacyCacheDBs = []string{"idxdb"}
	// legacyCacheDirs are WebKit caches of the old webview.
	legacyCacheDirs = []string{"WebKitCache", "CacheStorage"}
)

// imagesDirName is the image cache directory, shared by the old app and
// internal/store (same <sha256><ext> file names). Only files the new
// image_index does not reference are legacy.
const imagesDirName = "images"

// ErrSymlinkRefused is joined into RemoveLegacyData's error for every
// legacy-named entry that is a symlink: it is neither followed nor removed.
// It recurs on every start while the symlink exists, so callers should log
// it at info level, not as a warning.
var ErrSymlinkRefused = errors.New("backend: legacy path is a symlink; left alone")

// isLegacyName reports whether name is one of bases or a SQLite sidecar of
// one ("<base>-wal", "<base>-shm", "<base>-journal").
func isLegacyName(name string, bases []string) bool {
	for _, b := range bases {
		if name == b || name == b+"-wal" || name == b+"-shm" || name == b+"-journal" {
			return true
		}
	}
	return false
}

// legacyRemover collects removed paths and errors of one RemoveLegacyData run.
type legacyRemover struct {
	removed []string
	errs    []error
}

// remove deletes path: regular files always, directories only when dir is
// set (recursively; os.RemoveAll never follows symlinks inside). A symlink
// is refused; anything else (a FIFO, a directory where a file was expected)
// is left alone.
func (r *legacyRemover) remove(path string, dir bool) {
	fi, err := os.Lstat(path)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			r.errs = append(r.errs, err)
		}
		return
	}
	switch {
	case fi.Mode()&fs.ModeSymlink != 0:
		r.errs = append(r.errs, fmt.Errorf("%w: %s", ErrSymlinkRefused, path))
		return
	case fi.Mode().IsRegular():
		err = os.Remove(path)
	case fi.IsDir() && dir:
		err = os.RemoveAll(path)
	default:
		return
	}
	if err != nil {
		r.errs = append(r.errs, err)
		return
	}
	r.removed = append(r.removed, path)
}

// matching lists the entries of dir whose names satisfy keep. A missing
// directory has no entries.
func (r *legacyRemover) matching(dir string, keep func(string) bool) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			r.errs = append(r.errs, err)
		}
		return nil
	}
	var out []string
	for _, e := range entries {
		if keep(e.Name()) {
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	return out
}

// notSymlinks drops (and refuses) the symlinks among paths.
func (r *legacyRemover) notSymlinks(paths []string) []string {
	out := paths[:0]
	for _, p := range paths {
		if fi, err := os.Lstat(p); err == nil && fi.Mode()&fs.ModeSymlink != 0 {
			r.errs = append(r.errs, fmt.Errorf("%w: %s", ErrSymlinkRefused, p))
			continue
		}
		out = append(out, p)
	}
	return out
}

// RemoveLegacyData deletes the Wails app's data once: messages.db, session.wa
// and app.db (with their SQLite sidecars) in configDir; the old image index
// (idxdb), the WebKit caches and the cached images that data.db's
// image_index does not reference in cacheDir. It returns the removed paths
// (sorted). Symlinks are never followed or removed (ErrSymlinkRefused).
//
// It is idempotent: once no legacy database is left (symlinks do not count)
// it does nothing, so the
// images of the new cache are never touched on later runs. The image index
// is read before anything is deleted and the config databases go last, so
// an interrupted run resumes on the next start. configDir and cacheDir
// themselves may be symlinks (a user-chosen location). Call it before
// New opens data.db.
// Performs disk I/O; never call it on the GTK main thread.
func RemoveLegacyData(configDir, cacheDir string) ([]string, error) {
	if configDir == "" || cacheDir == "" {
		return nil, errors.New("backend: RemoveLegacyData needs the config and cache dirs")
	}
	r := &legacyRemover{}
	configDBs := r.notSymlinks(r.matching(configDir, func(n string) bool { return isLegacyName(n, legacyConfigDBs) }))
	cacheDBs := r.notSymlinks(r.matching(cacheDir, func(n string) bool { return isLegacyName(n, legacyCacheDBs) }))
	if len(configDBs) == 0 && len(cacheDBs) == 0 {
		return nil, errors.Join(r.errs...)
	}

	refs, err := referencedImages(filepath.Join(configDir, dataDBName))
	if err != nil {
		// Without the index the new cache cannot be told apart: keep images.
		r.errs = append(r.errs, fmt.Errorf("backend: read image index (cached images kept): %w", err))
	} else {
		r.removeUnreferencedImages(filepath.Join(cacheDir, imagesDirName), refs)
	}
	for _, name := range legacyCacheDirs {
		r.remove(filepath.Join(cacheDir, name), true)
	}
	for _, p := range cacheDBs {
		r.remove(p, false)
	}
	for _, p := range configDBs {
		r.remove(p, false)
	}
	sort.Strings(r.removed)
	return r.removed, errors.Join(r.errs...)
}

// removeUnreferencedImages deletes regular files in dir whose name (without
// extension) is not a sha256 in refs. The directory itself stays; a
// symlinked images dir is refused.
func (r *legacyRemover) removeUnreferencedImages(dir string, refs map[string]bool) {
	fi, err := os.Lstat(dir)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			r.errs = append(r.errs, err)
		}
		return
	}
	if fi.Mode()&fs.ModeSymlink != 0 {
		r.errs = append(r.errs, fmt.Errorf("%w: %s", ErrSymlinkRefused, dir))
		return
	}
	if !fi.IsDir() {
		return
	}
	files := r.matching(dir, func(n string) bool {
		return !refs[strings.TrimSuffix(n, filepath.Ext(n))]
	})
	for _, p := range files {
		r.remove(p, false)
	}
}

// referencedImages returns the sha256 values in data.db's image_index; a
// missing data.db references nothing.
func referencedImages(dataDB string) (map[string]bool, error) {
	refs := map[string]bool{}
	if _, err := os.Lstat(dataDB); errors.Is(err, fs.ErrNotExist) {
		return refs, nil
	}
	db, err := sql.Open("sqlite3", "file:"+url.PathEscape(dataDB)+"?mode=ro")
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.Query(`SELECT sha256 FROM image_index`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var sha string
		if err := rows.Scan(&sha); err != nil {
			return nil, err
		}
		refs[sha] = true
	}
	return refs, rows.Err()
}
