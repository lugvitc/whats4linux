package backend

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/types"
)

var _ model.ContactInfoService = (*Backend)(nil)

// aboutTTL is how long a fetched About text (and verified business name)
// is reused before ContactDetails asks WhatsApp again.
const aboutTTL = 10 * time.Minute

// aboutCacheKey keys the per-session aboutCache (sessionValue).
type aboutCacheKey struct{}

// aboutCache holds fetched profile extras per canonical JID.
type aboutCache struct {
	mu sync.Mutex
	m  map[string]aboutEntry
}

type aboutEntry struct {
	about     string
	rawText   string    // text without the optional emoji on a local update
	expiresAt time.Time // only known for our own timed updates
	verified  bool      // has a verified business name
	at        time.Time
}

func (c *aboutCache) get(jid string, now time.Time) (aboutEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.m[jid]
	if !ok || now.Sub(e.at) >= aboutTTL || now.Before(e.at) || (!e.expiresAt.IsZero() && !now.Before(e.expiresAt)) {
		return aboutEntry{}, false
	}
	return e, true
}

func (c *aboutCache) put(jid string, e aboutEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.m[jid] = e
}

func (b *Backend) abouts() *aboutCache {
	fresh := func() *aboutCache { return &aboutCache{m: map[string]aboutEntry{}} }
	s := b.cur()
	if s == nil || s == noSession {
		return fresh()
	}
	return sessionValue(s, aboutCacheKey{}, fresh)
}

// blockerOf returns b's model.Blocker when it implements one (the B2
// capability); a variable so tests can substitute one.
var blockerOf = func(b *Backend) (model.Blocker, bool) {
	bl, ok := any(b).(model.Blocker)
	return bl, ok
}

// parseUserJID validates a user JID from the UI (phone number or LID);
// errors wrap model.ErrInvalid.
func parseUserJID(s string) (types.JID, error) {
	if s == "" || len(s) > maxJIDLen {
		return types.JID{}, fmt.Errorf("%w: user JID of %d bytes", model.ErrInvalid, len(s))
	}
	j, err := parseJID(s)
	if err != nil || j.User == "" || (j.Server != types.DefaultUserServer && j.Server != types.HiddenUserServer) {
		return types.JID{}, fmt.Errorf("%w: %q is not a user JID", model.ErrInvalid, s)
	}
	return j.ToNonAD(), nil
}

// ContactDetails returns a user's profile for the contact info panel:
// names and phone from the local contact store, About (and a verified
// business name) from WhatsApp, cached for 10 minutes per contact (a failed
// or offline fetch leaves About "" without an error), Blocked from the
// Blocker capability (false when absent or failing) and the direct chat's
// stored disappearing timer. Errors: model.ErrInvalid for anything
// but a phone-number or LID user JID. Performs disk and network I/O; never
// call it on the GTK main thread. No events follow.
func (b *Backend) ContactDetails(ctx context.Context, jid string) (model.ContactInfo, error) {
	j, err := parseUserJID(jid)
	if err != nil {
		return model.ContactInfo{}, err
	}
	ctx, done, err := b.op(ctx)
	if err != nil {
		return model.ContactInfo{}, err
	}
	defer done()
	c := b.contactFor(j)
	info := model.ContactInfo{JID: c.JID, Phone: c.Phone, Name: c.FullName, PushName: c.PushName, IsBusiness: c.IsBusiness}
	if info.Name == "" {
		info.Name = c.FirstName
	}
	extra := b.profileExtra(ctx, b.canon(j))
	info.About, info.IsBusiness = extra.about, info.IsBusiness || extra.verified
	if bl, ok := blockerOf(b); ok {
		if blocked, err := bl.IsBlocked(ctx, info.JID); err == nil {
			info.Blocked = blocked
		}
	}
	info.DisappearingTimer = disappearingOf(true, b.storedTimer(info.JID))
	return info, ctx.Err()
}

// profileExtra returns j's About and verified-business flag, from the
// cache or WhatsApp; failures yield the zero value and are not cached.
func (b *Backend) profileExtra(ctx context.Context, j types.JID) aboutEntry {
	cache := b.abouts()
	if e, ok := cache.get(j.String(), b.clock()); ok {
		return e
	}
	client, err := b.loggedIn()
	if err != nil || !connected(client) {
		return aboutEntry{}
	}
	gc, err := groupClient(client)
	if err != nil {
		return aboutEntry{}
	}
	res, err := gc.GetUserInfo(ctx, []types.JID{j})
	if err != nil {
		b.log.Debugf("user info %s: %v", j, err)
		return aboutEntry{}
	}
	u, ok := res[j]
	if !ok && len(res) == 1 { // answered under another form of the JID
		for _, v := range res {
			u, ok = v, true
		}
	}
	if !ok {
		return aboutEntry{}
	}
	e := aboutEntry{about: validUTF8(u.Status), verified: u.VerifiedName != nil, at: b.clock()}
	cache.put(j.String(), e)
	return e
}
