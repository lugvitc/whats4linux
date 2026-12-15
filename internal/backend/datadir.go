package backend

import (
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/lugvitc/whats4linux/internal/misc"
)

// Files inside Options.ConfigDir owned by the backend.
const (
	sessionDBName = "session.db" // whatsmeow sqlstore (library-managed)
	dataDBName    = "data.db"    // internal/store
)

// paths are the resolved on-disk locations of one backend instance.
type paths struct {
	config, cache           string
	session, data           string
	thumbs, media, mentions string // backend-owned cache subdirectories; store owns images/ and avatars/
}

// resolvePaths validates opts and returns absolute paths for every file the
// backend uses. Nothing is created.
func resolvePaths(opts Options) (paths, error) {
	if opts.ConfigDir == "" || opts.CacheDir == "" {
		return paths{}, errors.New("backend: ConfigDir and CacheDir are required")
	}
	cfg, err := filepath.Abs(opts.ConfigDir)
	if err != nil {
		return paths{}, fmt.Errorf("backend: config dir: %w", err)
	}
	cache, err := filepath.Abs(opts.CacheDir)
	if err != nil {
		return paths{}, fmt.Errorf("backend: cache dir: %w", err)
	}
	return paths{
		config: cfg, cache: cache,
		session: filepath.Join(cfg, sessionDBName), data: filepath.Join(cfg, dataDBName),
		mentions: filepath.Join(cache, mentionCacheDir),
		thumbs:   filepath.Join(cache, thumbsDir), media: filepath.Join(cache, mediaDir),
	}, nil
}

// ensureDirs creates the config and cache directories (0700, tightened if
// broader) and the two databases (0600; their -wal/-shm files are tightened
// too, and SQLite creates new ones with the database's mode).
func (p paths) ensureDirs() error {
	for _, d := range []string{p.config, p.cache} {
		if err := misc.EnsurePrivateDir(d); err != nil {
			return fmt.Errorf("backend: create %s: %w", d, err)
		}
	}
	return p.securePrivateFiles()
}

// securePrivateFiles creates or tightens session.db and data.db with their
// SQLite companions to 0600.
func (p paths) securePrivateFiles() error {
	for _, f := range []string{p.session, p.data} {
		if err := misc.EnsurePrivateFile(f); err != nil {
			return fmt.Errorf("backend: secure %s: %w", f, err)
		}
	}
	return nil
}

// sessionDSN is the go-sqlite3 DSN of the whatsmeow session database. The
// path is escaped so spaces, '#', '?' and '%' in it survive.
func sessionDSN(path string) string {
	q := url.Values{}
	q.Set("_foreign_keys", "1")
	q.Set("_journal_mode", "WAL")
	q.Set("_busy_timeout", "5000")
	return "file:" + url.PathEscape(path) + "?" + q.Encode()
}

// accountCacheDirs are the cache subdirectories holding account data:
// store-owned images/ and avatars/, backend-owned thumbs/ and media/.
// Others in the cache directory (the UI's assets/, a fake backend's fake/)
// are app files and stay.
//
// Logout deletes only these: a new cache directory with account data MUST
// be added here, or it survives a logout into the next account.
// TestAccountCacheDirsCoverEveryWriter fails when one is missing.
var accountCacheDirs = []string{"images", "avatars", thumbsDir, mediaDir, mentionCacheDir}

// accountDBPrefixes match the databases and their SQLite companions
// (-wal, -shm, -journal) in the config directory.
var accountDBPrefixes = []string{sessionDBName, dataDBName}

// wipeAccountData deletes every file of the logged-in account: session.db*
// and data.db* in the config directory and the account cache
// subdirectories. Symlinks are removed, never followed; directories named
// like a database and every other file (settings, custom.css, the UI's
// assets) are left alone. The databases must be closed. Missing files are
// fine; the first failure is returned after trying the rest.
func (p paths) wipeAccountData() error {
	var errs []error
	entries, err := os.ReadDir(p.config)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		errs = append(errs, fmt.Errorf("backend: list %s: %w", p.config, err))
	}
	for _, e := range entries {
		if e.IsDir() || !hasAnyPrefix(e.Name(), accountDBPrefixes) {
			continue // ReadDir does not follow symlinks: a link to a dir is not IsDir
		}
		path := filepath.Join(p.config, e.Name())
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, fmt.Errorf("backend: remove %s: %w", path, err))
		}
	}
	for _, d := range accountCacheDirs {
		// RemoveAll unlinks a symlink itself and never descends through one.
		path := filepath.Join(p.cache, d)
		if err := os.RemoveAll(path); err != nil {
			errs = append(errs, fmt.Errorf("backend: remove %s: %w", path, err))
		}
	}
	return errors.Join(errs...)
}

func hasAnyPrefix(s string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}
