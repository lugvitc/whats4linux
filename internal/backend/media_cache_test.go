package backend

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
)

// writeAged writes size bytes to dir/name with mtime now-age.
func writeAged(t *testing.T, dir, name string, size int, now time.Time, age time.Duration) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, make([]byte, size), 0o600); err != nil {
		t.Fatal(err)
	}
	mt := now.Add(-age)
	if err := os.Chtimes(p, mt, mt); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestEvictDir(t *testing.T) {
	now := time.Now()
	grace := 10 * time.Minute
	t.Run("missing dir", func(t *testing.T) {
		if n, freed, err := evictDir(filepath.Join(t.TempDir(), "nope"), 0, now, grace, nil); n != 0 || freed != 0 || err != nil {
			t.Fatal(n, freed, err)
		}
	})
	t.Run("not a dir", func(t *testing.T) {
		f := writeAged(t, t.TempDir(), "f", 1, now, 0)
		if _, _, err := evictDir(f, 0, now, grace, nil); err == nil {
			t.Fatal("file accepted as dir")
		}
	})
	t.Run("under cap", func(t *testing.T) {
		dir := t.TempDir()
		a := writeAged(t, dir, "a", 100, now, 2*time.Hour)
		if n, _, err := evictDir(dir, 100, now, grace, nil); n != 0 || err != nil || !exists(a) {
			t.Fatal(n, err)
		}
	})
	t.Run("oldest first, grace, keep, symlink, temps", func(t *testing.T) {
		dir := t.TempDir()
		outside := writeAged(t, t.TempDir(), "victim", 1000, now, 5*time.Hour)
		oldest := writeAged(t, dir, "oldest", 100, now, 4*time.Hour)
		kept := writeAged(t, dir, "kept", 100, now, 5*time.Hour)
		middle := writeAged(t, dir, "middle", 100, now, 3*time.Hour)
		young := writeAged(t, dir, "young", 100, now, 2*time.Hour)
		fresh := writeAged(t, dir, "fresh", 100, now, time.Minute)
		stalePart := writeAged(t, dir, ".part-1", 500, now, 2*time.Hour)
		staleTmp := writeAged(t, dir, ".tmp-1", 500, now, 2*time.Hour)
		freshPart := writeAged(t, dir, ".part-2", 500, now, time.Minute)
		link := filepath.Join(dir, "link")
		if err := os.Symlink(outside, link); err != nil {
			t.Fatal(err)
		}
		sub := filepath.Join(dir, "sub")
		if err := os.Mkdir(sub, 0o700); err != nil {
			t.Fatal(err)
		}
		writeAged(t, sub, "inner", 100, now, 9*time.Hour)
		// 500 bytes of regular files (fresh and kept count), cap 250:
		// oldest, middle and young go; kept and fresh are protected.
		n, freed, err := evictDir(dir, 250, now, grace, map[string]bool{"kept": true})
		if err != nil {
			t.Fatal(err)
		}
		if exists(oldest) || exists(middle) || exists(young) || exists(stalePart) || exists(staleTmp) {
			t.Fatal("expected victims still present")
		}
		if !exists(kept) || !exists(fresh) || !exists(freshPart) || !exists(link) || !exists(outside) || !exists(sub) {
			t.Fatal("protected file removed")
		}
		if n != 5 || freed != 1300 {
			t.Fatalf("removed %d files %d bytes", n, freed)
		}
	})
	t.Run("stops at cap", func(t *testing.T) {
		dir := t.TempDir()
		a := writeAged(t, dir, "a", 100, now, 3*time.Hour)
		b := writeAged(t, dir, "b", 100, now, 2*time.Hour)
		c := writeAged(t, dir, "c", 100, now, 2*time.Hour)
		if n, freed, err := evictDir(dir, 200, now, grace, nil); n != 1 || freed != 100 || err != nil {
			t.Fatal(n, freed, err)
		}
		if exists(a) || !exists(b) || !exists(c) {
			t.Fatal("wrong victim")
		}
	})
	t.Run("remove error", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root ignores directory permissions")
		}
		dir := t.TempDir()
		writeAged(t, dir, "a", 100, now, 3*time.Hour)
		if err := os.Chmod(dir, 0o500); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(dir, 0o700)
		if n, _, err := evictDir(dir, 0, now, grace, nil); err == nil || n != 0 {
			t.Fatal("remove failure not reported", n, err)
		}
	})
}

func TestTouchFileThrottled(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().Truncate(time.Second)
	recent := writeAged(t, dir, "recent", 1, now, touchAfter/2)
	stale := writeAged(t, dir, "stale", 1, now, 2*time.Hour)
	touchFile(recent, now)
	touchFile(stale, now)
	touchFile(filepath.Join(dir, "missing"), now)
	link := filepath.Join(dir, "link")
	_ = os.Symlink(stale, link)
	touchFile(link, now.Add(time.Hour)) // symlinks are not followed
	if info, _ := os.Stat(recent); !info.ModTime().Equal(now.Add(-touchAfter / 2)) {
		t.Fatalf("recent file touched: %v", info.ModTime())
	}
	if info, _ := os.Stat(stale); !info.ModTime().Equal(now) {
		t.Fatalf("stale file not touched: %v", info.ModTime())
	}
	if touchAfter >= mediaRecentGrace {
		t.Fatal("a handed-out file could be evicted before its next touch")
	}
}

func TestMaybeEvictMediaRateLimited(t *testing.T) {
	b, _ := newPairedFake(t)
	clock := time.Now()
	b.now = func() time.Time { return clock }
	oldMedia, oldThumbs := mediaCacheLimit, thumbCacheLimit
	mediaCacheLimit, thumbCacheLimit = 0, 0
	t.Cleanup(func() { mediaCacheLimit, thumbCacheLimit = oldMedia, oldThumbs })
	for _, d := range []string{b.paths.media, b.paths.thumbs} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	m1 := writeAged(t, b.paths.media, "m1", 10, clock, time.Hour)
	t1 := writeAged(t, b.paths.thumbs, "t1", 10, clock, time.Hour)
	b.maybeEvictMedia() // first use in the session: runs
	waitTasks(b)
	if exists(m1) || exists(t1) {
		t.Fatal("first eviction did not run")
	}
	m2 := writeAged(t, b.paths.media, "m2", 10, clock, time.Hour)
	clock = clock.Add(mediaEvictInterval - time.Second)
	b.maybeEvictMedia() // too soon
	waitTasks(b)
	if !exists(m2) {
		t.Fatal("eviction not rate limited")
	}
	clock = clock.Add(2 * time.Second)
	b.maybeEvictMedia()
	waitTasks(b)
	if exists(m2) {
		t.Fatal("eviction did not run after the interval")
	}
	// A failing directory is logged, not fatal.
	if err := os.RemoveAll(b.paths.thumbs); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b.paths.thumbs, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	clock = clock.Add(mediaEvictInterval)
	b.maybeEvictMedia()
	waitTasks(b)
}

func TestEvictDirRechecksBeforeRemove(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	used := writeAged(t, dir, "used", 100, now, 3*time.Hour)
	swapped := writeAged(t, dir, "swapped", 100, now, 3*time.Hour)
	gone := writeAged(t, dir, "gone", 100, now, 3*time.Hour)
	victim := writeAged(t, dir, "victim", 100, now, 3*time.Hour)
	part := writeAged(t, dir, ".part-x", 100, now, 3*time.Hour)
	evictBeforeRemove = func(p string) {
		switch p {
		case used, part: // touched (in use) between the listing and the removal
			_ = os.Chtimes(p, now, now)
		case swapped: // replaced by a symlink
			_ = os.Remove(p)
			_ = os.Symlink(victim, p)
		case gone:
			_ = os.Remove(p)
		}
	}
	t.Cleanup(func() { evictBeforeRemove = nil })
	n, freed, err := evictDir(dir, 0, now, 10*time.Minute, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !exists(used) || !exists(part) || !exists(swapped) || exists(victim) || n != 1 || freed != 100 {
		t.Fatalf("removed %d (%d bytes); used %v part %v swapped %v victim %v", n, freed, exists(used), exists(part), exists(swapped), exists(victim))
	}
}

func TestFetchMediaCachedSurvivesEviction(t *testing.T) {
	b, fc := newMediaBackend(t)
	old := mediaCacheLimit
	mediaCacheLimit = 0
	t.Cleanup(func() { mediaCacheLimit = old })
	seedMedia(t, b, "doc", model.KindDocument, store.Media{Mimetype: "application/pdf", FileSHA256: sha32(9)})
	path, _ := b.mediaCachePath(sha32(9), "application/pdf", "")
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	if err := os.WriteFile(path, []byte("%PDF"), 0o600); err != nil {
		t.Fatal(err)
	}
	stale := time.Now().Add(-5 * time.Hour)
	_ = os.Chtimes(path, stale, stale)
	b.now = time.Now
	md, err := b.FetchMedia(context.Background(), mchat, "doc")
	if err != nil || md.LocalPath != path {
		t.Fatal(md, err)
	}
	waitTasks(b) // the first-use eviction ran over a cache above its cap
	if !exists(path) || fc.downloads.Load() != 0 {
		t.Fatal("the file just handed out was evicted")
	}
	// The same holds for thumbnails.
	tb, _ := newMediaBackend(t)
	tb.now = time.Now
	oldT := thumbCacheLimit
	thumbCacheLimit = 0
	t.Cleanup(func() { thumbCacheLimit = oldT })
	seedMedia(t, tb, "v", model.KindVideo, store.Media{})
	tp := tb.thumbCachePath(mchat, "v")
	if err := writeFileAtomic(tp, []byte{1}); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(tp, stale, stale)
	if p, err := tb.MediaThumbnail(context.Background(), mchat, "v"); err != nil || p != tp {
		t.Fatal(p, err)
	}
	waitTasks(tb)
	if !exists(tp) {
		t.Fatal("the thumbnail just handed out was evicted")
	}
}
