package backend

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/settings"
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

// privacyFromPhoneTimeout bounds reading the client's privacy settings
// (a cache hit is instant; a missing cache fetches from the server).
var privacyFromPhoneTimeout = 5 * time.Second

func init() { registerEventHook(privacyEventHook) }

// privacyWork is the backend's privacy background state: the pending retry
// timer of the post-connect sync, and the serialised handling of the
// phone's changes (one worker; changes arriving meanwhile coalesce into
// one more pass, which reads the newest values).
type privacyWork struct {
	mu      sync.Mutex
	timer   *time.Timer
	running bool // a phone-change pass runs
	dirty   bool // another change arrived during it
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
// block unknown). Handling runs off whatsmeow's event goroutine (it waits
// for settingsSvcMu, which a save holds across server round trips that
// goroutine must stay free to answer) and is serialised: one pass at a
// time, later changes coalesce into one more pass.
func privacyEventHook(b *Backend, _ *session, evt any) {
	v, ok := evt.(*events.PrivacySettings)
	if !ok || (!v.ReadReceiptsChanged && !v.MessagesChanged) {
		return
	}
	b.notePrivacyChange()
}

func (b *Backend) notePrivacyChange() {
	w := &b.privacy
	w.mu.Lock()
	if w.running {
		w.dirty = true
		w.mu.Unlock()
		return
	}
	w.running = true
	w.mu.Unlock()
	if !b.startBackground(b.runPrivacyChanges) {
		w.mu.Lock()
		w.running = false
		w.mu.Unlock()
	}
}

// runPrivacyChanges applies the client's current privacy settings until no
// change arrived during a pass.
func (b *Backend) runPrivacyChanges() {
	w := &b.privacy
	for {
		b.applyClientPrivacy()
		w.mu.Lock()
		if !w.dirty {
			w.running = false
			w.mu.Unlock()
			return
		}
		w.dirty = false
		w.mu.Unlock()
	}
}

// applyClientPrivacy reads the client's privacy settings (its cache, which
// whatsmeow updates before announcing a change) under settingsSvcMu and
// stores the read-receipt and block-unknown values it reports with a
// recognised value: read receipts when they differ or are not stored yet,
// block unknown when it differs. EventSettingsChanged follows a change.
func (b *Backend) applyClientPrivacy() {
	settingsSvcMu.Lock()
	defer settingsSvcMu.Unlock()
	pc, err := b.privacyClientOf()
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(b.ctx, privacyFromPhoneTimeout)
	defer cancel()
	cached, err := pc.TryFetchPrivacySettings(ctx, false)
	if err != nil || cached == nil {
		if err != nil {
			b.log.Warnf("settings: read the privacy settings after a change: %v", err)
		}
		return
	}
	p := *cached // whatsmeow hands out its cache pointer
	cur := b.localSettings()
	rrOn, rrOK := privacyReadReceipts(p.ReadReceipts)
	buOn, buOK := privacyBlockUnknown(p.Messages)
	rrOK = rrOK && (!readReceiptsStored() || cur.ReadReceipts != rrOn)
	buOK = buOK && cur.BlockUnknown != buOn
	if !rrOK && !buOK {
		return
	}
	if err := settings.Update(func(m map[string]any) {
		if rrOK {
			m[keyReadReceipts] = rrOn
		}
		if buOK {
			m[keyBlockUnknown] = buOn
		}
	}); err != nil {
		b.log.Warnf("settings: store the phone's privacy change: %v", err)
		return
	}
	if next := b.localSettings(); privacyOf(next) != privacyOf(cur) {
		b.publishSettings(next)
	}
}
