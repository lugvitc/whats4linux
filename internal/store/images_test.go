package store

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func newImageStore(t *testing.T, opts ...Option) (*Store, string) {
	t.Helper()
	cache := filepath.Join(t.TempDir(), "cache")
	opts = append([]Option{WithCacheDir(cache)}, opts...)
	s, err := Open(filepath.Join(t.TempDir(), "data.db"), opts...)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, cache
}

// clock returns a settable fake clock installed on s.
func clock(s *Store, start time.Time) *time.Time {
	now := start
	s.now = func() time.Time { return now }
	return &now
}

func blob(n int, b byte) []byte { return bytes.Repeat([]byte{b}, n) }

func hexSHA(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func TestImageRoundTrip(t *testing.T) {
	s, cache := newImageStore(t)
	now := clock(s, time.Unix(500, 0))
	if _, err := s.Image("m1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no image: %v", err)
	}
	data := []byte("\x89PNG fake")
	path, err := s.SaveImage("m1", data, "image/png", 10, 20)
	if err != nil {
		t.Fatal(err)
	}
	wantPath := filepath.Join(cache, "images", hexSHA(data)+".png")
	if path != wantPath {
		t.Fatalf("path = %s, want %s", path, wantPath)
	}
	if b, _ := os.ReadFile(path); !bytes.Equal(b, data) {
		t.Fatal("file content differs")
	}
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o600 {
		t.Fatalf("file mode = %v", st.Mode().Perm())
	}
	img, err := s.Image("m1")
	want := Image{MessageID: "m1", SHA256: hexSHA(data), Mime: "image/png", Path: path, Width: 10, Height: 20, CreatedAt: *now}
	if err != nil || img != want {
		t.Fatalf("Image = %+v, %v\nwant %+v", img, err, want)
	}
	// Same bytes under another message share the file.
	p2, err := s.SaveImage("m2", data, "image/png", 0, 0)
	if err != nil || p2 != path {
		t.Fatalf("shared path = %s, %v", p2, err)
	}
	// Extensions by MIME.
	for mime, ext := range map[string]string{"image/gif": ".gif", "image/webp": ".webp", "image/jpeg": ".jpg", "": ".jpg", "weird/x": ".jpg"} {
		p, err := s.SaveImage("ext-"+mime, []byte(mime+"x"), mime, 0, 0)
		if err != nil || filepath.Ext(p) != ext {
			t.Fatalf("mime %q: %s, %v", mime, p, err)
		}
	}
	// Index row whose file vanished reads as not found.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Image("m1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing file: %v", err)
	}
	// Re-saving rewrites the missing file.
	if _, err := s.SaveImage("m1", data, "image/png", 10, 20); err != nil || !fileExists(path) {
		t.Fatalf("re-save: %v", err)
	}
	// NULL mime/size columns read as zero values.
	mustExec(t, s, `INSERT INTO image_index (message_id, sha256) VALUES ('nul', ?)`, hexSHA(data))
	if err := os.WriteFile(filepath.Join(cache, "images", hexSHA(data)+".jpg"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if img, err := s.Image("nul"); err != nil || img.Mime != "" || img.Width != 0 || !img.CreatedAt.IsZero() {
		t.Fatalf("null row = %+v, %v", img, err)
	}
}

func TestImagesBatch(t *testing.T) {
	s, _ := newImageStore(t)
	var ids []string
	for i := range 600 {
		id := fmt.Sprintf("m%03d", i)
		ids = append(ids, id)
		if i%3 == 0 {
			if _, err := s.SaveImage(id, []byte(id), "image/jpeg", i, i); err != nil {
				t.Fatal(err)
			}
		}
	}
	got, err := s.Images(ids)
	if err != nil || len(got) != 200 || got["m003"].Width != 3 {
		t.Fatalf("Images = %d, %v", len(got), err)
	}
	if err := os.Remove(got["m000"].Path); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Images(ids)
	if _, ok := got["m000"]; ok || len(got) != 199 {
		t.Fatal("image with missing file must be skipped")
	}
	if got, err := s.Images(nil); err != nil || len(got) != 0 {
		t.Fatalf("empty = %v, %v", got, err)
	}
}

func TestImageValidation(t *testing.T) {
	s, _ := newImageStore(t)
	if _, err := s.SaveImage("", []byte{1}, "image/png", 0, 0); err == nil {
		t.Fatal("empty id must fail")
	}
	if _, err := s.SaveImage("m", nil, "image/png", 0, 0); err == nil {
		t.Fatal("empty data must fail")
	}
	noCache := newTestStore(t)
	if _, err := noCache.SaveImage("m", []byte{1}, "", 0, 0); !errors.Is(err, ErrNoCacheDir) {
		t.Fatalf("no cache dir: %v", err)
	}
	if _, err := noCache.Image("m"); !errors.Is(err, ErrNoCacheDir) {
		t.Fatalf("Image no cache dir: %v", err)
	}
	if _, err := noCache.Images([]string{"m"}); !errors.Is(err, ErrNoCacheDir) {
		t.Fatalf("Images no cache dir: %v", err)
	}
	if err := noCache.EvictImages(0); !errors.Is(err, ErrNoCacheDir) {
		t.Fatalf("EvictImages no cache dir: %v", err)
	}
	if _, err := Open(filepath.Join(t.TempDir(), "d.db"), WithCacheDir("")); err == nil {
		t.Fatal("empty cache dir option must fail")
	}
	if _, err := Open(filepath.Join(t.TempDir(), "d.db"), WithImageCacheLimit(-1)); err == nil {
		t.Fatal("negative limit must fail")
	}
}

func TestImageFileErrors(t *testing.T) {
	s, cache := newImageStore(t)
	// images dir cannot be created: a regular file is in the way.
	if err := os.MkdirAll(cache, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cache, "images"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveImage("m", []byte{1}, "", 0, 0); err == nil {
		t.Fatal("SaveImage must fail when the dir cannot be created")
	}
	if err := s.EvictImages(0); err == nil {
		t.Fatal("EvictImages must fail when the dir is unreadable")
	}
	// Unwritable directory: the file write fails.
	if err := os.Remove(filepath.Join(cache, "images")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(cache, "images"), 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(cache, "images"), 0o700) })
	if os.Geteuid() != 0 {
		if _, err := s.SaveImage("m", []byte{1}, "", 0, 0); err == nil {
			t.Fatal("SaveImage must fail in a read-only dir")
		}
	}
}

func TestImageDBErrors(t *testing.T) {
	s, _ := newImageStore(t)
	if _, err := s.SaveImage("m", []byte{1}, "", 0, 0); err != nil {
		t.Fatal(err)
	}
	mustExec(t, s, `DROP TABLE image_index`)
	if _, err := s.SaveImage("m2", []byte{2}, "", 0, 0); err == nil {
		t.Fatal("SaveImage must fail")
	}
	if _, err := s.Image("m"); err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("Image: %v", err)
	}
	if _, err := s.Images([]string{"m"}); err == nil {
		t.Fatal("Images must fail")
	}
	if err := s.EvictImages(0); err == nil {
		t.Fatal("EvictImages must fail")
	}
}

func TestEvictImagesBySize(t *testing.T) {
	s, cache := newImageStore(t)
	now := clock(s, time.Unix(1000, 0))
	dir := filepath.Join(cache, "images")
	save := func(id string, data []byte) string {
		t.Helper()
		*now = now.Add(time.Second)
		p, err := s.SaveImage(id, data, "image/jpeg", 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	a, b, c := blob(100, 'a'), blob(100, 'b'), blob(100, 'c')
	pa := save("a1", a)
	pb := save("b1", b)
	_ = save("a2", a) // newer reference to a's file
	pc := save("c1", c)
	orphan := filepath.Join(dir, "orphan.jpg")
	if err := os.WriteFile(orphan, blob(50, 'o'), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "subdir"), 0o700); err != nil {
		t.Fatal(err)
	}
	// Under the cap: nothing happens.
	if err := s.EvictImages(10_000); err != nil {
		t.Fatal(err)
	}
	if !fileExists(orphan) || count(t, s, `SELECT COUNT(*) FROM image_index`) != 4 {
		t.Fatal("eviction under the cap removed something")
	}
	// Total 350; cap 200. The orphan goes first (300), then the oldest rows:
	// a1 (file still referenced by a2: no bytes freed), b1 (200).
	if err := s.EvictImages(200); err != nil {
		t.Fatal(err)
	}
	if fileExists(orphan) || fileExists(pb) || !fileExists(pa) || !fileExists(pc) {
		t.Fatalf("files after eviction: orphan=%v a=%v b=%v c=%v", fileExists(orphan), fileExists(pa), fileExists(pb), fileExists(pc))
	}
	for id, want := range map[string]bool{"a1": false, "b1": false, "a2": true, "c1": true} {
		_, err := s.Image(id)
		if (err == nil) != want {
			t.Fatalf("Image(%s) err = %v, want present=%v", id, err, want)
		}
	}
	if !fileExists(filepath.Join(dir, "subdir")) {
		t.Fatal("subdirectories are left alone")
	}
	// Cap 0 empties the cache.
	if err := s.EvictImages(0); err != nil {
		t.Fatal(err)
	}
	if n := count(t, s, `SELECT COUNT(*) FROM image_index`); n != 0 || fileExists(pa) || fileExists(pc) {
		t.Fatalf("after cap 0: rows=%d", n)
	}
	if err := s.EvictImages(-1); err == nil {
		t.Fatal("negative cap must fail")
	}
}

func TestEvictImagesIndexRowWithoutFile(t *testing.T) {
	s, _ := newImageStore(t)
	clock(s, time.Unix(1, 0))
	p, err := s.SaveImage("gone", blob(10, 'g'), "image/jpeg", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveImage("kept", blob(10, 'k'), "image/jpeg", 0, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.EvictImages(5); err != nil {
		t.Fatal(err)
	}
	if n := count(t, s, `SELECT COUNT(*) FROM image_index`); n != 0 {
		t.Fatalf("rows = %d", n)
	}
}

func TestSaveImageAutoEvicts(t *testing.T) {
	s, _ := newImageStore(t, WithImageCacheLimit(150))
	now := clock(s, time.Unix(1000, 0))
	p1, _ := s.SaveImage("1", blob(100, '1'), "", 0, 0) // first save checks (under cap)
	*now = now.Add(time.Minute)
	p2, _ := s.SaveImage("2", blob(100, '2'), "", 0, 0) // within the interval: no check
	if !fileExists(p1) || !fileExists(p2) {
		t.Fatal("evicted too early")
	}
	*now = now.Add(evictInterval)
	p3, err := s.SaveImage("3", blob(100, '3'), "", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if fileExists(p1) || fileExists(p2) || !fileExists(p3) {
		t.Fatalf("auto eviction: 1=%v 2=%v 3=%v", fileExists(p1), fileExists(p2), fileExists(p3))
	}
}

func TestSaveImageAutoEvictErrorIsNotFatal(t *testing.T) {
	s, _ := newImageStore(t, WithImageCacheLimit(1))
	now := clock(s, time.Unix(1000, 0))
	p1, err := s.SaveImage("1", blob(10, '1'), "", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	mustExec(t, s, `CREATE TRIGGER no_delete BEFORE DELETE ON image_index BEGIN SELECT RAISE(ABORT, 'nope'); END`)
	*now = now.Add(evictInterval)
	p2, err := s.SaveImage("2", blob(10, '2'), "", 0, 0)
	if err != nil || !fileExists(p2) {
		t.Fatalf("save must succeed even if eviction fails: %v", err)
	}
	if !fileExists(p1) {
		t.Fatal("files must not be removed when the index delete fails")
	}
	if err := s.EvictImages(1); err == nil {
		t.Fatal("EvictImages must report the delete failure")
	}
	if !fileExists(p1) || !fileExists(p2) {
		t.Fatal("files must not be removed when the index delete fails")
	}
}

func TestSaveImageKeepsJustSavedFile(t *testing.T) {
	s, _ := newImageStore(t, WithImageCacheLimit(1))
	now := clock(s, time.Unix(1000, 0))
	data := blob(100, 'x')
	p1, err := s.SaveImage("1", data, "", 0, 0)
	if err != nil || !fileExists(p1) {
		t.Fatalf("first save under a tiny cap: %v", err)
	}
	if img, err := s.Image("1"); err != nil || img.Path != p1 {
		t.Fatalf("just-saved image must stay indexed: %+v, %v", img, err)
	}
	// Another message with the same bytes: the shared file and both rows stay.
	*now = now.Add(evictInterval)
	if p, err := s.SaveImage("1b", data, "", 0, 0); err != nil || p != p1 || !fileExists(p1) {
		t.Fatalf("shared save: %v", err)
	}
	if _, err := s.Image("1"); err != nil {
		t.Fatalf("row sharing the just-saved file must stay: %v", err)
	}
	*now = now.Add(evictInterval)
	p2, err := s.SaveImage("2", blob(100, 'y'), "", 0, 0)
	if err != nil || !fileExists(p2) {
		t.Fatalf("second save: %v", err)
	}
	if fileExists(p1) {
		t.Fatal("older images must still be evicted")
	}
	if _, err := s.Image("2"); err != nil {
		t.Fatal(err)
	}
}

func TestImageCorruptNames(t *testing.T) {
	s, cache := newImageStore(t)
	if _, err := s.SaveImage("ok", blob(10, 'k'), "", 0, 0); err != nil {
		t.Fatal(err)
	}
	// A file outside the images dir that a traversal name would hit.
	victim := filepath.Join(cache, "x.jpg")
	if err := os.WriteFile(victim, blob(1000, 'v'), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"../x", "", ".", "..", "a/b", "/etc/passwd"} {
		mustExec(t, s, `INSERT INTO image_index (message_id, sha256, created_at) VALUES (?, ?, 0)`, "bad"+bad, bad)
		if _, err := s.Image("bad" + bad); !errors.Is(err, ErrCorruptRow) {
			t.Fatalf("Image(%q) = %v, want ErrCorruptRow", bad, err)
		}
		got, err := s.Images([]string{"bad" + bad, "ok"})
		if err != nil || len(got) != 1 {
			t.Fatalf("Images with %q = %v, %v", bad, got, err)
		}
	}
	if err := s.EvictImages(0); err != nil {
		t.Fatal(err)
	}
	if !fileExists(victim) {
		t.Fatal("eviction followed a corrupt name out of the images dir")
	}
	if n := count(t, s, `SELECT COUNT(*) FROM image_index`); n != 0 {
		t.Fatalf("corrupt rows must be evicted too: %d", n)
	}
}

func TestSafeName(t *testing.T) {
	for name, ok := range map[string]bool{
		"abc.jpg": true, "": false, ".": false, "..": false, "../x": false,
		"a/b": false, "/abs": false, "x/..": false,
	} {
		if got := safeName(name) == nil; got != ok {
			t.Fatalf("safeName(%q) ok = %v, want %v", name, got, ok)
		}
	}
}

func TestImagesConcurrent(t *testing.T) {
	s, _ := newImageStore(t, WithImageCacheLimit(500))
	var wg sync.WaitGroup
	for g := range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 30 {
				id := fmt.Sprintf("g%d-%d", g, i)
				if _, err := s.SaveImage(id, blob(50, byte(i)), "image/jpeg", 0, 0); err != nil {
					t.Error(err)
					return
				}
				if i%10 == 0 {
					if err := s.EvictImages(200); err != nil {
						t.Error(err)
					}
				}
				_, _ = s.Image(id)
			}
		}()
	}
	wg.Wait()
	// Every remaining index row points at an existing file.
	rows, err := s.db.Query(`SELECT message_id FROM image_index`)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for rows.Next() {
		var id string
		_ = rows.Scan(&id)
		ids = append(ids, id)
	}
	_ = rows.Close()
	got, err := s.Images(ids)
	if err != nil || len(got) != len(ids) {
		t.Fatalf("dangling index rows: %d of %d, %v", len(got), len(ids), err)
	}
}
