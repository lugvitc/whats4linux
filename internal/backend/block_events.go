package backend

import (
	"context"
	"time"

	"go.mau.fi/whatsmeow/types/events"
)

func init() { registerEventHook(blocklistHook) }

// blocklistRefetchTimeout bounds one background blocklist refetch.
const blocklistRefetchTimeout = 30 * time.Second

// blocklistHook keeps the session's blocklist cache current with blocks
// and unblocks made on other devices (*events.Blocklist). Explicit changes
// are applied and published (EventBlockChanged once per user whose state
// actually changed); a "modify" notification, or one whose previous hash
// does not match the cached hash, starts a background refetch that
// publishes the difference. Before the list was loaded this session the
// explicit changes are published as reported and the cache is left to the
// first lookup. Runs on whatsmeow's event goroutine: local work only.
func blocklistHook(b *Backend, s *session, evt any) {
	v, ok := evt.(*events.Blocklist)
	if !ok {
		return
	}
	c := blocksOf(s)
	if v.Action == events.BlocklistActionModify {
		b.refetchBlocklist(s, c)
		return
	}
	changes, mismatch := c.applyChanges(b, v)
	b.publishBlockChanges(changes)
	if c.isLoaded() {
		for _, ch := range changes {
			text := "You unblocked this contact"
			if ch.Blocked {
				text = "You blocked this contact"
			}
			b.groupNotice(ch.JID, "block", b.ownJID(), b.serverNow(), text)
		}
	}
	if mismatch {
		b.refetchBlocklist(s, c)
	}
}

// applyChanges applies the explicit changes of v and returns the actual
// ones, and whether v's previous hash shows the cache missed an update.
func (c *blockCache) applyChanges(b *Backend, v *events.Blocklist) (changes []blockChange, mismatch bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, ch := range v.Changes {
		if ch.JID.IsEmpty() {
			continue
		}
		blocked := ch.Action == events.BlocklistChangeActionBlock
		if !blocked && ch.Action != events.BlocklistChangeActionUnblock {
			continue
		}
		canonical, forms := b.blockForms(ch.JID)
		if !c.loaded {
			changes = append(changes, blockChange{JID: canonical, Blocked: blocked})
			continue
		}
		if blockSetState(c.set, canonical, forms, blocked) {
			changes = append(changes, blockChange{JID: canonical, Blocked: blocked})
		}
	}
	if !c.loaded {
		return changes, false
	}
	mismatch = v.PrevDHash != "" && c.dhash != "" && v.PrevDHash != c.dhash
	if !mismatch {
		c.dhash = v.DHash
	}
	return changes, mismatch
}

// refetchBlocklist reloads a loaded blocklist in the background and
// publishes the difference. Requests arriving while a refetch runs are
// folded into one more run after it. Nothing happens before the first load
// (the first lookup fetches a fresh list anyway).
func (b *Backend) refetchBlocklist(s *session, c *blockCache) {
	c.mu.Lock()
	if !c.loaded {
		c.mu.Unlock()
		return
	}
	if c.refetching {
		c.again = true
		c.mu.Unlock()
		return
	}
	c.refetching = true
	c.mu.Unlock()
	started := b.startBackground(func() { b.runBlocklistRefetch(s, c) })
	if !started {
		c.mu.Lock()
		c.refetching, c.again = false, false
		c.mu.Unlock()
	}
}

// runBlocklistRefetch fetches until no further refetch was asked for.
func (b *Backend) runBlocklistRefetch(s *session, c *blockCache) {
	for {
		b.blocklistRefetchOnce(s, c)
		c.mu.Lock()
		if !c.again {
			c.refetching = false
			c.mu.Unlock()
			return
		}
		c.again = false
		c.mu.Unlock()
	}
}

func (b *Backend) blocklistRefetchOnce(s *session, c *blockCache) {
	if b.cur() != s {
		return
	}
	ctx, done, err := b.op(context.Background())
	if err != nil {
		return
	}
	defer done()
	ctx, cancel := context.WithTimeout(ctx, blocklistRefetchTimeout)
	defer cancel()
	bc, err := blockClient(s.wa)
	if err != nil {
		return
	}
	list, err := bc.GetBlocklist(ctx, "")
	if err == nil && list == nil {
		err = errNoBlocklist
	}
	if err != nil {
		b.log.Warnf("blocklist refetch: %v", err)
		return
	}
	set, dhash := blockSet(list, b.canon)
	b.publishBlockChanges(c.replace(set, dhash))
}
