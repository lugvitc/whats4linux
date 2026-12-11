package backend

import (
	"sync"
	"sync/atomic"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow"
	waLog "go.mau.fi/whatsmeow/util/log"
)

// eventBuffer is the capacity of the Events channel. The UI drains it on the
// GTK main loop; bursts larger than this (history sync) are dropped and the
// UI recovers through the next EventChatListRefresh.
const eventBuffer = 1024

// dropLogEvery throttles the "event dropped" warning.
const dropLogEvery = 100

// publisher fans backend events into one buffered channel. publish never
// blocks (a full buffer drops the event) and is safe after close, so the
// whatsmeow event handler can call it from any goroutine at any time.
type publisher struct {
	mu      sync.RWMutex
	ch      chan model.Event
	closed  bool
	drops   atomic.Uint64
	log     waLog.Logger
	closeMu sync.Once
}

func newPublisher(size int, log waLog.Logger) *publisher {
	if size < 1 {
		size = 1
	}
	if log == nil {
		log = waLog.Noop
	}
	return &publisher{ch: make(chan model.Event, size), log: log}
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
	select {
	case p.ch <- ev:
		return true
	default:
		if n := p.drops.Add(1); n%dropLogEvery == 1 {
			p.log.Warnf("event buffer full, dropped event type %d (%d dropped so far)", ev.Type, n)
		}
		return false
	}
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

// qrEvent maps a whatsmeow QR channel item to the login event the UI shows.
func qrEvent(item whatsmeow.QRChannelItem) model.Event {
	switch item.Event {
	case whatsmeow.QRChannelEventCode:
		return model.Event{Type: model.EventQR, QR: item.Code}
	case whatsmeow.QRChannelSuccess.Event:
		return model.Event{Type: model.EventStatus, Status: model.LoginLoggedIn}
	case whatsmeow.QRChannelTimeout.Event:
		return model.Event{Type: model.EventStatus, Status: model.LoginTimeout}
	case "":
		return model.Event{Type: model.EventStatus, Status: "error"}
	default:
		return model.Event{Type: model.EventStatus, Status: model.LoginStatus(item.Event)}
	}
}
