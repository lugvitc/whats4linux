package backend

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

var _ model.Blocker = (*Backend)(nil)

// waBlockClient is the blocklist part of *whatsmeow.Client. It is asserted
// on the session's waClient (waAdapter embeds the real client, so
// production satisfies it) instead of growing the shared waClient.
type waBlockClient interface {
	GetBlocklist(ctx context.Context, dhash string) (*types.Blocklist, error)
	UpdateBlocklist(ctx context.Context, jid types.JID, action events.BlocklistChangeAction, dhash string) (*types.Blocklist, error)
}

var _ waBlockClient = waAdapter{}

// errNoBlocklist is a blocklist query answered without a list.
var errNoBlocklist = errors.New("no blocklist in the response")

// maxBlockJIDLen bounds the JIDs accepted from the UI.
const maxBlockJIDLen = 1024

// blockClient returns c's blocklist methods, or an error wrapping
// model.ErrUnsupported when c has none.
func blockClient(c waClient) (waBlockClient, error) {
	if bc, ok := c.(waBlockClient); ok {
		return bc, nil
	}
	return nil, fmt.Errorf("%w: client has no blocklist support", model.ErrUnsupported)
}

// blockUserJID parses a user JID (phone number or LID) to block or look up;
// anything else (groups, newsletters, broadcast lists, garbage, empty or
// oversized input) is an error wrapping model.ErrInvalid.
func blockUserJID(s string) (types.JID, error) {
	if s == "" || len(s) > maxBlockJIDLen {
		return types.JID{}, fmt.Errorf("%w: user JID of %d bytes", model.ErrInvalid, len(s))
	}
	j, err := parseJID(s)
	if err != nil {
		return types.JID{}, fmt.Errorf("%w: %v", model.ErrInvalid, err)
	}
	if j.User == "" || (j.Server != types.DefaultUserServer && j.Server != types.HiddenUserServer) {
		return types.JID{}, fmt.Errorf("%w: %q is not a user JID", model.ErrInvalid, s)
	}
	return j.ToNonAD(), nil
}

// blockSet maps every known form of every blocked user in bl (the LID, the
// phone-number JID and the canonical JID of each item) to the item's
// canonical JID: the phone number when the item carries one, else the
// canonical form of its JID. The item's Active flag is not used: every
// listed item is blocked. A nil list is empty.
func blockSet(bl *types.Blocklist, canon func(types.JID) types.JID) (set map[string]string, dhash string) {
	set = map[string]string{}
	if bl == nil {
		return set, ""
	}
	for _, it := range bl.Items {
		if it.LID.IsEmpty() && it.PN.IsEmpty() {
			continue
		}
		main := it.LID
		if !it.PN.IsEmpty() {
			main = it.PN
		}
		c := canon(main).String()
		for _, j := range []types.JID{it.LID, it.PN} {
			if !j.IsEmpty() {
				set[j.ToNonAD().String()] = c
				set[canon(j).String()] = c
			}
		}
		set[c] = c
	}
	return set, bl.DHash
}

// blockChange is one user whose blocked state changed.
type blockChange struct {
	JID     string // canonical
	Blocked bool
}

// blockDiff lists the users blocked in next but not in prev (by any of
// their forms) and those blocked in prev but no longer in next, sorted by
// JID within each kind (blocks first).
func blockDiff(prev, next map[string]string) []blockChange {
	var out []blockChange
	for c, aliases := range blockAliases(next) {
		if !blockAnyKey(prev, aliases) {
			out = append(out, blockChange{JID: c, Blocked: true})
		}
	}
	var unblocked []blockChange
	for c, aliases := range blockAliases(prev) {
		if !blockAnyKey(next, aliases) {
			unblocked = append(unblocked, blockChange{JID: c})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].JID < out[j].JID })
	sort.Slice(unblocked, func(i, j int) bool { return unblocked[i].JID < unblocked[j].JID })
	return append(out, unblocked...)
}

// blockAliases inverts a block set: canonical JID → every form mapping to it.
func blockAliases(set map[string]string) map[string][]string {
	out := map[string][]string{}
	for alias, c := range set {
		out[c] = append(out[c], alias)
	}
	return out
}

func blockAnyKey(m map[string]string, keys []string) bool {
	for _, k := range keys {
		if _, ok := m[k]; ok {
			return true
		}
	}
	return false
}

// blockCache is one session's blocklist. The first lookup loads it from
// WhatsApp; later lookups are answered locally and kept current by
// SetBlocked and the blocklist hook.
type blockCache struct {
	load chan struct{} // one loader at a time (a semaphore callers can abandon)

	mu         sync.Mutex
	loaded     bool
	dhash      string            // the server's hash of set; "" = unknown
	set        map[string]string // any form of a blocked JID → canonical JID
	refetching bool              // a background refetch runs
	again      bool              // another refetch was asked for while one ran
	failedAt   time.Time         // a load before a write failed then (loadFailed); zero = none
}

func newBlockCache() *blockCache {
	return &blockCache{load: make(chan struct{}, 1), set: map[string]string{}}
}

// blockCacheKey keys the blocklist in the session values.
type blockCacheKey struct{}

// blocksOf is the blocklist cache of session s.
func blocksOf(s *session) *blockCache { return sessionValue(s, blockCacheKey{}, newBlockCache) }

// blocks is the current session's blocklist cache.
func (b *Backend) blocks() *blockCache { return blocksOf(b.cur()) }

// isLoaded reports whether the list was loaded this session.
func (c *blockCache) isLoaded() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.loaded
}

// loadFailed records that a load before a write failed at now.
func (c *blockCache) loadFailed(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.failedAt = now
}

// mayRetryLoad reports whether a write may try to load the list at now:
// no load failed (loadFailed) less than blockRetryAfter before now.
func (c *blockCache) mayRetryLoad(now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.failedAt.IsZero() || now.Sub(c.failedAt) >= blockRetryAfter || now.Before(c.failedAt)
}

// has reports whether any of forms is blocked, and its canonical JID.
func (c *blockCache) has(forms []string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return lookupBlocked(c.set, forms)
}

func lookupBlocked(set map[string]string, forms []string) (string, bool) {
	for _, f := range forms {
		if canonical, ok := set[f]; ok {
			return canonical, true
		}
	}
	return "", false
}

// blockSetState records one user's state in set: blocking adds all forms under
// canonical; unblocking removes every form of the user. It reports whether
// the state changed.
func blockSetState(set map[string]string, canonical string, forms []string, blocked bool) bool {
	cur, was := lookupBlocked(set, forms)
	if was == blocked {
		return false
	}
	if blocked {
		for _, f := range forms {
			set[f] = canonical
		}
		set[canonical] = canonical
		return true
	}
	for alias, c := range set {
		if c == cur {
			delete(set, alias)
		}
	}
	for _, f := range forms {
		delete(set, f)
	}
	return true
}

// replace installs a freshly fetched list and returns what changed (none
// on the first load: there was nothing to compare with).
func (c *blockCache) replace(set map[string]string, dhash string) []blockChange {
	c.mu.Lock()
	defer c.mu.Unlock()
	var changes []blockChange
	if c.loaded {
		changes = blockDiff(c.set, set)
	}
	c.set, c.dhash, c.loaded = set, dhash, true
	return changes
}

// forms lists the keys under which j may be recorded: its own form, its
// canonical form and, for a phone number, its LID.
func (b *Backend) blockForms(j types.JID) (canonical string, forms []string) {
	c := b.canon(j)
	forms = []string{j.ToNonAD().String(), c.String()}
	if lid, ok := lidForPN(b.ctx, b.lidMap(), c); ok {
		forms = append(forms, lid.String())
	}
	return c.String(), forms
}

// ensureBlocklist loads the session's blocklist once; concurrent first
// callers wait for a single fetch (each honouring its own ctx). Offline
// before the first load is an error wrapping ErrNotReady.
func (b *Backend) ensureBlocklist(ctx context.Context, c *blockCache, client waClient) error {
	if c.isLoaded() {
		return nil
	}
	select {
	case c.load <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-c.load }()
	if c.isLoaded() {
		return nil
	}
	if !connected(client) {
		return fmt.Errorf("%w: offline, blocklist not loaded", ErrNotReady)
	}
	bc, err := blockClient(client)
	if err != nil {
		return err
	}
	list, err := bc.GetBlocklist(ctx, "")
	if err == nil && list == nil {
		err = errNoBlocklist
	}
	if err != nil {
		return fmt.Errorf("backend: get blocklist: %w", err)
	}
	set, dhash := blockSet(list, b.canon)
	b.publishBlockChanges(c.replace(set, dhash))
	return nil
}

func (b *Backend) publishBlockChanges(changes []blockChange) {
	for _, ch := range changes {
		b.publish(model.Event{Type: model.EventBlockChanged, JID: ch.JID, Enabled: ch.Blocked})
	}
}

// IsBlocked reports whether the user jid (phone number or LID) is blocked.
// The first call of a session fetches the blocklist from WhatsApp; later
// calls answer from memory. Errors: model.ErrInvalid for non-user JIDs,
// ErrNotReady when offline before the first load, ErrClosed, context
// errors and network errors. Network I/O; never call it on the GTK main
// thread.
func (b *Backend) IsBlocked(ctx context.Context, jid string) (bool, error) {
	ctx, done, err := b.op(ctx)
	if err != nil {
		return false, err
	}
	defer done()
	j, err := blockUserJID(jid)
	if err != nil {
		return false, err
	}
	client, err := b.loggedIn()
	c := b.blocks()
	if err != nil && !c.isLoaded() {
		return false, err
	}
	if err := b.ensureBlocklist(ctx, c, client); err != nil {
		return false, err
	}
	_, forms := b.blockForms(j)
	_, blocked := c.has(forms)
	return blocked, nil
}

// SetBlocked blocks or unblocks the user jid (phone number or LID). It is a
// no-op success, without network or event, when the user already is in
// that state. On success the list WhatsApp returns replaces the cache and
// EventBlockChanged{JID: canonical JID, Enabled: blocked} is published for
// every user whose state changed. Errors: model.ErrInvalid (non-user JID,
// our own JID), model.ErrUnsupported (client without blocklist support),
// ErrNotReady/ErrClosed, context and network errors; on error the cache is
// unchanged and nothing is published. Network I/O; never call it on the
// GTK main thread.
func (b *Backend) SetBlocked(ctx context.Context, jid string, blocked bool) error {
	ctx, done, err := b.op(ctx)
	if err != nil {
		return err
	}
	defer done()
	j, err := blockUserJID(jid)
	if err != nil {
		return err
	}
	client, err := b.loggedIn()
	if err != nil {
		return err
	}
	canonical, forms := b.blockForms(j)
	if b.isSelf(client, canonical, forms) {
		return fmt.Errorf("%w: cannot block yourself", model.ErrInvalid)
	}
	bc, err := blockClient(client)
	if err != nil {
		return err
	}
	c := b.blocks()
	if err := b.ensureBlocklist(ctx, c, client); err != nil {
		return err
	}
	if _, now := c.has(forms); now == blocked {
		return nil
	}
	action := events.BlocklistChangeActionUnblock
	if blocked {
		action = events.BlocklistChangeActionBlock
	}
	c.mu.Lock()
	dhash := c.dhash
	c.mu.Unlock()
	list, err := bc.UpdateBlocklist(ctx, b.canon(j), action, dhash)
	if err != nil {
		return fmt.Errorf("backend: update blocklist: %w", err)
	}
	changes := c.applyUpdate(list, b.canon, canonical, forms, blocked)
	b.publishBlockChanges(changes)
	for _, ch := range changes {
		text := "You unblocked this contact"
		if ch.Blocked {
			text = "You blocked this contact"
		}
		b.groupNotice(ch.JID, "block", b.ownJID(), b.serverNow(), text)
	}
	return nil
}

// applyUpdate installs the list UpdateBlocklist returned (nil = the server
// did not send one: only the requested change is applied and the hash is
// forgotten), making sure the requested change is in it, and returns what
// changed.
func (c *blockCache) applyUpdate(list *types.Blocklist, canon func(types.JID) types.JID, canonical string, forms []string, blocked bool) []blockChange {
	c.mu.Lock()
	defer c.mu.Unlock()
	next := make(map[string]string, len(c.set)+len(forms))
	dhash := ""
	if list != nil {
		next, dhash = blockSet(list, canon)
	} else {
		for k, v := range c.set {
			next[k] = v
		}
	}
	blockSetState(next, canonical, forms, blocked)
	changes := blockDiff(c.set, next)
	c.set, c.dhash = next, dhash
	return changes
}

// isSelf reports whether canonical or forms name our own account.
func (b *Backend) isSelf(client waClient, canonical string, forms []string) bool {
	dev := client.DeviceStore()
	var own []string
	if dev.ID != nil {
		own = append(own, b.canon(*dev.ID).String(), dev.ID.ToNonAD().String())
	}
	if !dev.LID.IsEmpty() {
		own = append(own, dev.LID.ToNonAD().String(), b.canon(dev.LID).String())
	}
	for _, o := range own {
		if o == canonical {
			return true
		}
		for _, f := range forms {
			if o == f {
				return true
			}
		}
	}
	return false
}
