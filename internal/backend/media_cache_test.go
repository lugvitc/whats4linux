package backend

import (
	"os"
	"path/filepath"
	"testing"
	"time"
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
