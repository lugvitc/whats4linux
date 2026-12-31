package voip

import (
	"log"
	"time"

	meowcaller "github.com/purpshell/meowcaller"
)

// A call that both sides took, but whose media never connects, has to end too.
// The library waits without a limit when WhatsApp names no relay that can be
// used, as an update may still bring one.

// EndNoConnection is the Info.EndReason of a call that never connected.
const EndNoConnection = "no_connection"

// connectMax is how long such a call may last. The library ends a connection
// that fails within 12 s, and one that dies after 35 s. This is longer, so that
// it decides whenever it can.
const connectMax = 45 * time.Second

// Variables for the tests.
var (
	connectTick   = time.Second
	watchAcceptFn = func(c *meowcaller.Call, fn func()) { c.OnPeerAccept(fn) }
)

// connectWatch waits for the media of the current call (guarded by Manager.mu).
type connectWatch struct {
	accepted bool          // the other side picked up our call
	stop     chan struct{} // ends the wait (nil: there is none)
}

func (w *connectWatch) clear() {
	if w.stop != nil {
		close(w.stop)
	}
	*w = connectWatch{}
}

func (m *Manager) onAccepted(call *meowcaller.Call) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.call == call {
		m.connect.accepted = true
	}
}

// connectingLocked: all that the current call, which was answered or placed
// here, still waits for is its media. The state "connecting" does not say so:
// our own call can have it while it rings on the other side.
func (m *Manager) connectingLocked() bool {
	if m.group != nil {
		return !m.group.aloneLocked()
	}
	held, _ := m.status.holds.peer()
	return !held && (m.direction == "incoming" || m.connect.accepted)
}

// watchConnectLocked ends call if it does not connect within connectMax. It
// counts looks, not time: a computer that slept goes on where it was.
func (m *Manager) watchConnectLocked(call *meowcaller.Call) {
	if m.mediaReady || m.connect.stop != nil {
		return
	}
	stop, tick, measure := make(chan struct{}), connectTick, callStatsFn
	m.connect.stop = stop
	go func() {
		t := time.NewTicker(tick)
		defer t.Stop()
		for waited := time.Duration(0); waited < connectMax; {
			select {
			case <-stop:
				return
			case <-t.C:
			}
			if !measure(call).LastRelay.IsZero() {
				return // connected; there may be nobody to hear yet
			}
			m.mu.Lock()
			waited += tick
			if !m.connectingLocked() {
				waited = 0
			}
			m.mu.Unlock()
		}
		m.giveUpConnecting(call, stop)
	}()
}

// endMediaLost is the library's word for a call whose relay it cannot reach, or
// lost.
const endMediaLost = "media_lost"

// noteNoConnectionLocked keeps for the user that the current call ends because
// it did not connect: here, or on the other side, which gave up first.
func (m *Manager) noteNoConnectionLocked(reason string) {
	switch {
	case m.endReason != "" || m.media != m.call || m.mediaReady: // media: we took or placed it
		return
	case reason == endMediaLost:
	case reason == endHangup || reason == EndRejected || takenElsewhere(reason):
		return
	case m.group != nil || !m.connectingLocked():
		return
	}
	if callStatsFn(m.call).LastRelay.IsZero() {
		m.endReason = EndNoConnection
	}
}

// giveUpConnecting hangs up unless the wait that stop ends is over by now.
func (m *Manager) giveUpConnecting(call *meowcaller.Call, stop chan struct{}) {
	m.mu.Lock()
	over := m.call != call || m.connect.stop != stop
	if !over {
		m.endReason = EndNoConnection
	}
	m.mu.Unlock()
	if over {
		return
	}
	log.Printf("voip: call %s does not connect, ending it", call.ID())
	if err := hangupFn(call); err != nil {
		log.Printf("voip: end call %s: %v", call.ID(), err)
	}
}
