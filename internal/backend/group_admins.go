package backend

import (
	"slices"
	"sync"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// adminCacheKey keys the per-session adminCache (sessionValue).
type adminCacheKey struct{}

// adminCache is the per-session (per-account) knowledge about groups: who
// is an admin (for admin revokes) and the last GroupDetails result (served
// without network for groupDetailsTTL). It lives in the session's values,
// so a Logout or remote logout drops it with the session's stores and the
// next account starts empty. Safe for concurrent use.
type adminCache struct {
	mu      sync.Mutex
	groups  map[string]*adminEntry   // chat JID -> admin knowledge
	infos   map[string]cachedDetails // chat JID -> last GroupDetails result
	pending map[string]bool          // chat\x00target: deferred admin revoke checks claimed
}

// adminEntry is what is known about one group's admins. full: the whole
// participant list was seen (setFromInfo), so a JID that is not listed is
// known not to be an admin; otherwise only the listed JIDs are known.
type adminEntry struct {
	admins     map[string]bool // canonical JID -> is admin (false = known non-admin)
	full       bool
	selfMember bool
	selfAdmin  bool
}

// cachedDetails is a GroupDetails result; at is zero once invalidated (the
// value is then only served as a stale fallback while offline).
type cachedDetails struct {
	info model.GroupInfo
	at   time.Time
}

func newAdminCache() *adminCache {
	return &adminCache{groups: map[string]*adminEntry{}, infos: map[string]cachedDetails{}, pending: map[string]bool{}}
}

// adminsOf is the admin cache of session s. Before the first session (or
// for a nil s) it is a fresh cache that is not kept.
func adminsOf(s *session) *adminCache {
	if s == nil || s == noSession {
		return newAdminCache()
	}
	return sessionValue(s, adminCacheKey{}, newAdminCache)
}

// admins is the admin cache of the current session.
func (b *Backend) admins() *adminCache { return adminsOf(b.cur()) }

// cloneGroupInfo copies info so the cache never shares its Members slice.
func cloneGroupInfo(info model.GroupInfo) model.GroupInfo {
	info.Members = slices.Clone(info.Members)
	return info
}

// setFromInfo records a full participant list (and the details) of chatID
// as seen at at.
func (c *adminCache) setFromInfo(chatID string, info model.GroupInfo, at time.Time) {
	e := &adminEntry{admins: make(map[string]bool, len(info.Members)), full: true,
		selfMember: info.SelfIsMember, selfAdmin: info.SelfIsAdmin}
	for _, m := range info.Members {
		e.admins[m.JID] = m.IsAdmin || m.IsSuperAdmin
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.groups[chatID] = e
	c.infos[chatID] = cachedDetails{info: cloneGroupInfo(info), at: at}
}

// isAdmin reports whether jid is an admin of chatID; known is false when
// the cache cannot tell.
func (c *adminCache) isAdmin(chatID, jid string) (admin, known bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.groups[chatID]
	if e == nil || jid == "" {
		return false, false
	}
	if a, ok := e.admins[jid]; ok {
		return a, true
	}
	return false, e.full
}

// selfState reports our own membership and admin rights in chatID; known
// is false when nothing is cached.
func (c *adminCache) selfState(chatID string) (member, admin, known bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.groups[chatID]
	if e == nil {
		return false, false, false
	}
	return e.selfMember, e.selfAdmin, true
}

// applyChange applies a participant change notification. self lists our
// own JIDs (phone number and LID): self in leave means we are no longer a
// member; promote/demote of self updates our admin rights.
func (c *adminCache) applyChange(chatID string, promote, demote, join, leave []string, self ...string) {
	isSelf := func(j string) bool { return j != "" && slices.Contains(self, j) }
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.groups[chatID]
	if e == nil {
		e = &adminEntry{admins: map[string]bool{}}
		c.groups[chatID] = e
	}
	for _, j := range join {
		if _, ok := e.admins[j]; !ok {
			e.admins[j] = false
		}
		if isSelf(j) {
			e.selfMember = true
		}
	}
	for _, j := range promote {
		e.admins[j] = true
		if isSelf(j) {
			e.selfAdmin, e.selfMember = true, true
		}
	}
	for _, j := range demote {
		e.admins[j] = false
		if isSelf(j) {
			e.selfAdmin = false
		}
	}
	for _, j := range leave {
		e.admins[j] = false
		if isSelf(j) {
			e.selfMember, e.selfAdmin = false, false
		}
	}
}

// details returns the cached GroupDetails of chatID when it was stored
// less than groupDetailsTTL before now and not invalidated since.
func (c *adminCache) details(chatID string, now time.Time) (model.GroupInfo, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	d, ok := c.infos[chatID]
	if !ok || d.at.IsZero() || now.Sub(d.at) >= groupDetailsTTL || now.Before(d.at) {
		return model.GroupInfo{}, false
	}
	return cloneGroupInfo(d.info), true
}

// stale returns the last cached GroupDetails of chatID, fresh or not.
func (c *adminCache) stale(chatID string) (model.GroupInfo, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	d, ok := c.infos[chatID]
	return cloneGroupInfo(d.info), ok
}

// invalidate makes the next GroupDetails of chatID fetch again (the old
// value stays as an offline fallback).
func (c *adminCache) invalidate(chatID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if d, ok := c.infos[chatID]; ok {
		d.at = time.Time{}
		c.infos[chatID] = d
	}
}

// update changes the cached details of chatID with f and stores them as
// fresh at at; base is used when nothing is cached. It returns the new
// value.
func (c *adminCache) update(chatID string, base model.GroupInfo, at time.Time, f func(*model.GroupInfo)) model.GroupInfo {
	c.mu.Lock()
	defer c.mu.Unlock()
	info := base
	if d, ok := c.infos[chatID]; ok {
		info = d.info
	}
	info = cloneGroupInfo(info)
	f(&info)
	c.infos[chatID] = cachedDetails{info: info, at: at}
	if e := c.groups[chatID]; e != nil {
		e.selfMember, e.selfAdmin = info.SelfIsMember, info.SelfIsAdmin
	} else {
		c.groups[chatID] = &adminEntry{admins: map[string]bool{}, selfMember: info.SelfIsMember, selfAdmin: info.SelfIsAdmin}
	}
	return cloneGroupInfo(info)
}

// claim marks a deferred revoke check for (chatID, target) as started; it
// reports false when one was already claimed.
func (c *adminCache) claim(chatID, target string) bool {
	k := chatID + "\x00" + target
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pending[k] {
		return false
	}
	c.pending[k] = true
	return true
}

// release forgets a claim so a later revoke of the same target may check
// again (the check could not decide).
func (c *adminCache) release(chatID, target string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.pending, chatID+"\x00"+target)
}
