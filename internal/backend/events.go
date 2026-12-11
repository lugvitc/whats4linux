package backend

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
	waLog "go.mau.fi/whatsmeow/util/log"
)

// eventBuffer is the capacity of the Events channel. The UI drains it on the
// GTK main loop; bursts larger than this (history sync) are dropped and the
// UI recovers through the EventChatListRefresh every drop schedules.
const eventBuffer = 1024

// dropLogEvery throttles the "event dropped" warning.
const dropLogEvery = 100

// refreshRetry is how often a coalesced EventChatListRefresh that found the
// buffer full is retried.
const refreshRetry = 50 * time.Millisecond

// publisher fans backend events into one buffered channel. publish never
// blocks (a full buffer drops the event) and is safe after close, so the
// whatsmeow event handler can call it from any goroutine at any time.
//
// EventChatListRefresh is never lost, and any dropped event leaves one
// behind: when the buffer is full a refresh is remembered (coalesced into
// one) and delivered before the next event, or by a retry timer when
// nothing else is published, so the UI reloads what it missed.
type publisher struct {
	mu             sync.RWMutex
	ch             chan model.Event
	closed         bool
	drops          atomic.Uint64
	log            waLog.Logger
	closeMu        sync.Once
	refreshPending atomic.Bool
	retrying       atomic.Bool
	retryEvery     time.Duration
}

func newPublisher(size int, log waLog.Logger) *publisher {
	if size < 1 {
		size = 1
	}
	if log == nil {
		log = waLog.Noop
	}
	return &publisher{ch: make(chan model.Event, size), log: log, retryEvery: refreshRetry}
}

// events is the receive side handed out by Backend.Events.
func (p *publisher) events() <-chan model.Event { return p.ch }

// publish queues ev and reports whether it was queued. The read lock only
// guards against a concurrent close; the send itself never blocks.
func (p *publisher) publish(ev model.Event) bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.closed {
		return false
	}
	p.flushRefreshLocked()
	select {
	case p.ch <- ev:
		return true
	default:
		// Whatever was dropped (a message, a status, a refresh), the UI's
		// state is now stale: a coalesced refresh makes it reload.
		p.refreshPending.Store(true)
		p.scheduleRetry()
		if n := p.drops.Add(1); n%dropLogEvery == 1 {
			p.log.Warnf("event buffer full, dropped event type %d (%d dropped so far)", ev.Type, n)
		}
		return false
	}
}

// flushRefreshLocked delivers a pending refresh if there is room. The
// caller holds the read lock and has checked closed.
func (p *publisher) flushRefreshLocked() {
	if !p.refreshPending.CompareAndSwap(true, false) {
		return
	}
	select {
	case p.ch <- model.Event{Type: model.EventChatListRefresh}:
	default:
		p.refreshPending.Store(true)
	}
}

// scheduleRetry arms one timer that keeps retrying a pending refresh until
// it is delivered or the publisher is closed.
func (p *publisher) scheduleRetry() {
	if !p.retrying.CompareAndSwap(false, true) {
		return
	}
	time.AfterFunc(p.retryEvery, func() {
		p.retrying.Store(false)
		p.mu.RLock()
		closed := p.closed
		if !closed {
			p.flushRefreshLocked()
		}
		again := !closed && p.refreshPending.Load()
		p.mu.RUnlock()
		if again {
			p.scheduleRetry()
		}
	})
}

// dropped reports how many events were discarded because the buffer was full.
func (p *publisher) dropped() uint64 { return p.drops.Load() }

// close closes the channel once; buffered events stay readable.
func (p *publisher) close() {
	p.closeMu.Do(func() {
		p.mu.Lock()
		p.closed = true
		close(p.ch)
		p.mu.Unlock()
	})
}

// qrEvent maps a whatsmeow QR channel item to the login event the UI
// shows. ok is false for items that need no UI (a scan by a phone without
// multi-device, passkey steps): the flow goes on. Every other item ends
// the flow; failures of any kind are LoginError.
func qrEvent(item whatsmeow.QRChannelItem) (ev model.Event, ok bool) {
	switch item.Event {
	case whatsmeow.QRChannelEventCode:
		return model.Event{Type: model.EventQR, QR: item.Code}, true
	case whatsmeow.QRChannelSuccess.Event:
		return model.Event{Type: model.EventStatus, Status: model.LoginLoggedIn}, true
	case whatsmeow.QRChannelTimeout.Event:
		return model.Event{Type: model.EventStatus, Status: model.LoginTimeout}, true
	case whatsmeow.QRChannelScannedWithoutMultidevice.Event,
		whatsmeow.QRChannelEventPasskeyRequest, whatsmeow.QRChannelEventPasskeyResponse:
		return model.Event{}, false
	default: // "error", err-unexpected-state, err-client-outdated, unknown
		return model.Event{Type: model.EventStatus, Status: model.LoginError}, true
	}
}
