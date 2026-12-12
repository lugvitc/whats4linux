package backend

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	defaultMediaCacheLimit int64 = 1 << 30  // <cache>/media
	defaultThumbCacheLimit int64 = 64 << 20 // <cache>/thumbs
	mediaEvictInterval           = 5 * time.Minute
	mediaRecentGrace             = 10 * time.Minute // files touched this recently are never evicted
	staleTempAge                 = time.Hour        // .part-*/.tmp-* older than this are removed
	// touchAfter is how stale a file's mtime may get before a use bumps it;
	// shorter than mediaRecentGrace, so a file just handed out is never the
	// victim of the next eviction.
	touchAfter = mediaRecentGrace / 2
)

// Cache caps (variables so tests can shrink them).
var (
	mediaCacheLimit = defaultMediaCacheLimit
	thumbCacheLimit = defaultThumbCacheLimit
)

// evictBeforeRemove, when set (tests only), runs before evictDir re-checks
// and removes a file.
var evictBeforeRemove func(path string)

// isTempName reports the backend's and store's temp file names.
func isTempName(name string) bool {
	return strings.HasPrefix(name, ".part-") || strings.HasPrefix(name, ".tmp-")
}

// evictDir shrinks dir to at most maxBytes. Temp files (.part-*, .tmp-*)
// older than staleTempAge are removed first (and never count otherwise);
// then regular files go oldest mtime first. Directories, symlinks (Lstat,
// never followed), files modified after now-grace and names in keep are
// never removed (kept files still count toward maxBytes). A missing dir is not an error. It returns the files
// removed and the bytes freed. Disk I/O; call it off the main thread.
func evictDir(dir string, maxBytes int64, now time.Time, grace time.Duration, keep map[string]bool) (int, int64, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, 0, nil
	}
	if err != nil {
		return 0, 0, err
	}
	type file struct {
		name string
		size int64
		mod  time.Time
	}
	var (
		files        []file
		total, freed int64
		removed      int
		errs         []error
	)
	remove := func(f file, maxAge time.Duration) {
		path := filepath.Join(dir, f.name)
		if evictBeforeRemove != nil {
			evictBeforeRemove(path)
		}
		// Re-check just before removing: a file used (touched) or replaced
		// since the listing is spared.
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || now.Sub(info.ModTime()) < maxAge {
			return
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
			return
		}
		removed++
		freed += f.size
	}
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue // ReadDir uses Lstat: a symlink is never IsRegular
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		f := file{e.Name(), info.Size(), info.ModTime()}
		if isTempName(f.name) {
			if now.Sub(f.mod) > staleTempAge {
				remove(f, staleTempAge)
			}
			continue
		}
		total += f.size // kept files count toward the cap but are never removed
		if !keep[f.name] {
			files = append(files, f)
		}
	}
	sort.Slice(files, func(i, j int) bool {
		if !files[i].mod.Equal(files[j].mod) {
			return files[i].mod.Before(files[j].mod)
		}
		return files[i].name < files[j].name
	})
	for _, f := range files {
		if total <= maxBytes {
			break
		}
		if now.Sub(f.mod) < grace {
			continue
		}
		before := removed
		remove(f, grace)
		if removed > before {
			total -= f.size
		}
	}
	return removed, freed, errors.Join(errs...)
}

// touchFile bumps path's mtime to now when it is older than touchAfter: the
// LRU signal evictDir reads. Errors are ignored. Disk I/O.
func touchFile(path string, now time.Time) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || now.Sub(info.ModTime()) < touchAfter {
		return
	}
	_ = os.Chtimes(path, now, now)
}

// maybeEvictMedia shrinks <cache>/media and <cache>/thumbs to their caps in
// a background task, at most every mediaEvictInterval per session (the
// first media operation of a session runs it). Failures are logged. The
// image cache (store) evicts itself. Safe from any goroutine; never blocks
// on disk I/O.
func (b *Backend) maybeEvictMedia() {
	ms := b.mediaFor()
	now := b.now()
	ms.mu.Lock()
	if !ms.lastEvict.IsZero() && now.Sub(ms.lastEvict) < mediaEvictInterval {
		ms.mu.Unlock()
		return
	}
	ms.lastEvict = now
	ms.mu.Unlock()
	b.startBackground(func() {
		for _, d := range []struct {
			dir   string
			limit int64
		}{{b.paths.media, mediaCacheLimit}, {b.paths.thumbs, thumbCacheLimit}} {
			n, freed, err := evictDir(d.dir, d.limit, now, mediaRecentGrace, nil)
			if err != nil {
				b.log.Warnf("media cache eviction in %s: %v", filepath.Base(d.dir), err)
			}
			if n > 0 {
				b.log.Debugf("media cache: removed %d files (%d bytes) from %s", n, freed, filepath.Base(d.dir))
			}
		}
	})
}
