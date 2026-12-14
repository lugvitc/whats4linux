package backend

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"

	"github.com/lugvitc/whats4linux/internal/store"
)

func writeFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func symlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// TestRemoveLegacyData: only the listed legacy files go, symlinks are never
// followed or removed, the new data and cache layout stay, and a second run
// removes nothing.
func TestRemoveLegacyData(t *testing.T) {
	root := t.TempDir()
	cfg, cache, outside := filepath.Join(root, "config"), filepath.Join(root, "cache"), filepath.Join(root, "outside")

	// Files outside both dirs that symlinks point at.
	outFile := filepath.Join(outside, "victim.db")
	writeFile(t, outFile)
	outDir := filepath.Join(outside, "dir")
	writeFile(t, filepath.Join(outDir, "keep.txt"))

	// New data: data.db with one indexed image in the new cache.
	if err := os.MkdirAll(cfg, 0o700); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(filepath.Join(cfg, dataDBName), store.WithCacheDir(cache))
	if err != nil {
		t.Fatal(err)
	}
	kept, err := s.SaveImage("m1", []byte("\xff\xd8\xff jpeg"), "image/jpeg", 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// Legacy config DBs with sidecars; one name is a symlink out.
	for _, n := range []string{"messages.db", "messages.db-wal", "messages.db-shm", "session.wa", "session.wa-journal", "app.db-wal"} {
		writeFile(t, filepath.Join(cfg, n))
	}
	symlink(t, outFile, filepath.Join(cfg, "app.db"))
	// Kept in config: settings, the new session DB, look-alike names, a dir.
	keepCfg := []string{"app_settings.json", "settings.json", "custom.css", "session.db", "messages.dbx", "app.db.bak", "session.wa-old"}
	for _, n := range keepCfg {
		writeFile(t, filepath.Join(cfg, n))
	}
	if err := os.Mkdir(filepath.Join(cfg, "messages.db-shm-dir"), 0o700); err != nil {
		t.Fatal(err)
	}

	// Legacy cache: old index, WebKit dirs, an unreferenced old image, a
	// symlinked image, a symlinked WebKit dir; new cache dirs stay.
	writeFile(t, filepath.Join(cache, "idxdb"))
	writeFile(t, filepath.Join(cache, "idxdb-wal"))
	writeFile(t, filepath.Join(cache, "WebKitCache", "Version 17", "Records", "blob"))
	symlink(t, outDir, filepath.Join(cache, "CacheStorage"))
	oldImage := filepath.Join(cache, imagesDirName, "deadbeef.jpg")
	writeFile(t, oldImage)
	symlink(t, outFile, filepath.Join(cache, imagesDirName, "linked.jpg"))
	if err := os.Mkdir(filepath.Join(cache, imagesDirName, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	keepCache := []string{"assets/style.css", "media/abc.bin", "thumbs/abc.jpg", "avatars/x.jpg", "other.txt"}
	for _, n := range keepCache {
		writeFile(t, filepath.Join(cache, n))
	}

	removed, err := RemoveLegacyData(cfg, cache)
	want := []string{
		filepath.Join(cache, "WebKitCache"),
		filepath.Join(cache, "idxdb"),
		filepath.Join(cache, "idxdb-wal"),
		oldImage,
		filepath.Join(cfg, "app.db-wal"),
		filepath.Join(cfg, "messages.db"),
		filepath.Join(cfg, "messages.db-shm"),
		filepath.Join(cfg, "messages.db-wal"),
		filepath.Join(cfg, "session.wa"),
		filepath.Join(cfg, "session.wa-journal"),
	}
	sort.Strings(want)
	if !reflect.DeepEqual(removed, want) {
		t.Fatalf("removed\n got %q\nwant %q", removed, want)
	}
	// The three symlinks are reported, not followed.
	if !errors.Is(err, ErrSymlinkRefused) {
		t.Fatalf("err = %v, want symlink refusals", err)
	}
	for _, p := range []string{filepath.Join(cfg, "app.db"), filepath.Join(cache, "CacheStorage"), filepath.Join(cache, imagesDirName, "linked.jpg")} {
		if !exists(p) {
			t.Errorf("symlink %s removed", p)
		}
	}
	if !exists(outFile) || !exists(filepath.Join(outDir, "keep.txt")) {
		t.Fatal("a symlink was followed out of the data dirs")
	}
	for _, n := range keepCfg {
		if !exists(filepath.Join(cfg, n)) {
			t.Errorf("config file %s removed", n)
		}
	}
	for _, n := range keepCache {
		if !exists(filepath.Join(cache, n)) {
			t.Errorf("cache file %s removed", n)
		}
	}
	for _, p := range []string{kept, filepath.Join(cfg, dataDBName), filepath.Join(cfg, "messages.db-shm-dir"), filepath.Join(cache, imagesDirName, "sub")} {
		if !exists(p) {
			t.Errorf("%s removed", p)
		}
	}

	// Second run: nothing left to remove (symlinks still reported).
	removed, err = RemoveLegacyData(cfg, cache)
	if len(removed) != 0 {
		t.Fatalf("second run removed %q", removed)
	}
	if !errors.Is(err, ErrSymlinkRefused) {
		t.Fatalf("second run err = %v", err)
	}
	// Without the symlinked legacy name the run is silent; later unindexed
	// files in the new images dir are not legacy and stay.
	if err := os.Remove(filepath.Join(cfg, "app.db")); err != nil {
		t.Fatal(err)
	}
	fresh := filepath.Join(cache, imagesDirName, "fresh.jpg")
	writeFile(t, fresh)
	removed, err = RemoveLegacyData(cfg, cache)
	if len(removed) != 0 || err != nil || !exists(fresh) {
		t.Fatalf("third run: %q %v fresh=%v", removed, err, exists(fresh))
	}
}

func TestRemoveLegacyDataFreshInstall(t *testing.T) {
	root := t.TempDir()
	// Neither directory exists yet.
	removed, err := RemoveLegacyData(filepath.Join(root, "c"), filepath.Join(root, "k"))
	if len(removed) != 0 || err != nil {
		t.Fatalf("%q %v", removed, err)
	}
	if _, err := RemoveLegacyData("", root); err == nil {
		t.Fatal("empty config dir accepted")
	}
	if _, err := RemoveLegacyData(root, ""); err == nil {
		t.Fatal("empty cache dir accepted")
	}
}

func TestRemoveLegacyDataWithoutIndexKeepsImages(t *testing.T) {
	root := t.TempDir()
	cfg, cache := filepath.Join(root, "config"), filepath.Join(root, "cache")
	writeFile(t, filepath.Join(cfg, "messages.db"))
	// data.db exists but is not a database: images cannot be classified.
	writeFile(t, filepath.Join(cfg, dataDBName))
	img := filepath.Join(cache, imagesDirName, "a.jpg")
	writeFile(t, img)
	removed, err := RemoveLegacyData(cfg, cache)
	if err == nil || !exists(img) {
		t.Fatalf("err=%v image kept=%v", err, exists(img))
	}
	if len(removed) != 1 || removed[0] != filepath.Join(cfg, "messages.db") {
		t.Fatalf("removed %q", removed)
	}
}

func TestRemoveLegacyDataNoIndexRemovesAllOldImages(t *testing.T) {
	root := t.TempDir()
	cfg, cache := filepath.Join(root, "config"), filepath.Join(root, "cache")
	writeFile(t, filepath.Join(cache, "idxdb"))
	a, b := filepath.Join(cache, imagesDirName, "a.jpg"), filepath.Join(cache, imagesDirName, "b")
	writeFile(t, a)
	writeFile(t, b)
	removed, err := RemoveLegacyData(cfg, cache)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{a, b, filepath.Join(cache, "idxdb")}
	sort.Strings(want)
	if !reflect.DeepEqual(removed, want) {
		t.Fatalf("removed %q, want %q", removed, want)
	}
	if !exists(filepath.Join(cache, imagesDirName)) {
		t.Fatal("images dir removed")
	}
}

func TestRemoveLegacyDataSymlinkedImagesDir(t *testing.T) {
	root := t.TempDir()
	cfg, cache, outside := filepath.Join(root, "config"), filepath.Join(root, "cache"), filepath.Join(root, "outside")
	writeFile(t, filepath.Join(cfg, "app.db"))
	victim := filepath.Join(outside, "old.jpg")
	writeFile(t, victim)
	if err := os.MkdirAll(cache, 0o700); err != nil {
		t.Fatal(err)
	}
	symlink(t, outside, filepath.Join(cache, imagesDirName))
	// A plain file named like the images dir is not a directory: ignored.
	removed, err := RemoveLegacyData(cfg, cache)
	if !errors.Is(err, ErrSymlinkRefused) || !exists(victim) {
		t.Fatalf("err=%v victim=%v", err, exists(victim))
	}
	if len(removed) != 1 {
		t.Fatalf("removed %q", removed)
	}

	cache2 := filepath.Join(root, "cache2")
	writeFile(t, filepath.Join(cache2, imagesDirName))
	writeFile(t, filepath.Join(cache2, "idxdb"))
	removed, err = RemoveLegacyData(cfg, cache2)
	if err != nil || len(removed) != 1 || !exists(filepath.Join(cache2, imagesDirName)) {
		t.Fatalf("file images: %q %v", removed, err)
	}
}

func TestRemoveLegacyDataUnreadableDir(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores permissions")
	}
	root := t.TempDir()
	cfg := filepath.Join(root, "config")
	writeFile(t, filepath.Join(cfg, "messages.db"))
	if err := os.Chmod(cfg, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(cfg, 0o700) })
	removed, err := RemoveLegacyData(cfg, filepath.Join(root, "cache"))
	if err == nil || len(removed) != 0 {
		t.Fatalf("unreadable config dir: %q %v", removed, err)
	}

	// A legacy file that cannot be deleted (read-only dir) is reported.
	if err := os.Chmod(cfg, 0o500); err != nil {
		t.Fatal(err)
	}
	removed, err = RemoveLegacyData(cfg, filepath.Join(root, "cache"))
	if err == nil || len(removed) != 0 || !exists(filepath.Join(cfg, "messages.db")) {
		t.Fatalf("read-only config dir: %q %v", removed, err)
	}
}

func TestLegacyRemoverStatErrors(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores permissions")
	}
	root := t.TempDir()
	locked := filepath.Join(root, "locked")
	writeFile(t, filepath.Join(locked, "f"))
	if err := os.Chmod(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })
	r := &legacyRemover{}
	r.remove(filepath.Join(locked, "f"), false)
	r.removeUnreferencedImages(filepath.Join(locked, "images"), nil)
	if len(r.errs) != 2 || len(r.removed) != 0 {
		t.Fatalf("errs=%v removed=%q", r.errs, r.removed)
	}
	if _, err := referencedImages(filepath.Join(locked, dataDBName)); err == nil {
		t.Fatal("unreadable data.db accepted")
	}
}

func TestIsLegacyName(t *testing.T) {
	for name, want := range map[string]bool{
		"messages.db": true, "messages.db-wal": true, "messages.db-shm": true, "messages.db-journal": true,
		"session.wa": true, "app.db": true, "messages.dbx": false, "messages.db-old": false,
		"session.db": false, "data.db": false, "": false,
	} {
		if got := isLegacyName(name, legacyConfigDBs); got != want {
			t.Errorf("isLegacyName(%q) = %v", name, got)
		}
	}
}
