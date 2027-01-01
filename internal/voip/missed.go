package voip

import "time"

// Missed calls: nobody took them, here or on another device of ours, and nobody
// declined them (callRecord). The user hears of the current one by its
// Info.EndReason, of any other by SetOnMissed.

// EndMissed is the Info.EndReason of a missed call. It is over then.
const EndMissed = "missed"

// SetOnMissed sets who hears of missed calls that were not the current one, or
// no longer. Those of the current call are told by its Info.EndReason.
func (m *Manager) SetOnMissed(fn func(Info)) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.onMissed = fn
	m.mu.Unlock()
}

// endTimeLocked is when r ended, by the server's clock; zero if we do not know.
func (m *Manager) endTimeLocked(r *callRecord) time.Time {
	if c := m.heardLocked(r.id); r.endedAt.IsZero() && c != nil && !c.At.IsZero() {
		return c.At.Add(groupRingMax) // nobody told us: it rang that long
	}
	return r.endedAt
}

// missedInfo is what the user hears of a call that waited.
func (w *waitingCall) missedInfo() *Info {
	return &Info{ID: w.call.ID(), Peer: w.peer, ChatJID: w.peer, Direction: "incoming", State: "ended", Video: w.video}
}
