package gtkui

import (
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
)

// lru is a cost-bounded least-recently-used cache (entry count and total
// cost). It is not synchronised: the texture cache uses it on the GTK main
// thread only; it is pure Go and tested without a display.
type lru[K comparable, V any] struct {
	maxEntries int
	maxCost    int64
	cost       int64
	items      map[K]*lruItem[K, V]
	head, tail *lruItem[K, V] // head = most recently used
}

type lruItem[K comparable, V any] struct {
	key        K
	val        V
	cost       int64
	prev, next *lruItem[K, V]
}

// newLRU returns a cache of at most maxEntries entries (≥ 1) and maxCost
// total cost (≥ 0).
func newLRU[K comparable, V any](maxEntries int, maxCost int64) *lru[K, V] {
	return &lru[K, V]{maxEntries: max(maxEntries, 1), maxCost: max(maxCost, 0), items: map[K]*lruItem[K, V]{}}
}

// Get returns k's value and marks it most recently used.
func (c *lru[K, V]) Get(k K) (V, bool) {
	it, ok := c.items[k]
	if !ok {
		var zero V
		return zero, false
	}
	c.unlink(it)
	c.pushFront(it)
	return it.val, true
}

// Peek returns k's value without changing the order.
func (c *lru[K, V]) Peek(k K) (V, bool) {
	it, ok := c.items[k]
	if !ok {
		var zero V
		return zero, false
	}
	return it.val, true
}

// Add stores v under k (replacing an older value, which is returned as
// evicted) and evicts least recently used entries until the caps hold. A
// value whose cost alone exceeds maxCost (or is negative) is not cached
// and is returned as evicted.
func (c *lru[K, V]) Add(k K, v V, cost int64) (evicted []V) {
	if old, ok := c.items[k]; ok {
		c.remove(old)
		evicted = append(evicted, old.val)
	}
	if cost < 0 || cost > c.maxCost {
		return append(evicted, v)
	}
	it := &lruItem[K, V]{key: k, val: v, cost: cost}
	c.items[k] = it
	c.pushFront(it)
	c.cost += cost
	for len(c.items) > c.maxEntries || c.cost > c.maxCost {
		victim := c.tail
		c.remove(victim)
		evicted = append(evicted, victim.val)
	}
	return evicted
}

// Remove drops k.
func (c *lru[K, V]) Remove(k K) {
	if it, ok := c.items[k]; ok {
		c.remove(it)
	}
}

// Clear drops every entry.
func (c *lru[K, V]) Clear() {
	clear(c.items)
	c.head, c.tail, c.cost = nil, nil, 0
}

// Len is the number of entries.
func (c *lru[K, V]) Len() int { return len(c.items) }

// Cost is the total cost of the entries.
func (c *lru[K, V]) Cost() int64 { return c.cost }

func (c *lru[K, V]) remove(it *lruItem[K, V]) {
	c.unlink(it)
	delete(c.items, it.key)
	c.cost -= it.cost
}

func (c *lru[K, V]) unlink(it *lruItem[K, V]) {
	if it.prev != nil {
		it.prev.next = it.next
	} else {
		c.head = it.next
	}
	if it.next != nil {
		it.next.prev = it.prev
	} else {
		c.tail = it.prev
	}
	it.prev, it.next = nil, nil
}

func (c *lru[K, V]) pushFront(it *lruItem[K, V]) {
	it.next = c.head
	if c.head != nil {
		c.head.prev = it
	}
	c.head = it
	if c.tail == nil {
		c.tail = it
	}
}

// textureKey identifies a decoded texture: the file, the device-pixel box,
// the fit and whether animation frames were wanted.
type textureKey struct {
	ChatID string // scope cache eviction to the chat that owns the texture
	Path   string
	W, H   int // device pixels
	Fit    fitMode
	Anim   bool
}

// Texture cache caps (chat media).
const (
	textureCacheEntries = 96
	textureCacheBytes   = 96 << 20
)

// cachedTexture is a decoded picture on the GPU side. Textures are only
// dropped from the cache, never unref'd by hand: a widget showing one
// keeps its own GObject reference.
type cachedTexture struct {
	Tex    gdk.Texturer
	W, H   int             // device pixels of Tex (frame 0 when animated)
	Frames []animatedFrame // nil = static
	Loops  int             // the file's loop count (0 = infinite)
	Cost   int64           // pixel bytes of every texture
}

// animatedFrame is one frame of an animation.
type animatedFrame struct {
	Tex   gdk.Texturer
	Delay time.Duration
}

// texPaintable is t as a paintable (nil when t is nil or not one).
func texPaintable(t gdk.Texturer) gdk.Paintabler {
	p, _ := t.(gdk.Paintabler)
	return p
}
