package store

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"time"
)

// SaveAvatar caches a profile picture for jid under the cache directory's
// avatars/ folder (content-addressed) and records it in the avatars table,
// replacing the previous picture, whose file is removed once no JID uses
// it. It returns the file path. Avatars are never evicted with images.
func (s *Store) SaveAvatar(jid string, data []byte, mime string) (string, error) {
	if jid == "" {
		return "", errors.New("store: empty avatar JID")
	}
	if len(data) == 0 {
		return "", errors.New("store: empty avatar data")
	}
	dir, err := s.cacheSubdir("avatars")
	if err != nil {
		return "", err
	}
	s.fileMu.Lock()
	defer s.fileMu.Unlock()
	_, name, err := writeContent(dir, data, mime)
	if err != nil {
		return "", err
	}
	var unused string
	if err := s.write(func(tx *sql.Tx) error {
		old, err := avatarPath(tx, jid)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO avatars (jid, path, updated_at) VALUES (?, ?, ?)
			ON CONFLICT (jid) DO UPDATE SET path = excluded.path, updated_at = excluded.updated_at`,
			jid, name, s.now().Unix()); err != nil {
			return err
		}
		if old != "" && old != name {
			unused, err = unreferenced(tx, old)
		}
		return err
	}); err != nil {
		return "", err
	}
	removeFile(dir, unused)
	return filepath.Join(dir, name), nil
}

// Avatar returns the cached picture path of jid and when it was saved, or
// ErrNotFound when none is cached or its file is gone.
func (s *Store) Avatar(jid string) (string, time.Time, error) {
	dir, err := s.cacheSubdir("avatars")
	if err != nil {
		return "", time.Time{}, err
	}
	var name string
	var at int64
	err = s.db.QueryRow(`SELECT path, updated_at FROM avatars WHERE jid = ?`, jid).Scan(&name, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return "", time.Time{}, ErrNotFound
	}
	if err != nil {
		return "", time.Time{}, err
	}
	if err := safeName(name); err != nil {
		return "", time.Time{}, err
	}
	path := filepath.Join(dir, name)
	if _, err := os.Stat(path); err != nil {
		return "", time.Time{}, ErrNotFound
	}
	return path, time.Unix(at, 0), nil
}

// DeleteAvatar forgets jid's picture (no-op when none) and removes its file
// once no JID uses it.
func (s *Store) DeleteAvatar(jid string) error {
	if jid == "" {
		return errors.New("store: empty avatar JID")
	}
	dir, err := s.cacheSubdir("avatars")
	if err != nil {
		return err
	}
	s.fileMu.Lock()
	defer s.fileMu.Unlock()
	var unused string
	if err := s.write(func(tx *sql.Tx) error {
		old, err := avatarPath(tx, jid)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM avatars WHERE jid = ?`, jid); err != nil {
			return err
		}
		if old != "" {
			unused, err = unreferenced(tx, old)
		}
		return err
	}); err != nil {
		return err
	}
	removeFile(dir, unused)
	return nil
}

// avatarPath returns the stored file name of jid's avatar ("" when none).
func avatarPath(tx *sql.Tx, jid string) (string, error) {
	var name string
	err := tx.QueryRow(`SELECT path FROM avatars WHERE jid = ?`, jid).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return name, err
}

// unreferenced returns name if no avatar row uses it any more, else "".
func unreferenced(tx *sql.Tx, name string) (string, error) {
	var n int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM avatars WHERE path = ?`, name).Scan(&n); err != nil {
		return "", err
	}
	if n > 0 {
		return "", nil
	}
	return name, nil
}

// removeFile deletes dir/name best-effort (a leftover file is harmless).
// Names that are not a plain base name (corrupt rows) are never removed.
func removeFile(dir, name string) {
	if safeName(name) == nil {
		_ = os.Remove(filepath.Join(dir, name))
	}
}
