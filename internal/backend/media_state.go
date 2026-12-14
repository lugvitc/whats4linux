package backend

import (
	"container/list"
	"sync"
	"time"
)

// maxProbeEntries bounds the probe cache.
const maxProbeEntries = 1024

// mediaKey names one message's media.
type mediaKey struct{ chatID, messageID string }

// mediaState is the media bookkeeping of one login session: shared
// in-flight downloads, failures and expiries seen this session, probe
// results and the eviction clock. A Logout starts a fresh one (see
// mediaFor). All fields are guarded by mu except probes and sem, which are
// safe for concurrent use themselves.
type mediaState struct {
	mu        sync.Mutex
	inflight  map[mediaKey]*download
	failed    map[mediaKey]bool // last attempt failed (MediaFailed until retried)
	expired   map[mediaKey]bool // server no longer has it (MediaExpired)
	probes    *probeCache       // (path, size, mtime) → duration and video size
	sem       chan struct{}     // at most maxMediaDownloads network fetches
	lastEvict time.Time
}

func newMediaState() *mediaState {
	return &mediaState{
		inflight: map[mediaKey]*download{}, failed: map[mediaKey]bool{}, expired: map[mediaKey]bool{},
		probes: newProbeCache(maxProbeEntries), sem: make(chan struct{}, maxMediaDownloads),
	}
}

// mediaStateKey keys the session value holding the media state.
type mediaStateKey struct{}

// mediaFor returns the media state of the current login session, creating
// it on first use. It lives in the session's extension values
// (sessionValue), so it is dropped with the session and a Logout starts
// clean without touching session.go.
func (b *Backend) mediaFor() *mediaState {
	return mediaStateOf(b.cur())
}

func mediaStateOf(s *session) *mediaState {
	return sessionValue(s, mediaStateKey{}, newMediaState)
}

// probeKey identifies one version of a file.
type probeKey struct {
	path  string
	size  int64
	mtime int64
}

// probeInfo is what the probes found (zero = unknown).
type probeInfo struct {
	duration time.Duration
	w, h     int
}

// probeCache is a small LRU of probe results, safe for concurrent use.
type probeCache struct {
	mu    sync.Mutex
	max   int
	order *list.List // front = most recent; values are *probeEntry
	items map[probeKey]*list.Element
}

type probeEntry struct {
	key  probeKey
	info probeInfo
}

func newProbeCache(maxEntries int) *probeCache {
	return &probeCache{max: max(maxEntries, 1), order: list.New(), items: map[probeKey]*list.Element{}}
}

func (c *probeCache) get(k probeKey) (probeInfo, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.items[k]
	if !ok {
		return probeInfo{}, false
	}
	c.order.MoveToFront(e)
	return e.Value.(*probeEntry).info, true
}

func (c *probeCache) put(k probeKey, info probeInfo) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.items[k]; ok {
		e.Value.(*probeEntry).info = info
		c.order.MoveToFront(e)
		return
	}
	c.items[k] = c.order.PushFront(&probeEntry{k, info})
	for c.order.Len() > c.max {
		old := c.order.Back()
		c.order.Remove(old)
		delete(c.items, old.Value.(*probeEntry).key)
	}
}

func (c *probeCache) len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.order.Len()
}
