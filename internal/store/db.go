// Package store persists chats, messages and their auxiliary rows in data.db.
//
// Writes are serialised through a single writer goroutine, each in its own
// transaction; reads go directly to the connection pool (WAL mode lets them
// run concurrently with the writer).
package store

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"sync"
	"time"

	_ "github.com/mattn/go-sqlite3" // registers the "sqlite3" driver
)

var (
	// ErrNotFound reports a missing row (message, media, poll, call, ...).
	ErrNotFound = errors.New("store: not found")
	// ErrMessageNotFound reports a write to a message-scoped table for a
	// message that is not stored (the foreign key would reject it). It wraps
	// ErrNotFound; the backend may skip such events.
	ErrMessageNotFound = fmt.Errorf("%w: message", ErrNotFound)
	// ErrClosed reports a write attempted after Close.
	ErrClosed = errors.New("store: closed")
	// ErrNoCacheDir reports an image or avatar operation on a store opened
	// without WithCacheDir.
	ErrNoCacheDir = errors.New("store: no cache directory configured")
)

// DefaultImageCacheLimit is the image cache size cap used unless
// WithImageCacheLimit overrides it (same as the old image cache).
const DefaultImageCacheLimit int64 = 512 << 20

// Option configures Open.
type Option func(*Store) error

// WithCacheDir sets the cache directory holding the images/ and avatars/
// subdirectories (created on first use).
func WithCacheDir(dir string) Option {
	return func(s *Store) error {
		if dir == "" {
			return errors.New("store: empty cache directory")
		}
		s.cacheDir = dir
		return nil
	}
}

// WithImageCacheLimit sets the size cap SaveImage enforces periodically.
func WithImageCacheLimit(maxBytes int64) Option {
	return func(s *Store) error {
		if maxBytes < 0 {
			return fmt.Errorf("store: negative image cache limit %d", maxBytes)
		}
		s.imageLimit = maxBytes
		return nil
	}
}

type job struct {
	fn  func(*sql.Tx) error
	res chan error
}

// Store is the data.db handle. It is safe for concurrent use.
type Store struct {
	db          *sql.DB
	saveMessage *sql.Stmt
	advanceOne  *sql.Stmt
	jobs        chan job
	done        chan struct{}

	mu     sync.RWMutex // guards closed; held for reading while queueing a job
	closed bool

	now        func() time.Time // clock; replaced in tests
	cacheDir   string           // "" disables images and avatars
	imageLimit int64
	fileMu     sync.Mutex // serialises cache file writes, removals and eviction
	// chatsReadHook runs after reading chats and before reading their formatting (tests).
	chatsReadHook func()
	lastEvict     time.Time // guarded by fileMu
}

// Open opens (creating if needed) the database at path, applies the
// connection pragmas (WAL, foreign_keys=ON, busy_timeout=5000) and creates
// the schema, upgrading an older one with the ordered migrations.
func Open(path string, opts ...Option) (*Store, error) {
	if path == "" {
		return nil, errors.New("store: empty database path")
	}
	s := &Store{now: time.Now, imageLimit: DefaultImageCacheLimit}
	for _, o := range opts {
		if err := o(s); err != nil {
			return nil, err
		}
	}
	q := url.Values{}
	q.Set("_journal_mode", "WAL")
	q.Set("_foreign_keys", "1")
	q.Set("_busy_timeout", "5000")
	q.Set("_txlock", "immediate")
	q.Set("_secure_delete", "1")
	dsn := "file:" + url.PathEscape(path) + "?" + q.Encode()
	db, err := sql.Open("sqlite3", dsn)
	if err != nil {
		return nil, fmt.Errorf("store: open %s: %w", path, err)
	}
	if err := initSchema(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("store: init %s: %w", path, err)
	}
	// Reuse SQLite's compiled UPSERT and its sequence triggers across writes.
	s.saveMessage, err = db.Prepare(saveMessageSQL)
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("store: prepare message write: %w", err)
	}
	s.advanceOne, err = db.Prepare(advanceStatusSQL(1))
	if err != nil {
		_ = s.saveMessage.Close()
		_ = db.Close()
		return nil, fmt.Errorf("store: prepare status update: %w", err)
	}
	s.db, s.jobs, s.done = db, make(chan job), make(chan struct{})
	go s.runWriter()
	return s, nil
}

// initSchema creates or upgrades the schema in one (immediate, so write
// locked) transaction: the version is read inside it, so two processes
// opening the same file cannot both migrate.
func initSchema(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after Commit
	var v int
	if err := tx.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		return err
	}
	if v > schemaVersion {
		return fmt.Errorf("schema version %d is newer than supported %d", v, schemaVersion)
	}
	if _, err := tx.Exec(schemaSQL); err != nil {
		return err
	}
	if err := migrate(tx, max(v, 1), schemaVersion); err != nil {
		return err
	}
	if err := initCalendar(tx); err != nil {
		return fmt.Errorf("init calendar: %w", err)
	}
	if v != schemaVersion {
		if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, schemaVersion)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// errDowngrade reports a migration request from a newer to an older version.
var errDowngrade = errors.New("store: schema downgrade")

// migrate applies migrations to move the schema from version from (>= 1,
// the base schemaSQL) to version to, in order, inside tx.
func migrate(tx *sql.Tx, from, to int) error {
	if from > to {
		return fmt.Errorf("%w: %d -> %d", errDowngrade, from, to)
	}
	if from == 8 && to >= 9 {
		rows, err := tx.Query(`PRAGMA table_info(message_media)`)
		if err != nil {
			return err
		}
		album := false
		for rows.Next() {
			var cid, notNull, pk int
			var name, typ string
			var defaultValue sql.NullString
			if err := rows.Scan(&cid, &name, &typ, &notNull, &defaultValue, &pk); err != nil {
				rows.Close()
				return err
			}
			album = album || name == "album_id"
		}
		err = errors.Join(rows.Err(), rows.Close())
		if err != nil {
			return err
		}
		if !album {
			if _, err := tx.Exec(migrations[6]); err != nil {
				return fmt.Errorf("migrate to version 9: %w", err)
			}
		}
	}
	// Early poll builds also used version 12. Replay the idempotent
	// status migration for those databases before completing the polls.
	if from == 12 && to >= 13 {
		from = 11
	}
	for v := from; v < to; v++ {
		if v == 12 {
			for _, col := range []struct{ name, ddl string }{
				{"hide_voter_names", addPollHideNames},
				{"end_time", addPollEndTime},
			} {
				var n int
				if err := tx.QueryRow(`SELECT count(*) FROM pragma_table_info('polls') WHERE name = ?`, col.name).Scan(&n); err != nil {
					return fmt.Errorf("migrate to version 13: %w", err)
				}
				if n == 0 {
					if _, err := tx.Exec(col.ddl); err != nil {
						return fmt.Errorf("migrate to version 13: %w", err)
					}
				}
			}
			continue
		}
		if _, err := tx.Exec(migrations[v-1]); err != nil {
			return fmt.Errorf("migrate to version %d: %w", v+1, err)
		}
	}
	return nil
}

// Close stops the writer after it finishes queued writes and closes the
// database. Subsequent writes return ErrClosed. Close is idempotent.
func (s *Store) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	close(s.jobs)
	s.mu.Unlock()
	<-s.done
	return errors.Join(s.advanceOne.Close(), s.saveMessage.Close(), s.db.Close())
}

// checkpointWAL runs a best-effort TRUNCATE checkpoint so deleted or revoked
// content (which secure_delete zeroes in pages) does not linger in the -wal
// file after a bulk delete or revoke. It must not run inside a transaction.
// A busy database simply leaves the WAL in place until the next checkpoint;
// callers never fail because of this.
func (s *Store) checkpointWAL() {
	if s == nil || s.db == nil {
		return
	}
	s.mu.RLock()
	closed := s.closed
	s.mu.RUnlock()
	if closed {
		return
	}
	var busy, logFrames, checkpointed int
	_ = s.db.QueryRow(`PRAGMA wal_checkpoint(TRUNCATE)`).
		Scan(&busy, &logFrames, &checkpointed)
}

func (s *Store) runWriter() {
	defer close(s.done)
	for j := range s.jobs {
		j.res <- s.runTx(j.fn)
	}
}

func (s *Store) runTx(fn func(*sql.Tx) error) error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("store: begin: %w", err)
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: commit: %w", err)
	}
	return nil
}

// write runs fn in a transaction on the writer goroutine and waits for it.
func (s *Store) write(fn func(*sql.Tx) error) error {
	res := make(chan error, 1)
	s.mu.RLock()
	if s.closed {
		s.mu.RUnlock()
		return ErrClosed
	}
	s.jobs <- job{fn: fn, res: res}
	s.mu.RUnlock()
	return <-res
}
