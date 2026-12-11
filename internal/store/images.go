package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// evictInterval is the minimum time between the size checks SaveImage runs.
const evictInterval = 5 * time.Minute

// Image is an image_index row; Path is the absolute path of the cached file
// (content-addressed, shared by messages with identical bytes).
type Image struct {
	MessageID string
	SHA256    string // hex
	Mime      string
	Path      string
	Width     int
	Height    int
	CreatedAt time.Time
}

func mimeExt(mime string) string {
	switch mime {
	case "image/png":
		return ".png"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	default:
		return ".jpg"
	}
}

func (s *Store) cacheSubdir(name string) (string, error) {
	if s.cacheDir == "" {
		return "", ErrNoCacheDir
	}
	return filepath.Join(s.cacheDir, name), nil
}

// writeContent stores data as dir/<sha256><ext> (atomically, 0600) unless
// that file already exists, and returns the hex digest and the file name.
func writeContent(dir string, data []byte, mime string) (sum, name string, err error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", "", fmt.Errorf("store: cache dir: %w", err)
	}
	h := sha256.Sum256(data)
	sum = hex.EncodeToString(h[:])
	name = sum + mimeExt(mime)
	path := filepath.Join(dir, name)
	if _, err := os.Stat(path); err == nil {
		return sum, name, nil
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return "", "", fmt.Errorf("store: cache file: %w", err)
	}
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if err := errors.Join(werr, cerr); err != nil {
		_ = os.Remove(tmp.Name())
		return "", "", fmt.Errorf("store: cache file: %w", err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		_ = os.Remove(tmp.Name())
		return "", "", fmt.Errorf("store: cache file: %w", err)
	}
	return sum, name, nil
}

// SaveImage caches the image bytes of a message under the cache directory
// and indexes them by message ID (a re-save replaces the index row). It
// returns the file path. At most every five minutes it also evicts the
// oldest images beyond the size cap (failures there are only logged).
func (s *Store) SaveImage(messageID string, data []byte, mime string, width, height int) (string, error) {
	if messageID == "" {
		return "", errors.New("store: empty image message ID")
	}
	if len(data) == 0 {
		return "", errors.New("store: empty image data")
	}
	dir, err := s.cacheSubdir("images")
	if err != nil {
		return "", err
	}
	s.fileMu.Lock()
	defer s.fileMu.Unlock()
	sum, name, err := writeContent(dir, data, mime)
	if err != nil {
		return "", err
	}
	now := s.now()
	if err := s.write(func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO image_index (message_id, sha256, mime, width, height, created_at)
			VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT (message_id) DO UPDATE SET
			sha256 = excluded.sha256, mime = excluded.mime, width = excluded.width,
			height = excluded.height, created_at = excluded.created_at`,
			messageID, sum, mime, width, height, now.Unix())
		return err
	}); err != nil {
		return "", err
	}
	if now.Sub(s.lastEvict) >= evictInterval {
		s.lastEvict = now
		if err := s.evictLocked(dir, s.imageLimit, name); err != nil {
			log.Printf("store: image cache eviction: %v", err)
		}
	}
	return filepath.Join(dir, name), nil
}

func scanImage(r rowScanner, dir string) (Image, error) {
	var img Image
	var created int64
	err := r.Scan(&img.MessageID, &img.SHA256, &img.Mime, &img.Width, &img.Height, &created)
	if created != 0 {
		img.CreatedAt = time.Unix(created, 0)
	}
	if err != nil {
		return Image{}, err
	}
	if err := safeName(img.SHA256); err != nil {
		return Image{}, err
	}
	img.Path = filepath.Join(dir, img.SHA256+mimeExt(img.Mime))
	return img, nil
}

const imageCols = `message_id, sha256, COALESCE(mime, ''), COALESCE(width, 0),
	COALESCE(height, 0), COALESCE(created_at, 0)`

// Image returns the cached image of a message, or ErrNotFound when it is not
// indexed or its file is gone.
func (s *Store) Image(messageID string) (Image, error) {
	dir, err := s.cacheSubdir("images")
	if err != nil {
		return Image{}, err
	}
	img, err := scanImage(s.db.QueryRow(`SELECT `+imageCols+` FROM image_index WHERE message_id = ?`, messageID), dir)
	if errors.Is(err, sql.ErrNoRows) {
		return Image{}, ErrNotFound
	}
	if err != nil {
		return Image{}, err
	}
	if _, err := os.Stat(img.Path); err != nil {
		return Image{}, ErrNotFound
	}
	return img, nil
}

// Images returns the cached images among the listed message IDs, keyed by
// message ID; IDs without an index row or file are absent.
func (s *Store) Images(messageIDs []string) (map[string]Image, error) {
	dir, err := s.cacheSubdir("images")
	if err != nil {
		return nil, err
	}
	out := make(map[string]Image)
	err = inChunks(messageIDs, func(args []any, marks string) error {
		rows, err := s.db.Query(`SELECT `+imageCols+` FROM image_index WHERE message_id IN (`+marks+`)`, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			img, err := scanImage(rows, dir)
			if errors.Is(err, ErrCorruptRow) {
				continue
			}
			if err != nil {
				return err
			}
			if _, err := os.Stat(img.Path); err == nil {
				out[img.MessageID] = img
			}
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// EvictImages shrinks the image cache directory to at most maxBytes:
// unindexed files go first, then index rows oldest first, deleting each
// file once no remaining row references it. Avatars are not affected.
func (s *Store) EvictImages(maxBytes int64) error {
	if maxBytes < 0 {
		return fmt.Errorf("store: negative image cache size %d", maxBytes)
	}
	dir, err := s.cacheSubdir("images")
	if err != nil {
		return err
	}
	s.fileMu.Lock()
	defer s.fileMu.Unlock()
	return s.evictLocked(dir, maxBytes, "")
}

type imageRef struct{ id, name string }

// evictLocked implements EvictImages; s.fileMu must be held. Index rows are
// deleted (one transaction) before any file, so a failed delete leaves
// every file in place. The file named keep (the one SaveImage just wrote)
// and every row referencing it are spared, so its returned path exists.
// Rows with corrupt names are dropped without touching any file.
func (s *Store) evictLocked(dir string, maxBytes int64, keep string) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	sizes := make(map[string]int64)
	var total int64
	for _, e := range entries {
		info, err := e.Info()
		if e.IsDir() || err != nil {
			continue
		}
		sizes[e.Name()] = info.Size()
		total += info.Size()
	}
	if total <= maxBytes {
		return nil
	}
	refs, rows, err := s.imageRefs()
	if err != nil {
		return err
	}

	var drop []string
	var remove []string
	orphans := make([]string, 0)
	for name := range sizes {
		if refs[name] == 0 && name != keep {
			orphans = append(orphans, name)
		}
	}
	sort.Strings(orphans)
	for _, name := range orphans {
		if total <= maxBytes {
			break
		}
		remove = append(remove, name)
		total -= sizes[name]
	}
	for _, r := range rows {
		if total <= maxBytes {
			break
		}
		if r.name == keep && keep != "" {
			continue
		}
		drop = append(drop, r.id)
		if r.name == "" {
			continue // corrupt row: no file of its own
		}
		if refs[r.name]--; refs[r.name] == 0 {
			if size, ok := sizes[r.name]; ok {
				remove = append(remove, r.name)
				total -= size
			}
		}
	}
	if len(drop) > 0 {
		if err := s.write(func(tx *sql.Tx) error {
			return inChunks(drop, func(args []any, marks string) error {
				_, err := tx.Exec(`DELETE FROM image_index WHERE message_id IN (`+marks+`)`, args...)
				return err
			})
		}); err != nil {
			return err
		}
	}
	for _, name := range remove {
		if err := os.Remove(filepath.Join(dir, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// imageRefs returns, oldest first, every index row with its file name, and
// the number of rows referencing each file.
func (s *Store) imageRefs() (map[string]int, []imageRef, error) {
	rows, err := s.db.Query(`SELECT message_id, sha256, COALESCE(mime, '') FROM image_index
		ORDER BY COALESCE(created_at, 0), message_id`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	refs := make(map[string]int)
	var out []imageRef
	for rows.Next() {
		var id, sum, mime string
		if err := rows.Scan(&id, &sum, &mime); err != nil {
			return nil, nil, err
		}
		name := ""
		if safeName(sum) == nil {
			name = sum + mimeExt(mime)
			refs[name]++
		}
		out = append(out, imageRef{id: id, name: name})
	}
	return refs, out, rows.Err()
}
