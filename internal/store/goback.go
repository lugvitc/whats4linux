package store

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
)

// An older version of the app refuses a database that a newer one upgraded.
// KeepOlder and PutBack let the updater return to it (updater.CanGoBack).

// KeepOlder writes the database at path to kept if Open is about to upgrade
// it. Call it while nothing else uses the database.
func KeepOlder(path, kept string) error {
	v, err := versionOf(path)
	if err != nil || v == 0 || v >= schemaVersion {
		return err
	}
	return copyDatabase(path, kept)
}

// PutBack replaces the database at path by what KeepOlder wrote if a newer
// version upgraded it since, and reports whether it did. What only the newer
// version saw is lost then.
func PutBack(path, kept string) (bool, error) {
	v, err := versionOf(path)
	if err != nil || v <= schemaVersion {
		return false, err
	}
	if v, err = versionOf(kept); err != nil || v == 0 || v > schemaVersion {
		return false, err
	}
	next := path + ".restore"
	if err := copyDatabase(kept, next); err != nil {
		return false, err
	}
	// They belong to the database that goes.
	for _, ext := range []string{"-wal", "-shm"} {
		if err := os.Remove(path + ext); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return false, fmt.Errorf("store: %w", err)
		}
	}
	if err := os.Rename(next, path); err != nil {
		return false, fmt.Errorf("store: %w", err)
	}
	return true, nil
}

// versionOf returns the schema version of the database at path (0 = none).
func versionOf(path string) (v int, err error) {
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	err = with(path, func(db *sql.DB) error { return db.QueryRow(`PRAGMA user_version`).Scan(&v) })
	return v, err
}

// copyDatabase writes a complete copy without the log files beside it.
func copyDatabase(from, to string) error {
	// SQLite fills an empty file, which keeps our mode.
	f, err := os.OpenFile(to, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("store: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("store: %w", err)
	}
	err = with(from, func(db *sql.DB) error {
		_, err := db.Exec(`VACUUM INTO ?`, to)
		return err
	})
	if err != nil {
		os.Remove(to)
	}
	return err
}

func with(path string, f func(*sql.DB) error) error {
	db, err := sql.Open("sqlite3", "file:"+url.PathEscape(path)+"?_busy_timeout=5000")
	if err == nil {
		err = errors.Join(f(db), db.Close())
	}
	if err != nil {
		return fmt.Errorf("store: %w", err)
	}
	return nil
}
