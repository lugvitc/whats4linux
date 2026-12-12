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
// Every server-stamped event (messages, receipts, group notifications)
// gives a sample offset = server time − local receive time. A sample is
// never above the real offset (the stamp precedes the delivery; offline
// backlog is far below), so the estimate is the maximum of the recent
// samples: it converges to the real offset minus the shortest delivery
// delay and errs on the side of a slightly older setting time, which lets
// a genuinely later notification win. Samples beyond ±maxClockSkew are
// ignored (a broken stamp must not freeze the timers); without samples
// the local clock is used.

// serverClockSamples is how many recent samples the estimate keeps.
const serverClockSamples = 32

// maxClockSkew bounds a usable sample.
const maxClockSkew = 24 * time.Hour

// serverClock is a session's estimate of the server clock offset.
type serverClock struct {
	mu      sync.Mutex
	samples [serverClockSamples]time.Duration
	n, next int
}

type serverClockKey struct{}

func newServerClock() *serverClock { return &serverClock{} }

// observe records one server-stamped event received at local time local.
func (c *serverClock) observe(server, local time.Time) {
	if server.IsZero() || local.IsZero() {
		return
	}
	d := server.Sub(local)
	if d > maxClockSkew || d < -maxClockSkew {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.samples[c.next] = d
	c.next = (c.next + 1) % serverClockSamples
	c.n = min(c.n+1, serverClockSamples)
}

// offset is the estimated server − local offset (0 without samples).
func (c *serverClock) offset() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.n == 0 {
		return 0
	}
	best := c.samples[0]
	for _, d := range c.samples[1:c.n] {
		best = max(best, d)
	}
	return best
}

func init() { registerEventHook(serverClockHook) }

// serverClockHook samples the server clock from server-stamped events.
func serverClockHook(b *Backend, s *session, evt any) {
	var at time.Time
	switch v := evt.(type) {
	case *events.Message:
		at = v.Info.Timestamp
	case *events.Receipt:
		at = v.Timestamp
	case *events.GroupInfo:
		at = v.Timestamp
	default:
		return
	}
	sessionValue(s, serverClockKey{}, newServerClock).observe(at, b.clock())
}

// serverNow is the estimated server time now (the local clock plus the
// session's offset estimate). Use it for "now" stamps compared with
// server-stamped ones.
func (b *Backend) serverNow() time.Time {
	return b.clock().Add(sessionValue(b.cur(), serverClockKey{}, newServerClock).offset())
}
