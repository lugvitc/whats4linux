package backend

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
)

var _ model.GroupNamer = (*Backend)(nil)

const (
	// groupNameTTL is how long a GroupName result (including a definitive
	// unknown group) is served from the per-session cache.
	groupNameTTL = 60 * time.Second
	// groupNameCommunityTTL is how long one community's details are reused
	// for the fallback scan across group mentions.
	groupNameCommunityTTL = 60 * time.Second
	// groupNameMaxCommunities bounds the fallback scan per unresolved group.
	groupNameMaxCommunities = 8
	// groupNameCommunityConcurrency bounds concurrent CommunityDetails
	// fetches per session, shared by all group-name resolutions.
	groupNameCommunityConcurrency = 2
)

// groupNameCacheKey keys the per-session groupNameCache (sessionValue).
type groupNameCacheKey struct{}

// groupNameCache holds resolved group names for one session: positive
// names and definitive misses, with in-flight requests shared per JID, and
// cached/coalesced community details for linked-group fallback. It lives in
// the session's values, so Logout drops it with the session.
type groupNameCache struct {
	mu               sync.Mutex
	entries          map[string]groupNameEntry
	flights          map[string]*groupNameFlight
	communities      map[string]groupCommunityEntry
	communityFlights map[string]*groupCommunityFlight
	communitySem     chan struct{}
}

type groupNameEntry struct {
	name string // "" is a cached definitive miss
	at   time.Time
}

type groupNameFlight struct {
	done chan struct{}
	res  groupNameResult
}

type groupNameResult struct {
	name      string
	err       error
	cacheable bool
}

type groupCommunityEntry struct {
	details CommunityDetails
	at      time.Time
}

type groupCommunityFlight struct {
	done chan struct{}
	res  groupCommunityResult
}

type groupCommunityResult struct {
	details CommunityDetails
	err     error
}

func newGroupNameCache() *groupNameCache {
	return &groupNameCache{
		entries:          map[string]groupNameEntry{},
		flights:          map[string]*groupNameFlight{},
		communities:      map[string]groupCommunityEntry{},
		communityFlights: map[string]*groupCommunityFlight{},
		communitySem:     make(chan struct{}, groupNameCommunityConcurrency),
	}
}

// groupNameCacheOf is the cache of session s. Before the first session
// (or for nil s) it is a fresh cache that is not kept.
func groupNameCacheOf(s *session) *groupNameCache {
	if s == nil || s == noSession {
		return newGroupNameCache()
	}
	return sessionValue(s, groupNameCacheKey{}, newGroupNameCache)
}

// lookupLocked returns a fresh entry for id; a cached "" is a known miss.
// Caller holds c.mu.
func (c *groupNameCache) lookupLocked(id string, now time.Time) (string, bool) {
	e, ok := c.entries[id]
	if !ok || e.at.IsZero() || now.Before(e.at) || now.Sub(e.at) >= groupNameTTL {
		return "", false
	}
	return e.name, true
}

func (c *groupNameCache) put(id, name string, at time.Time) {
	c.mu.Lock()
	c.entries[id] = groupNameEntry{name: name, at: at}
	c.mu.Unlock()
}

// getOrFetch returns a cached result for id or resolves it once. A waiter
// whose leader was cancelled while its own context is still live retries.
func (c *groupNameCache) getOrFetch(ctx context.Context, id string, now func() time.Time, fetch func(context.Context) groupNameResult, put func(id, name string)) groupNameResult {
	for {
		if err := ctx.Err(); err != nil {
			return groupNameResult{err: err}
		}
		c.mu.Lock()
		if name, ok := c.lookupLocked(id, now()); ok {
			c.mu.Unlock()
			return groupNameResult{name: name}
		}
		if f := c.flights[id]; f != nil {
			c.mu.Unlock()
			select {
			case <-f.done:
				if isCtxErr(f.res.err) && ctx.Err() == nil {
					continue
				}
				return f.res
			case <-ctx.Done():
				return groupNameResult{err: ctx.Err()}
			}
		}
		f := &groupNameFlight{done: make(chan struct{})}
		c.flights[id] = f
		c.mu.Unlock()
		return c.lead(ctx, id, f, fetch, put)
	}
}

// lead performs one fetch and releases its waiters. A cacheable result is
// stored before the flight is closed; callers still see the answer even if
// the flight's own context is cancelled after the fetch returned it.
func (c *groupNameCache) lead(ctx context.Context, id string, f *groupNameFlight, fetch func(context.Context) groupNameResult, put func(id, name string)) (res groupNameResult) {
	res = groupNameResult{err: context.Canceled} // if fetch panics, waiters retry
	defer func() {
		c.mu.Lock()
		f.res = res
		delete(c.flights, id)
		close(f.done)
		c.mu.Unlock()
	}()
	res = fetch(ctx)
	if res.err == nil && res.cacheable && ctx.Err() == nil {
		put(id, res.name)
	}
	return res
}

// communityLocked returns fresh details for id. Caller holds c.mu.
func (c *groupNameCache) communityLocked(id string, now time.Time) (CommunityDetails, bool) {
	e, ok := c.communities[id]
	if !ok || e.at.IsZero() || now.Before(e.at) || now.Sub(e.at) >= groupNameCommunityTTL {
		return CommunityDetails{}, false
	}
	return e.details, true
}

func (c *groupNameCache) putCommunity(id string, d CommunityDetails, at time.Time) {
	c.mu.Lock()
	c.communities[id] = groupCommunityEntry{details: d, at: at}
	c.mu.Unlock()
}

// getCommunity returns cached CommunityDetails for id or fetches them once.
// Concurrent resolutions of different group JIDs share one community fetch;
// a waiter whose leader was cancelled while its own context is live retries.
// Fetches are bounded per session by communitySem and respect ctx while
// waiting for a slot, the flight and the fetch itself.
func (c *groupNameCache) getCommunity(ctx context.Context, id string, now func() time.Time, fetch func(context.Context) (CommunityDetails, error), put func(id string, details CommunityDetails)) (CommunityDetails, error) {
	for {
		if err := ctx.Err(); err != nil {
			return CommunityDetails{}, err
		}
		c.mu.Lock()
		if d, ok := c.communityLocked(id, now()); ok {
			c.mu.Unlock()
			return d, nil
		}
		if f := c.communityFlights[id]; f != nil {
			c.mu.Unlock()
			select {
			case <-f.done:
				if isCtxErr(f.res.err) && ctx.Err() == nil {
					continue
				}
				return f.res.details, f.res.err
			case <-ctx.Done():
				return CommunityDetails{}, ctx.Err()
			}
		}
		f := &groupCommunityFlight{done: make(chan struct{})}
		c.communityFlights[id] = f
		c.mu.Unlock()
		res := c.leadCommunity(ctx, id, f, fetch, put)
		return res.details, res.err
	}
}

// leadCommunity performs one CommunityDetails fetch for a flight. It takes
// a concurrency slot with ctx, stores a successful answer before releasing
// waiters, and always releases both the flight and its slot.
func (c *groupNameCache) leadCommunity(ctx context.Context, id string, f *groupCommunityFlight, fetch func(context.Context) (CommunityDetails, error), put func(id string, details CommunityDetails)) (res groupCommunityResult) {
	res = groupCommunityResult{err: context.Canceled} // if fetch panics, waiters retry
	defer func() {
		c.mu.Lock()
		f.res = res
		delete(c.communityFlights, id)
		close(f.done)
		c.mu.Unlock()
	}()
	select {
	case c.communitySem <- struct{}{}:
	case <-ctx.Done():
		res.err = ctx.Err()
		return res
	}
	defer func() { <-c.communitySem }()
	if err := ctx.Err(); err != nil {
		res.err = err
		return res
	}
	d, err := fetch(ctx)
	if err != nil {
		res.err = err
		return res
	}
	res.details, res.err = d, nil
	if ctx.Err() == nil {
		put(id, d)
	}
	return res
}

// GroupName returns a clean display name for a group JID, including a
// group linked to a known community that we have not joined, or "" when
// none is known. It first uses stored metadata without network, then
// GroupDetails, then a bounded scan of known communities' cached/coalesced
// community details. Results and definitive misses are cached per session
// for a short time and concurrent lookups share one request. Errors:
// model.ErrInvalid unless jid is a group JID, context errors, ErrClosed,
// session-ended and store errors; transient group/community lookup failures
// are reported as ("", nil) and are not cached. Performs disk and network
// I/O; never call it on the GTK main thread.
func (b *Backend) GroupName(ctx context.Context, jid string) (string, error) {
	j, err := parseGroupJID(jid)
	if err != nil {
		return "", err
	}
	ctx, done, err := b.op(ctx)
	if err != nil {
		return "", err
	}
	defer done()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	id := j.String()
	s := b.cur()
	cache := groupNameCacheOf(s)
	res := cache.getOrFetch(ctx, id, b.clock, func(ctx context.Context) groupNameResult {
		return b.resolveGroupName(ctx, cache, s, id)
	}, func(id, name string) {
		if b.cur() == s { // never record an account's answer after logout
			cache.put(id, name, b.clock())
		}
	})
	if res.err != nil {
		return "", res.err
	}
	return res.name, nil
}

func (b *Backend) resolveGroupName(ctx context.Context, cache *groupNameCache, s *session, id string) groupNameResult {
	if err := ctx.Err(); err != nil {
		return groupNameResult{err: err}
	}
	// Local stored metadata needs no network.
	if st := b.st(); st != nil {
		c, err := st.Chat(id)
		switch {
		case err == nil:
			if name := cleanGroupName(c.Name, id); name != "" {
				return groupNameResult{name: name, cacheable: true}
			}
		case errors.Is(err, store.ErrNotFound):
			// Not stored yet: ask WhatsApp and the community fallback.
		default:
			return groupNameResult{err: err}
		}
	}
	if err := ctx.Err(); err != nil {
		return groupNameResult{err: err}
	}
	definitive := true
	info, err := b.GroupDetails(ctx, id)
	switch {
	case err == nil:
		if name := cleanGroupName(info.Name, id); name != "" {
			return groupNameResult{name: name, cacheable: true}
		}
	case errors.Is(err, model.ErrNotFound):
		// Gone for us, but it may still be a linked group of a joined community.
	case groupNameFatal(ctx, err) != nil:
		return groupNameResult{err: groupNameFatal(ctx, err)}
	default:
		definitive = false // transient failure: try the community fallback, don't cache a miss
	}
	if err := ctx.Err(); err != nil {
		return groupNameResult{err: err}
	}
	candidates, err := b.groupNameCommunityCandidates()
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return groupNameResult{err: ctxErr}
		}
		return groupNameResult{err: err}
	}
	for _, cid := range candidates {
		if err := ctx.Err(); err != nil {
			return groupNameResult{err: err}
		}
		d, err := cache.getCommunity(ctx, cid, b.clock, func(ctx context.Context) (CommunityDetails, error) {
			return b.CommunityDetails(ctx, cid)
		}, func(cid string, d CommunityDetails) {
			if b.cur() == s { // never keep an account's community after logout
				cache.putCommunity(cid, d, b.clock())
			}
		})
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return groupNameResult{err: ctxErr}
			}
			// CommunityDetails folds network failures into stored fallback;
			// errors here are store or session errors.
			return groupNameResult{err: err}
		}
		if err := ctx.Err(); err != nil {
			return groupNameResult{err: err}
		}
		if name := communityGroupName(d, id); name != "" {
			return groupNameResult{name: name, cacheable: true}
		}
	}
	return groupNameResult{cacheable: definitive}
}

// groupNameFatal reports errors GroupName must surface rather than treat
// as a transient miss.
func groupNameFatal(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	if isCtxErr(err) || errors.Is(err, ErrClosed) || errors.Is(err, errSessionEnded) || errors.Is(err, model.ErrInvalid) {
		return err
	}
	return nil
}

// groupNameCommunityCandidates lists the known community parents from
// stored chats (parents and linked-group parent references), validated,
// canonicalized, deduplicated, sorted and capped at groupNameMaxCommunities
// so one unresolved mention cannot scan every community.
func (b *Backend) groupNameCommunityCandidates() ([]string, error) {
	st := b.st()
	if st == nil {
		return nil, nil
	}
	chats, err := st.Chats()
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, nil
		}
		return nil, err
	}
	seen := make(map[string]bool)
	var out []string
	add := func(raw string) {
		if raw == "" || seen[raw] {
			return
		}
		j, err := parseGroupJID(raw)
		if err != nil {
			return
		}
		id := j.String()
		if seen[id] {
			return
		}
		seen[id] = true
		out = append(out, id)
	}
	for _, c := range chats {
		if c.IsParent {
			add(c.ID)
		}
		add(c.ParentJID)
	}
	slices.Sort(out)
	if len(out) > groupNameMaxCommunities {
		out = out[:groupNameMaxCommunities]
	}
	return out, nil
}

func communityGroupName(d CommunityDetails, id string) string {
	if d.Announcement != nil && sameGroupJID(d.Announcement.JID, id) {
		if name := cleanGroupName(d.Announcement.Name, id); name != "" {
			return name
		}
	}
	for _, g := range d.Groups {
		if sameGroupJID(g.JID, id) {
			if name := cleanGroupName(g.Name, id); name != "" {
				return name
			}
		}
	}
	return ""
}

func sameGroupJID(raw, id string) bool {
	if raw == id {
		return true
	}
	j, err := parseGroupJID(raw)
	return err == nil && j.String() == id
}

var groupNameBadSuffixes = []string{
	"@g.us", "@s.whatsapp.net", "@lid", "@newsletter", "@broadcast",
}

// cleanGroupName returns raw as a trimmed display name, or "" when it is
// blank, a phone number, a raw JID/server suffix, or the group JID's own
// user part.
func cleanGroupName(raw, jid string) string {
	if !utf8.ValidString(raw) {
		return ""
	}
	name := strings.TrimSpace(raw)
	if name == "" || blankName(name) || strings.Trim(name, "+0123456789 -()") == "" {
		return ""
	}
	if strings.EqualFold(name, strings.TrimSpace(jid)) {
		return ""
	}
	lower := strings.ToLower(name)
	for _, suffix := range groupNameBadSuffixes {
		if strings.HasSuffix(lower, suffix) {
			return ""
		}
	}
	if j, err := parseGroupJID(jid); err == nil && j.User != "" && strings.EqualFold(name, j.User) {
		return ""
	}
	return name
}
