package backend

import (
	"sync"
	"time"

	"go.mau.fi/whatsmeow/types/events"
)

// Disappearing timers are ordered by when their setting changed (store
// ephemeral_since): notifications carry WhatsApp's (server) time, while a
// group fetch (cacheGroup) and our own change (SetDisappearingTimer) only
// know "now". Recording those with the local clock breaks the ordering
// when the computer's clock is off: ahead, a later real change from the
// phone looks older than the fetch and is ignored until the next fetch;
// behind, an older delayed notification overwrites the fetched value.
// serverNow estimates the server's "now" instead.
//
// Samples come only from SERVER-stamped events: a message's "t" (whatsmeow
// sends none on outgoing message stanzas, so the server sets it), a
// group notification's "t" and the "t" of our own send's acknowledgement. Receipts are NOT used: their "t" is set by the
// sending client (whatsmeow's MarkRead writes the caller's local time), so
// a peer with a fast clock could push the estimate into the future.
//
// A sample is server time − local receive time. It is never above the real
// offset (the stamp precedes the delivery), so the estimate is the maximum
// of the recent samples: it errs towards a slightly older setting time,
// which lets a genuinely later notification win. The offline backlog
// delivered after connecting (stamped long before) is skipped until
// whatsmeow reports OfflineSyncCompleted (or offlineSyncMax passed), and
// samples expire after serverClockMaxAge so old ones stop dragging the
// estimate. Samples beyond ±maxClockSkew are ignored; with none the local
// clock is used.

const (
	// serverClockSamples is how many recent samples the estimate keeps.
	serverClockSamples = 32
	// serverClockMaxAge is how long a sample counts.
	serverClockMaxAge = 30 * time.Minute
	// maxClockSkew bounds a usable sample.
	maxClockSkew = 24 * time.Hour
	// offlineSyncMax bounds the backlog skip when whatsmeow never reports
	// the end of the offline sync.
	offlineSyncMax = 2 * time.Minute
)

// clockSample is one offset sample and when it was taken (local clock).
type clockSample struct {
	d  time.Duration
	at time.Time
}

// serverClock is a session's estimate of the server clock offset.
type serverClock struct {
	mu        sync.Mutex
	samples   [serverClockSamples]clockSample
	n, next   int
	syncSince time.Time // offline backlog being delivered since (zero: none)
}

type serverClockKey struct{}

func newServerClock() *serverClock { return &serverClock{} }

// startOfflineSync marks the start of the backlog delivery (a connect).
func (c *serverClock) startOfflineSync(local time.Time) {
	c.mu.Lock()
	c.syncSince = local
	c.mu.Unlock()
}

// endOfflineSync marks its end.
func (c *serverClock) endOfflineSync() {
	c.mu.Lock()
	c.syncSince = time.Time{}
	c.mu.Unlock()
}

// observe records one server-stamped event received at local time local.
func (c *serverClock) observe(server, local time.Time) { c.record(server, local, true) }

// observeAck records the server time of our own send's acknowledgement,
// received at local time local. An acknowledgement is never backlog, so it
// counts during the offline sync too.
func (c *serverClock) observeAck(server, local time.Time) { c.record(server, local, false) }

// record adds a sample; backlog drops it while the offline backlog is
// being delivered.
func (c *serverClock) record(server, local time.Time, backlog bool) {
	if server.IsZero() || local.IsZero() {
		return
	}
	d := server.Sub(local)
	if d > maxClockSkew || d < -maxClockSkew {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if backlog && !c.syncSince.IsZero() {
		if local.Sub(c.syncSince) < offlineSyncMax && !local.Before(c.syncSince) {
			return // backlog: stamped long before its delivery
		}
		c.syncSince = time.Time{}
	}
	c.samples[c.next] = clockSample{d: d, at: local}
	c.next = (c.next + 1) % serverClockSamples
	c.n = min(c.n+1, serverClockSamples)
}

// offset is the estimated server − local offset at local time now (0
// without fresh samples).
func (c *serverClock) offset(now time.Time) time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	best, ok := time.Duration(0), false
	for _, s := range c.samples[:c.n] {
		if age := now.Sub(s.at); age > serverClockMaxAge || age < -serverClockMaxAge {
			continue
		}
		if !ok || s.d > best {
			best, ok = s.d, true
		}
	}
	return best
}

func init() { registerEventHook(serverClockHook) }

// serverClockHook samples the server clock from server-stamped events and
// tracks the offline backlog.
func serverClockHook(b *Backend, s *session, evt any) {
	c := sessionValue(s, serverClockKey{}, newServerClock)
	switch v := evt.(type) {
	case *events.Connected:
		c.startOfflineSync(b.clock())
	case *events.OfflineSyncCompleted:
		c.endOfflineSync()
	case *events.Message:
		c.observe(v.Info.Timestamp, b.clock())
	case *events.GroupInfo:
		c.observe(v.Timestamp, b.clock())
	}
}

// senderStampMS is "now" for a protocol SenderTimestampMS (reactions,
// pins, poll votes): the estimated server time in Unix milliseconds, so
// our other devices and the recipients order them against theirs with the
// server's clock rather than a computer clock that is off.
func (b *Backend) senderStampMS() int64 { return b.serverNow().UnixMilli() }

// serverNow is the estimated server time now (the local clock plus the
// session's offset estimate). Use it for "now" stamps compared with
// server-stamped ones.
func (b *Backend) serverNow() time.Time {
	now := b.clock()
	return now.Add(sessionValue(b.cur(), serverClockKey{}, newServerClock).offset(now))
}
