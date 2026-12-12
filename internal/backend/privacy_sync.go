package backend

import (
	"time"

	"github.com/lugvitc/whats4linux/internal/settings"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// Receipts fail closed while app_settings.json holds no read-receipt value
// (readReceiptsKnownOn). The value comes from the server: LoadSettings
// after every connect, retried with backoff while it is still unknown
// within that connection, and the phone's own changes (events.PrivacySettings)
// as they happen.

// privacySyncDelays are the waits between the post-connect syncs while the
// read-receipt setting is unknown; after the last one privacySyncEvery.
// Tests shorten them.
var (
	privacySyncDelays = []time.Duration{5 * time.Second, 30 * time.Second, 2 * time.Minute}
	privacySyncEvery  = 10 * time.Minute
)

func init() { registerEventHook(privacyEventHook) }

// startPrivacySync syncs the privacy settings for a new connection
// (onConnected). Earlier connections' retries stop.
func (b *Backend) startPrivacySync() {
	b.privacySyncAttempt(b.privacySyncGen.Add(1), 0)
}

// privacySyncAttempt is attempt n of connection gen: a LoadSettings, then,
// while the read-receipt value is still unknown and the connection is the
// same and up, the next attempt after its delay. Each attempt is a
// background task (Close waits for it; a closed or logged-out backend
// starts none); the waits are timers, so nothing holds the session.
func (b *Backend) privacySyncAttempt(gen uint64, n int) {
	b.startBackground(func() {
		if b.privacySyncGen.Load() != gen || !connected(b.client()) {
			return
		}
		_, _ = b.LoadSettings(b.ctx)
		if readReceiptsStored() || b.privacySyncGen.Load() != gen || !connected(b.client()) {
			return
		}
		d := privacySyncEvery
		if n < len(privacySyncDelays) {
			d = privacySyncDelays[n]
		}
		time.AfterFunc(d, func() { b.privacySyncAttempt(gen, n+1) })
	})
}

// privacyEventHook takes the phone's privacy changes. The work runs as a
// background task: it waits for settingsSvcMu, which a save holds across
// server round trips that whatsmeow's event goroutine must stay free to
// answer.
func privacyEventHook(b *Backend, _ *session, evt any) {
	v, ok := evt.(*events.PrivacySettings)
	if !ok || (!v.ReadReceiptsChanged && !v.MessagesChanged) {
		return
	}
	p, rr, msgs := v.NewSettings, v.ReadReceiptsChanged, v.MessagesChanged
	b.startBackground(func() { b.applyServerPrivacy(p, rr, msgs) })
}

// applyServerPrivacy stores the server's read-receipt (when rr) and
// block-unknown (when msgs) values that it reports with a recognised
// value, and publishes EventSettingsChanged when one changed.
func (b *Backend) applyServerPrivacy(p types.PrivacySettings, rr, msgs bool) {
	settingsSvcMu.Lock()
	defer settingsSvcMu.Unlock()
	cur := b.localSettings()
	rrStored := readReceiptsStored()
	rrOn, rrOK := privacyReadReceipts(p.ReadReceipts)
	buOn, buOK := privacyBlockUnknown(p.Messages)
	rrOK = rr && rrOK && (!rrStored || cur.ReadReceipts != rrOn)
	buOK = msgs && buOK && cur.BlockUnknown != buOn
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
