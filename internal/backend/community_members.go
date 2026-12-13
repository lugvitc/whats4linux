package backend

import (
	"context"
	"sync"
	"time"
)

const (
	// communityMembersTTL is how long a community's member count is used
	// without asking again: the count needs the announcement group's full
	// info (participants, LID mappings written), which is heavy and rate
	// limited, and every home load and live reload would ask.
	communityMembersTTL = 10 * time.Minute
	// communityMembersRetry is how long a failed count request is not
	// repeated (the last count stays shown meanwhile).
	communityMembersRetry = time.Minute
)

// communityMembersKey keys the per-session communityMembers (sessionValue).
type communityMembersKey struct{}

// communityMembers caches community member counts per community JID. It
// lives in the session's values, so a logout drops it. Safe for
// concurrent use.
type communityMembers struct {
	mu sync.Mutex
	m  map[string]memberCount
}

type memberCount struct {
	n        int       // the last count read (0 = unknown)
	at       time.Time // when n was read (zero = never)
	failedAt time.Time // the last failed request (zero = none since n)
}

func newCommunityMembers() *communityMembers {
	return &communityMembers{m: map[string]memberCount{}}
}

// communityMembersOf is the cache of session s; before the first session
// (or for a nil s) a fresh, empty cache that is not kept.
func communityMembersOf(s *session) *communityMembers {
	if s == nil || s == noSession {
		return newCommunityMembers()
	}
	return sessionValue(s, communityMembersKey{}, newCommunityMembers)
}

// get returns id's last count and whether it is fresh at now (read within
// communityMembersTTL, or a request failed within communityMembersRetry).
func (c *communityMembers) get(id string, now time.Time) (n int, fresh bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.m[id]
	if !ok {
		return 0, false
	}
	fresh = (!e.at.IsZero() && now.Sub(e.at) < communityMembersTTL) ||
		(!e.failedAt.IsZero() && now.Sub(e.failedAt) < communityMembersRetry)
	return e.n, fresh
}

// put records id's count n, read at now.
func (c *communityMembers) put(id string, n int, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.m[id] = memberCount{n: n, at: now}
}

// failed records a failed request for id at now (the count stays).
func (c *communityMembers) failed(id string, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.m[id]
	e.failedAt = now
	c.m[id] = e
}

// cachedMemberCount is community id's member count (communityMemberCount)
// through the session's cache: a fresh count is returned without a
// request; a failed request keeps the last count.
func (b *Backend) cachedMemberCount(ctx context.Context, client waClient, id string, ann *CommunityGroup) int {
	cache := communityMembersOf(b.cur())
	now := b.now()
	n, fresh := cache.get(id, now)
	if fresh {
		return n
	}
	got, ok := communityMemberCount(ctx, client, ann)
	if !ok {
		cache.failed(id, now)
		return n
	}
	cache.put(id, got, now)
	return got
}
