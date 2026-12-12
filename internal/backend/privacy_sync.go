package backend

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/settings"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// Receipts fail closed while app_settings.json holds no read-receipt value
// (readReceiptsKnownOn). The value comes from the server: LoadSettings
// after every connect, retried with backoff while it is still unknown
// within that connection, and the phone's own changes (events.PrivacySettings)
// as they happen.
//
// whatsmeow's events.PrivacySettings carries only the *Changed flags (its
// NewSettings is never set): the notification handler updates the client's
// cached settings and then dispatches the event. The event is therefore
// only a trigger; the values are read from that cache
// (TryFetchPrivacySettings(ctx, false): no network once cached).

// privacySyncDelays are the waits between the post-connect syncs while the
// read-receipt setting is unknown; after the last one privacySyncEvery, at
// most privacySyncMax attempts per connection (a server that never reports
// a usable value, or a client without privacy settings, is not polled
// forever). Tests shorten them.
var (
	privacySyncDelays = []time.Duration{5 * time.Second, 30 * time.Second, 2 * time.Minute}
	privacySyncEvery  = 10 * time.Minute
	privacySyncMax    = 12
)

func init() { registerEventHook(privacyEventHook) }

// privacyWork is the backend's privacy background state: the pending retry
// timer of the post-connect sync, and the serialised handling of the
// phone's changes (one worker per epoch; changes arriving meanwhile replace
// the pending snapshot and make the worker run once more, so the newest
// wins). stopPrivacySync starts a new epoch: an older worker stops and
// never writes.
type privacyWork struct {
	mu      sync.Mutex
	timer   *time.Timer
	running bool                   // a worker of this epoch runs (or is starting)
	dirty   bool                   // a change arrived during its pass
	epoch   uint64                 // bumps on stop (logout, Close)
	latest  *types.PrivacySettings // the newest phone change not applied yet
	latestS uint64                 // saveGen when latest was captured
	saveGen uint64                 // bumps when a save changed privacy on the server
}

// noteSave records that a save changed (or tried to change) the server's
// privacy settings: a phone change captured before is older than it.
func (w *privacyWork) noteSave() {
	w.mu.Lock()
	w.saveGen++
	w.mu.Unlock()
}

// startPrivacySync syncs the privacy settings for a new connection
// (onConnected). Earlier connections' retries stop.
func (b *Backend) startPrivacySync() {
	b.stopPrivacyTimer()
	b.privacySyncAttempt(b.privacySyncGen.Add(1), 0)
}

// stopPrivacySync stops the retries (Close, logout): the pending timer is
// stopped so it does not keep the Backend alive, and a running attempt
// sees a newer generation.
func (b *Backend) stopPrivacySync() {
	b.privacySyncGen.Add(1)
	b.stopPrivacyTimer()
	w := &b.privacy
	w.mu.Lock()
	w.epoch++
	w.running, w.dirty, w.latest = false, false, nil
	w.mu.Unlock()
}

func (b *Backend) stopPrivacyTimer() {
	b.privacy.mu.Lock()
	defer b.privacy.mu.Unlock()
	if b.privacy.timer != nil {
		b.privacy.timer.Stop()
		b.privacy.timer = nil
	}
}

// privacySyncAttempt is attempt n of connection gen: a LoadSettings, then,
// while the read-receipt value is still unknown and the connection is the
// same and up, the next attempt after its delay (at most privacySyncMax
// attempts). Each attempt is a background task (Close waits for it; a
// closed or logged-out backend starts none); the waits are timers, so
// nothing holds the session.
func (b *Backend) privacySyncAttempt(gen uint64, n int) {
	b.startBackground(func() {
		if b.privacySyncGen.Load() != gen || !connected(b.client()) {
			return
		}
		_, _ = b.LoadSettings(b.ctx)
		if readReceiptsStored() || n+1 >= privacySyncMax || b.privacySyncGen.Load() != gen || !connected(b.client()) {
			return
		}
		if _, err := b.privacyClientOf(); errors.Is(err, model.ErrUnsupported) {
			return // a client without privacy settings never reports one
		}
		d := privacySyncEvery
		if n < len(privacySyncDelays) {
			d = privacySyncDelays[n]
		}
		b.privacy.mu.Lock()
		defer b.privacy.mu.Unlock()
		if b.privacySyncGen.Load() != gen {
			return // stopped meanwhile
		}
		b.privacy.timer = time.AfterFunc(d, func() { b.privacySyncAttempt(gen, n+1) })
	})
}

// privacyEventHook takes the phone's privacy changes (read receipts or
// block unknown). whatsmeow's events.PrivacySettings carries only Changed
// flags; the values are copied here from the client's cache (see
// snapshotClientPrivacy), then applied by the worker (notePrivacyChange).
func privacyEventHook(b *Backend, _ *session, evt any) {
	v, ok := evt.(*events.PrivacySettings)
	if !ok || (!v.ReadReceiptsChanged && !v.MessagesChanged) {
		return
	}
	if p, ok := b.snapshotClientPrivacy(); ok {
		b.notePrivacyChange(p)
		return
	}
	// The change is not lost: the server's values are read instead (a
	// fresh fetch; nothing races whatsmeow's cache there).
	b.startBackground(func() { _, _ = b.LoadSettings(b.ctx) })
}

// privacyBeforeWrite runs (tests only) in applyPhonePrivacy between the
// epoch check and the write, with privacy.mu held.
var privacyBeforeWrite func()

// forgetAccountPrivacy removes the logged-out account's read-receipt value
// from app_settings.json (the file outlives accounts), so the next
// account's receipts fail closed until its own value is known (the sync
// after connect). Called by resetSession after stopPrivacySync and after
// the session ended: it waits on settingsSvcMu for an in-flight
// LoadSettings or save of the old session, and later ones find the
// session ended and write nothing; an old privacy worker cannot write any
// more either (stopPrivacySync).
func (b *Backend) forgetAccountPrivacy() {
	settingsSvcMu.Lock()
	defer settingsSvcMu.Unlock()
	if _, ok := settings.Snapshot()[keyReadReceipts]; !ok {
		return
	}
	if err := settings.Update(func(m map[string]any) { delete(m, keyReadReceipts) }); err != nil {
		b.log.Warnf("settings: forget the logged-out account's read receipts: %v", err)
	}
}

// privacySnapshotTimeout bounds reading the cache in the hook (it is set
// right before the event, so no network is involved).
var privacySnapshotTimeout = 2 * time.Second

// snapshotClientPrivacy copies the client's cached privacy settings. It
// must run in the event hook: whatsmeow's handlePrivacySettingsNotification
// rewrites the cached struct's fields IN PLACE (parsePrivacySettings on the
// pointer TryFetchPrivacySettings(ctx, false) returns) and then dispatches
// the event synchronously on the same goroutine, so a copy taken here cannot
// race the write of the notification that fired it. It is not fully
// race-free: whatsmeow runs account_sync notifications on their own
// goroutines (handleNotification: go handleAccountSyncNotification), so two
// notifications in quick succession can still overlap; a torn read only
// yields an unrecognised value, which applyPhonePrivacy skips, and the next
// change or reconnect sync heals it. It never decides what is sent: receipt
// types are passed explicitly. No other whatsmeow code writes through the
// cached pointer (SetPrivacySetting and a fresh TryFetchPrivacySettings
// build a new struct and swap the pointer). A copy taken anywhere else would
// race more: even a fresh fetch (ignoreCache) returns the struct it stores
// as the new cache, which the next notification rewrites in place.
func (b *Backend) snapshotClientPrivacy() (types.PrivacySettings, bool) {
	pc, err := b.privacyClientOf()
	if err != nil {
		return types.PrivacySettings{}, false
	}
	ctx, cancel := context.WithTimeout(b.ctx, privacySnapshotTimeout)
	defer cancel()
	p, err := pc.TryFetchPrivacySettings(ctx, false)
	if err != nil || p == nil {
		if err != nil {
			b.log.Warnf("settings: read the privacy settings after a change: %v", err)
		}
		return types.PrivacySettings{}, false
	}
	return *p, true
}

// notePrivacyChange queues snapshot p (the newest wins) and makes sure one
// worker of the current epoch applies it: it starts one unless one runs,
// in which case that worker runs once more. A worker that cannot start, or
// whose session ended before it ran, gives the slot back, so a later change
// starts a new one.
func (b *Backend) notePrivacyChange(p types.PrivacySettings) {
	w := &b.privacy
	w.mu.Lock()
	w.latest, w.latestS = &p, w.saveGen
	if w.running {
		w.dirty = true
		w.mu.Unlock()
		return
	}
	w.running = true
	epoch := w.epoch
	w.mu.Unlock()
	gone := func() { b.privacyWorkerGone(epoch) }
	if !b.startBackgroundElse(func() { b.runPrivacyChanges(epoch) }, gone) {
		gone()
	}
}

// privacyWorkerGone frees the worker slot of epoch (a worker that never ran).
func (b *Backend) privacyWorkerGone(epoch uint64) {
	w := &b.privacy
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.epoch == epoch {
		w.running, w.dirty = false, false
	}
}

// runPrivacyChanges applies the queued snapshot until none is left; it
// stops at once when its epoch ended.
func (b *Backend) runPrivacyChanges(epoch uint64) {
	w := &b.privacy
	for {
		w.mu.Lock()
		if w.epoch != epoch {
			w.mu.Unlock()
			return
		}
		p, gen := w.latest, w.latestS
		w.latest, w.dirty = nil, false
		w.mu.Unlock()
		if p != nil && b.applyPhonePrivacy(epoch, *p, gen) {
			// A save changed privacy after this was captured: our order
			// is unknown, so the server decides.
			_, _ = b.LoadSettings(b.ctx)
		}
		w.mu.Lock()
		if w.epoch != epoch {
			w.mu.Unlock()
			return
		}
		if !w.dirty && w.latest == nil {
			w.running = false
			w.mu.Unlock()
			return
		}
		w.mu.Unlock()
	}
}

// applyPhonePrivacy stores, under settingsSvcMu, the read-receipt and
// block-unknown values of snapshot p (captured at saveGen gen) that it
// reports with a recognised value: read receipts when they differ or are
// not stored yet, block unknown when it differs; EventSettingsChanged
// follows a change. It writes nothing when its epoch ended, and reports
// reconcile (nothing written) when a save changed privacy since p was
// captured.
//
// The epoch and save checks and the write happen under privacy.mu, which
// stopPrivacySync also takes: once a logout's stop returned, no worker of
// the old account can still write its values.
func (b *Backend) applyPhonePrivacy(epoch uint64, p types.PrivacySettings, gen uint64) (reconcile bool) {
	settingsSvcMu.Lock()
	defer settingsSvcMu.Unlock()
	cur := b.localSettings()
	rrOn, rrOK := privacyReadReceipts(p.ReadReceipts)
	buOn, buOK := privacyBlockUnknown(p.Messages)
	rrOK = rrOK && (!readReceiptsStored() || cur.ReadReceipts != rrOn)
	buOK = buOK && cur.BlockUnknown != buOn
	w := &b.privacy
	w.mu.Lock()
	stale, saved := w.epoch != epoch, w.saveGen != gen
	if stale || saved || (!rrOK && !buOK) {
		w.mu.Unlock()
		return saved && !stale
	}
	if privacyBeforeWrite != nil {
		privacyBeforeWrite()
	}
	err := settings.Update(func(m map[string]any) {
		if rrOK {
			m[keyReadReceipts] = rrOn
		}
		if buOK {
			m[keyBlockUnknown] = buOn
		}
	})
	w.mu.Unlock()
	if err != nil {
		b.log.Warnf("settings: store the phone's privacy change: %v", err)
		return false
	}
	if next := b.localSettings(); privacyOf(next) != privacyOf(cur) {
		b.publishSettings(next)
	}
	return false
}
