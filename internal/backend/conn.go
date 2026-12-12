package backend

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types/events"
)

// Reconnect backoff of a paired device: 1 s, 2 s, 4 s … capped at 60 s,
// back to 1 s once a connection succeeds (events.Connected).
const (
	reconnectMin = time.Second
	reconnectMax = 60 * time.Second
	// keepAliveMaxFail is how long keepalives may fail before the socket
	// is considered dead and redialled (whatsmeow's KeepAliveMaxFailTime,
	// which only applies to its own auto-reconnect, disabled here).
	keepAliveMaxFail = 3 * time.Minute
)

// backoff yields the reconnect delays. The zero value starts at
// reconnectMin.
type backoff struct{ next time.Duration }

// delay returns the next wait and doubles the one after, up to reconnectMax.
func (bo *backoff) delay() time.Duration {
	if bo.next < reconnectMin {
		bo.next = reconnectMin
	}
	d := bo.next
	bo.next = min(2*bo.next, reconnectMax)
	return d
}

// connState is the connection supervisor's shared state.
type connState struct {
	mu     sync.Mutex
	status model.LoginStatus  // last published connection status ("" = none yet)
	cancel context.CancelFunc // stops the running supervisor (nil = none)
	done   chan struct{}      // closed when the running supervisor returns
	drops  chan struct{}      // a lost connection to redial (capacity 1)
	halted bool               // WhatsApp refused the link (ban, outdated): no redial until Login
	bo     backoff
}

// sleepCtx waits d unless ctx ends first; it reports whether d elapsed.
func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}

// setConn publishes a connection status change (repeats are dropped).
func (b *Backend) setConn(s model.LoginStatus) {
	b.conn.mu.Lock()
	defer b.conn.mu.Unlock()
	if b.conn.status == s {
		return
	}
	b.conn.status = s
	b.publish(model.Event{Type: model.EventStatus, Status: s})
}

// connStatus is the last published connection status ("" = none).
func (b *Backend) connStatus() model.LoginStatus {
	b.conn.mu.Lock()
	defer b.conn.mu.Unlock()
	return b.conn.status
}

// nextDelay is the next reconnect wait.
func (b *Backend) nextDelay() time.Duration {
	b.conn.mu.Lock()
	defer b.conn.mu.Unlock()
	return b.conn.bo.delay()
}

// startSupervisor keeps sess's client connected in the background until
// the session ends (Logout) or the backend closes. dial makes it connect
// at once; otherwise (it just connected) it waits for the first drop. It
// is a no-op while one runs or once sess has ended; it reports whether it
// started one.
func (b *Backend) startSupervisor(sess *session, dial bool) bool {
	b.taskMu.Lock()
	defer b.taskMu.Unlock()
	if b.closing || sess.wa == nil {
		return false
	}
	b.conn.mu.Lock()
	defer b.conn.mu.Unlock()
	// Checked under conn.mu: Logout ends the session before it stops the
	// supervisor (under conn.mu), so a late start is either refused here
	// or stopped there.
	if b.conn.cancel != nil || sess.isClosed() {
		return false
	}
	c := sess.wa
	ctx, cancel := context.WithCancel(b.ctx)
	drops, done := make(chan struct{}, 1), make(chan struct{})
	b.conn.cancel, b.conn.drops, b.conn.done = cancel, drops, done
	b.connWG.Add(1)
	go func() {
		defer b.connWG.Done()
		defer close(done)
		b.supervise(ctx, c, drops, dial)
	}()
	return true
}

// stopSupervisor stops the running supervisor and waits for it, then
// forgets the connection status and backoff (a new session starts over).
func (b *Backend) stopSupervisor() {
	b.conn.mu.Lock()
	cancel, done := b.conn.cancel, b.conn.done
	b.conn.cancel, b.conn.done, b.conn.drops = nil, nil, nil
	b.conn.status, b.conn.bo, b.conn.halted = "", backoff{}, false
	b.conn.mu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
}

// connectionLost asks the supervisor to redial after the backoff delay.
func (b *Backend) connectionLost() {
	b.conn.mu.Lock()
	defer b.conn.mu.Unlock()
	if b.conn.drops == nil {
		return
	}
	select {
	case b.conn.drops <- struct{}{}:
	default: // a redial is already pending
	}
}

// supervise dials c whenever it is down: at once on start, then after each
// lost connection or failed dial with the backoff delay. It publishes
// Connecting before a dial and Disconnected when one fails or the link
// drops; Connected comes from events.Connected, which also resets the
// backoff.
func (b *Backend) supervise(ctx context.Context, c waClient, drops <-chan struct{}, dial bool) {
	var wait time.Duration
	for {
		if wait > 0 && !b.sleep(ctx, wait) {
			return
		}
		if ctx.Err() != nil {
			return
		}
		if dial && !c.IsConnected() {
			b.setConn(model.LoginConnecting)
			err := c.ConnectContext(ctx)
			if ctx.Err() != nil {
				return
			}
			if err != nil && !errors.Is(err, whatsmeow.ErrAlreadyConnected) {
				wait = b.nextDelay()
				b.log.Warnf("connect failed, retrying in %v: %v", wait, err)
				b.setConn(model.LoginDisconnected)
				continue
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-drops:
		}
		dial = true
		wait = b.nextDelay()
		b.log.Infof("connection lost, reconnecting in %v", wait)
		b.setConn(model.LoginDisconnected)
	}
}

// handleConnEvent reacts to whatsmeow's connection events. It reports
// whether evt was one.
func (b *Backend) handleConnEvent(evt any) bool {
	switch v := evt.(type) {
	case *events.Connected:
		b.conn.mu.Lock()
		b.conn.bo = backoff{}
		b.conn.mu.Unlock()
		b.setConn(model.LoginConnected)
		// After pairing the client is connected by whatsmeow itself: the
		// supervisor takes over from here.
		b.startSupervisor(b.cur(), false)
		b.onConnected()
	case *events.Disconnected:
		b.log.Infof("disconnected")
		b.endOfflineSync() // a sync cut short never completes
		b.connectionLost()
	case *events.ConnectFailure:
		b.log.Warnf("connect failure %d: %s", int(v.Reason), v.Message)
		b.connectionLost()
	case *events.KeepAliveTimeout:
		b.setConn(model.LoginConnecting)
		if b.now().Sub(v.LastSuccess) > keepAliveMaxFail {
			b.log.Warnf("keepalive failing since %v: redialling", v.LastSuccess)
			if c := b.client(); c != nil {
				c.Disconnect() // expected: no Disconnected event follows
			}
			b.connectionLost()
		}
	case *events.KeepAliveRestored:
		b.setConn(model.LoginConnected)
	case *events.TemporaryBan:
		b.connRefused(v.String() + ".")
	case *events.ClientOutdated:
		b.connRefused("WhatsApp no longer accepts this version of WhatsApp for Linux. Update the app to log in.")
	case *events.StreamReplaced:
		// Another client took over this session; redialling on our own
		// would steal it back and forth. The user decides (Try again).
		b.connRefused(errStreamReplaced)
	case *events.ManualLoginReconnect:
		// Pairing finished: WhatsApp closes the socket and expects a fresh
		// login (stream error 515). The supervisor dials, with backoff, so
		// a failed first reconnect is retried like any other drop.
		b.loginReconnect(b.cur())
	default:
		return false
	}
	return true
}

// connRefused reports that WhatsApp refused the link for a reason a redial
// cannot fix (ban, outdated client): the UI shows msg with a retry instead
// of an endless "Connecting…". The supervisor stays idle until Login.
func (b *Backend) connRefused(msg string) {
	b.log.Warnf("connection refused: %s", msg)
	b.conn.mu.Lock()
	defer b.conn.mu.Unlock()
	b.conn.halted = true
	b.conn.status = "" // the next connection state is published again
	b.publish(model.Event{Type: model.EventStatus, Status: model.LoginError, Error: msg})
}

// resumeAfterRefusal redials at once when a refusal halted the supervisor
// (the user's Try again).
func (b *Backend) resumeAfterRefusal() {
	b.conn.mu.Lock()
	halted := b.conn.halted
	b.conn.halted = false
	b.conn.mu.Unlock()
	if halted {
		b.connectionLost()
	}
}

// errStreamReplaced is the LoginError text after another client took over
// this session (events.StreamReplaced).
const errStreamReplaced = "WhatsApp for Linux was opened with this account somewhere else, so it went offline here. Click Try again to reconnect."

// loginReconnect takes over the reconnect after pairing
// (events.ManualLoginReconnect; whatsmeow's own one-shot reconnect is
// disabled by DisableLoginAutoReconnect): it drops the pairing socket and
// starts the supervisor, which dials at once and retries with backoff. It
// runs apart from the event handler that reported it (Disconnect must
// not run on whatsmeow's read loop).
func (b *Backend) loginReconnect(sess *session) {
	b.taskMu.Lock()
	defer b.taskMu.Unlock()
	if b.closing || sess.wa == nil {
		return
	}
	b.connWG.Add(1)
	go func() {
		defer b.connWG.Done()
		sess.wa.Disconnect()
		b.startSupervisor(sess, true)
	}()
}
