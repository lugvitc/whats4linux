package backend

import (
	"errors"
	"fmt"
	"net/url"
	"path/filepath"

	"github.com/lugvitc/whats4linux/internal/misc"
)

// Files inside Options.ConfigDir owned by the backend.
const (
	sessionDBName = "session.db" // whatsmeow sqlstore (library-managed)
	dataDBName    = "data.db"    // internal/store
)

// paths are the resolved on-disk locations of one backend instance.
type paths struct {
	config, cache string
	session, data string
	thumbs, media string // backend-owned cache subdirectories; store owns images/ and avatars/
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
		thumbs: filepath.Join(cache, thumbsDir), media: filepath.Join(cache, mediaDir),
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
