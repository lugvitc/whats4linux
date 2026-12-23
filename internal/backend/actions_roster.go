package backend

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"

	"github.com/lugvitc/whats4linux/internal/model"
)

// The group roster (M3): who is in a group, which members are addressed by
// LID, and whether we are an admin. Message actions (admin revoke, message
// keys), group receipts (all-read ticks, message info) and @mentions need
// it; it is cached per session and refetched when older than the caller's
// maximum age.

// rosterMaxAge is how old a cached roster may be for decisions that need
// fresh data (admin revoke, message info, mention resolution).
const rosterMaxAge = 10 * time.Minute

// rosterFetchTimeout bounds one roster fetch (GetGroupInfo).
const rosterFetchTimeout = 15 * time.Second

// rosterRetryAfter is how long a failed fetch is not repeated: roster
// calls return the failure at once, refreshRosterAsync skips.
const rosterRetryAfter = 30 * time.Second

// groupRoster is a group's participant list as last fetched. It is shared
// by every caller and by the cache: treat it as read-only (never modify
// Members or LIDUsers).
type groupRoster struct {
	Members          []model.Member    // canonical JIDs, self included (admins first, as GroupDetails)
	LIDUsers         map[string]string // LID user digits → "<digits>@lid" for members with a known LID
	SelfAdmin        bool              // we are admin or super admin
	ParticipantCount int               // a partial participant list may be smaller
	SelfMember       bool              // we are a participant (false: left or removed; Members is then empty)
	LIDAddressed     bool              // GroupInfo.AddressingMode == types.AddressingModeLID
	FetchedAt        time.Time         // zero after a group change notification (stale)

	pnLID map[string]string // phone-number JID → LID JID, from the participant list
}

// rosterKey is the sessionValue key of the roster cache.
type rosterKey struct{}

// rosterCache holds the rosters of one session and the fetches in flight.
type rosterCache struct {
	mentionHints map[string]map[string]string // LID suggestions until a live result arrives
	mu           sync.Mutex
	m            map[string]groupRoster
	flights      map[string]*rosterFlight
	failed       map[string]rosterFailure // last failed fetch per chat (backoff)
}

// rosterFailure is a failed fetch: roster calls within rosterRetryAfter
// of at return err without fetching again.
type rosterFailure struct {
	at  time.Time
	err error
}

// rosterFlight is one fetch in flight: waiters block on done; thens run
// after a successful fetch.
type rosterFlight struct {
	done  chan struct{}
	r     groupRoster
	err   error
	thens []func(groupRoster)
}

func newRosterCache() *rosterCache {
	return &rosterCache{m: map[string]groupRoster{}, flights: map[string]*rosterFlight{}, failed: map[string]rosterFailure{}}
}

// rosters is the current session's roster cache and that session.
func (b *Backend) rosters() (*rosterCache, *session) {
	s := b.cur()
	return rosterCacheOf(s), s
}

func rosterCacheOf(s *session) *rosterCache { return sessionValue(s, rosterKey{}, newRosterCache) }

func init() {
	// A group change (members, admins, addressing) makes the roster stale:
	// it stays readable (cachedRoster) until the next roster call refetches.
	registerEventHook(func(b *Backend, s *session, evt any) {
		if v, ok := evt.(*events.GroupInfo); ok && v != nil && !v.JID.IsEmpty() {
			rosterCacheOf(s).markStale(v.JID.ToNonAD().String())
		}
	})
}

// markStale zeroes chatID's FetchedAt (and forgets a failure) so the next
// roster call refetches.
func (c *rosterCache) markStale(chatID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.mentionHints, chatID)
	delete(c.failed, chatID)
	if r, ok := c.m[chatID]; ok {
		r.FetchedAt = time.Time{}
		c.m[chatID] = r
	}
}

func (c *rosterCache) get(chatID string) (groupRoster, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	r, ok := c.m[chatID]
	return r, ok
}

// fresh returns chatID's cached roster when fetched less than maxAge
// before now, or the failure of a fetch less than rosterRetryAfter ago;
// ok is false when a fetch is due.
func (c *rosterCache) fresh(chatID string, maxAge time.Duration, now time.Time) (r groupRoster, err error, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.freshLocked(chatID, maxAge, now)
}

// freshLocked is fresh with c.mu held.
func (c *rosterCache) freshLocked(chatID string, maxAge time.Duration, now time.Time) (r groupRoster, err error, ok bool) {
	if f, failed := c.failed[chatID]; failed && now.Sub(f.at) < rosterRetryAfter {
		return groupRoster{}, f.err, true
	}
	if r, cached := c.m[chatID]; cached && maxAge > 0 && !r.FetchedAt.IsZero() && now.Sub(r.FetchedAt) < maxAge {
		return r, nil, true
	}
	return groupRoster{}, nil, false
}

// put caches a fetched roster (a success clears any failure).
func (c *rosterCache) put(chatID string, r groupRoster) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.m[chatID] = r
	delete(c.mentionHints, chatID)
	delete(c.failed, chatID)
}

// roster returns chatID's roster: the cached one when it was fetched less
// than maxAge ago, else a fresh one from WhatsApp (GetGroupInfo; concurrent
// callers share one fetch, bounded by 15 s). maxAge <= 0 always fetches.
// When we are no longer a participant the roster has SelfMember false and
// no members (cached like any other result, nil error). A failed fetch is
// not repeated for rosterRetryAfter: calls in that window return its error
// at once (maxAge <= 0 included). Errors: model.ErrInvalid (not a group
// JID), model.ErrNotFound (no such group: the cached roster is dropped),
// ctx's error (the shared fetch keeps running for the others), ErrNotReady
// / ErrClosed, or the fetch error (offline). Other failures leave the
// cached roster in place (see cachedRoster).
// Network I/O; never call it on the GTK main thread or whatsmeow's event
// goroutine.
func (b *Backend) roster(ctx context.Context, chatID string, maxAge time.Duration) (groupRoster, error) {
	j, err := parseGroupJID(chatID)
	if err != nil {
		return groupRoster{}, err
	}
	if err := ctx.Err(); err != nil {
		return groupRoster{}, err
	}
	id := j.String()
	c, s := b.rosters()
	if r, err, ok := c.fresh(id, maxAge, b.clock()); ok {
		return r, err
	}
	f := b.rosterFlight(s, c, j, maxAge, nil)
	select {
	case <-f.done:
		return f.r, f.err
	case <-ctx.Done():
		return groupRoster{}, ctx.Err()
	}
}

// cachedRoster returns chatID's last fetched roster, however old (no I/O).
func (b *Backend) cachedRoster(chatID string) (groupRoster, bool) {
	j, err := parseJID(chatID)
	if err != nil || j.Server != types.GroupServer {
		return groupRoster{}, false
	}
	c, _ := b.rosters()
	return c.get(j.ToNonAD().String())
}

// refreshRosterAsync fetches chatID's roster in the background (joining a
// fetch already in flight: at most one per chat, bounded by 15 s) and
// calls then (optional) with it on success, on the fetching goroutine
// (not the event goroutine; it may do local I/O and publish). It does
// nothing — then is not called — when the cached roster is younger than
// rosterMaxAge (use cachedRoster) or a fetch failed less than
// rosterRetryAfter ago. Failures are logged at debug level. Non-group
// chats are ignored. It never blocks, so it may be called from whatsmeow's
// event goroutine.
func (b *Backend) refreshRosterAsync(chatID string, then func(groupRoster)) {
	j, err := parseGroupJID(chatID)
	if err != nil {
		return
	}
	c, s := b.rosters()
	if _, _, ok := c.fresh(j.String(), rosterMaxAge, b.clock()); ok {
		return
	}
	b.rosterFlight(s, c, j, rosterMaxAge, then)
}

// rosterFlight returns the fetch in flight for group j in session s's
// cache c, starting one when there is none; then (optional) is added to
// its success callbacks. For a caller that only waits (no then), a fetch
// that ended since it found nothing fresh is its answer: a finished flight.
func (b *Backend) rosterFlight(s *session, c *rosterCache, j types.JID, maxAge time.Duration, then func(groupRoster)) *rosterFlight {
	id := j.String()
	now := b.clock()
	c.mu.Lock()
	f, ok := c.flights[id]
	if !ok {
		if r, err, fresh := c.freshLocked(id, maxAge, now); fresh && then == nil {
			c.mu.Unlock()
			f = &rosterFlight{done: make(chan struct{}), r: r, err: err}
			close(f.done)
			return f
		}
		f = &rosterFlight{done: make(chan struct{})}
		c.flights[id] = f
	}
	if then != nil {
		f.thens = append(f.thens, then)
	}
	c.mu.Unlock()
	if ok {
		return f
	}
	b.taskMu.Lock()
	if b.closing {
		b.taskMu.Unlock()
		b.finishRoster(c, id, f, groupRoster{}, ErrClosed)
		return f
	}
	b.tasks.Add(1) // Close waits for the fetch before closing the stores
	b.taskMu.Unlock()
	go func() {
		defer b.tasks.Done()
		r, err := b.fetchRoster(s, j)
		b.finishRoster(c, id, f, r, err)
	}()
	return f
}

// fetchRoster fetches group j's roster within session s's lifetime (a
// logout or Close cancels it), bounded by rosterFetchTimeout. It takes no
// session lock: a caller holding one (a background task) may wait for it.
func (b *Backend) fetchRoster(s *session, j types.JID) (groupRoster, error) {
	base := b.ctx
	if s != nil && s.ctx != nil {
		base = s.ctx
	}
	if base == nil {
		base = context.Background()
	}
	ctx, cancel := context.WithTimeout(base, rosterFetchTimeout)
	defer cancel()
	snap := joinedOf(s).snapshot()
	gi, err := b.fetchGroupInfo(ctx, j)
	id := j.String()
	switch {
	case err == nil:
		// The same fetch answers M5's group details (admin checks).
		info := b.groupInfoFrom(gi)
		info.JID = id
		joinedOf(s).reconcileMembership(id, &info, snap)
		if b.cur() == s {
			b.storeGroupMeta(id, gi, false) // community links for the send guard
		}
		b.cacheGroup(adminsOf(s), id, gi, info) // admin keys + disappearing timer too
		return rosterOf(gi, info, b.clock()), nil
	case errors.Is(err, whatsmeow.ErrNotInGroup):
		b.markGroupLeftSince(s, id, snap)
		return groupRoster{LIDUsers: map[string]string{}, FetchedAt: b.clock(), pnLID: map[string]string{}}, nil
	case errors.Is(err, whatsmeow.ErrGroupNotFound):
		return groupRoster{}, fmt.Errorf("%w: group %s", model.ErrNotFound, j)
	}
	return groupRoster{}, err
}

// finishRoster ends flight f with (r, err): a success is cached; a
// failure starts the retry backoff (not for cancellations and Close) and
// "no such group" drops the cached roster; the waiters are released and
// the success callbacks run (panics contained).
func (b *Backend) finishRoster(c *rosterCache, id string, f *rosterFlight, r groupRoster, err error) {
	c.mu.Lock()
	switch {
	case err == nil:
		c.m[id] = r
		delete(c.mentionHints, id)
		delete(c.failed, id)
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded) && b.ctxDone(),
		errors.Is(err, ErrClosed), errors.Is(err, errSessionEnded):
		// the session or backend ended: nothing to remember
	default:
		if errors.Is(err, model.ErrNotFound) {
			delete(c.mentionHints, id)
			delete(c.m, id)
		}
		c.failed[id] = rosterFailure{at: b.clock(), err: err}
	}
	delete(c.flights, id)
	thens := f.thens
	f.r, f.err, f.thens = r, err, nil
	c.mu.Unlock()
	close(f.done)
	if err != nil {
		b.log.Debugf("roster %s: %v", id, err)
		return
	}
	for i, then := range thens {
		b.guard("roster callback", i, func() { then(r) })
	}
}

// ctxDone reports whether the backend's lifetime context ended (Close).
func (b *Backend) ctxDone() bool { return b.ctx != nil && b.ctx.Err() != nil }

// warmRoster caches group gi (fetched elsewhere, e.g. GroupDetails) as
// chatID's roster of the current session, with info its converted details.
func (b *Backend) warmRoster(chatID string, gi *types.GroupInfo, info model.GroupInfo) {
	if gi == nil {
		return
	}
	c, _ := b.rosters()
	c.put(chatID, rosterOf(gi, info, b.clock()))
}

// rosterOf builds a roster from fetched group metadata gi and its
// converted details info (groupInfoFrom), as of at. Pure.
func rosterOf(gi *types.GroupInfo, info model.GroupInfo, at time.Time) groupRoster {
	r := groupRoster{
		Members:          info.Members,
		LIDUsers:         map[string]string{},
		SelfAdmin:        info.SelfIsAdmin,
		ParticipantCount: info.ParticipantCount,
		SelfMember:       info.SelfIsMember,
		LIDAddressed:     gi.AddressingMode == types.AddressingModeLID,
		FetchedAt:        at,
		pnLID:            map[string]string{},
	}
	for _, p := range gi.Participants {
		lid := p.LID
		if isLID(p.JID) {
			lid = p.JID
		}
		if lid.IsEmpty() || !isLID(lid) || lid.User == "" {
			continue
		}
		lid = lid.ToNonAD()
		r.LIDUsers[lid.User] = lid.String()
		pn := p.PhoneNumber
		if pn.IsEmpty() && p.JID.Server == types.DefaultUserServer {
			pn = p.JID
		}
		if !pn.IsEmpty() {
			r.pnLID[pn.ToNonAD().String()] = lid.String()
		}
	}
	return r
}

// keyParticipant is the participant to put in a message key for a message
// of senderJID in chatID: the sender's LID when the group is LID-addressed
// (per the cached roster) and the LID is known — from the roster's
// participant list or the local LID store — else senderJID unchanged. No
// network I/O (the LID store is local).
func (b *Backend) keyParticipant(chatID, senderJID string) string {
	r, ok := b.cachedRoster(chatID)
	if !ok || !r.LIDAddressed {
		return senderJID
	}
	pn, err := types.ParseJID(senderJID)
	if err != nil || pn.Server != types.DefaultUserServer {
		return senderJID
	}
	pn = pn.ToNonAD()
	if lid, ok := r.pnLID[pn.String()]; ok {
		return lid
	}
	ctx := b.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	if lid, ok := lidForPN(ctx, b.lidMap(), pn); ok {
		return lid.String()
	}
	return senderJID
}
