package backend

import (
	"context"
	"sync"

	"go.mau.fi/whatsmeow/appstate"
)

// Chat pin, archive and mute changes are local first: the store and the UI
// change at once, then the app-state patch syncs the change to the other
// devices. A patch that cannot be sent (offline, or WhatsApp refused it)
// stays queued for this session and is resent after the next Connected, so
// the local state and the phone do not silently drift apart. Only the
// newest patch per chat and field is kept.

// queuedPatch is one app-state change waiting to be sent.
type queuedPatch struct {
	key     string // field + chat: a newer change replaces an older one
	what    string // for logs
	patch   appstate.PatchInfo
	reapply func() error // writes the change to the local store again
	onSent  func() error // clears a durable pending change after send
	seq     uint64
}

// appStateQueue holds unsent patches in the order they were made.
type appStateQueue struct {
	mu    sync.Mutex
	items []queuedPatch
	seq   uint64
	flush sync.Mutex // one flush at a time (a patch is never sent twice concurrently)
}

// put queues p, replacing a queued patch with the same key.
func (q *appStateQueue) put(p queuedPatch) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.seq++
	p.seq = q.seq
	kept := q.items[:0]
	for _, it := range q.items {
		if it.key != p.key {
			kept = append(kept, it)
		}
	}
	q.items = append(kept, p)
}

// snapshot copies the queue.
func (q *appStateQueue) snapshot() []queuedPatch {
	q.mu.Lock()
	defer q.mu.Unlock()
	return append([]queuedPatch(nil), q.items...)
}

// done removes p unless a newer change replaced it meanwhile.
func (q *appStateQueue) done(p queuedPatch) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for i, it := range q.items {
		if it.seq == p.seq {
			q.items = append(q.items[:i:i], q.items[i+1:]...)
			return
		}
	}
}

// len is the number of queued patches.
func (q *appStateQueue) len() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.items)
}

// reset drops every queued patch (the session ended).
func (q *appStateQueue) reset() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.items = nil
}

// syncChatState queues the patch of a local chat change and sends the
// queue at once when connected. A failed send keeps it queued and repairs
// the app-state hash chain (full resync, which re-applies queued changes
// over the server's snapshot) before trying again; offline it waits for
// the next Connected.
func (b *Backend) syncChatState(ctx context.Context, what, chatID string, patch appstate.PatchInfo, reapply func() error) {
	client, err := b.loggedIn()
	if err != nil {
		return // no paired account: nothing to sync to
	}
	b.appQ.put(queuedPatch{key: what + "|" + chatID, what: what, patch: patch, reapply: reapply})
	if !client.IsConnected() {
		b.log.Infof("%s: offline, app state sync queued until reconnect", what)
		b.log.Debugf("%s %s: queued", what, chatID)
		return
	}
	if !b.flushAppState(ctx) {
		b.startBackground(func() {
			b.resyncAppState()
			b.flushAppState(b.ctx)
		})
	}
}

// flushAppState sends the queued patches in order and reports whether the
// queue is empty afterwards. It stops at the first failure (later patches
// may depend on the same hash chain).
func (b *Backend) flushAppState(ctx context.Context) bool {
	b.appQ.flush.Lock()
	defer b.appQ.flush.Unlock()
	for _, p := range b.appQ.snapshot() {
		client, err := b.loggedIn()
		if err != nil || !client.IsConnected() {
			return false
		}
		if err := client.SendAppState(ctx, p.patch); err != nil {
			b.log.Warnf("%s: app state sync failed (kept local, queued): %v", p.what, err)
			return false
		}
		if p.onSent != nil {
			if err := p.onSent(); err != nil {
				b.log.Warnf("%s: clear pending change: %v", p.what, err)
				return false
			}
		}
		b.appQ.done(p)
	}
	return b.appQ.len() == 0
}

// reapplyQueued writes the queued (unsent) changes to the local store
// again, after a full resync replaced local state with the server's.
func (b *Backend) reapplyQueued() {
	for _, p := range b.appQ.snapshot() {
		if err := p.reapply(); err != nil {
			b.log.Warnf("%s: re-apply queued change: %v", p.what, err)
		}
	}
}

// recoverAppState runs after Connected: queued changes go out first (so
// the resync below sees them), then the full resync repairs the hash
// chain, and whatever is still queued is sent once more.
func (b *Backend) recoverAppState() {
	if b.flushAppState(b.ctx) {
		b.resyncAppState()
		return
	}
	b.resyncAppState()
	b.flushAppState(b.ctx)
}
