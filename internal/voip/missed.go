package voip

import (
	"time"

	meowcaller "github.com/purpshell/meowcaller"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// Missed calls: nobody took them, here or on another device of ours, and nobody
// declined them. The library only says that a call is over; whatsmeow's events,
// which we see first, tell the rest.

// EndMissed is the Info.EndReason of a missed call. It is over then.
const EndMissed = "missed"

// takenElsewhere: another device of our account answered or declined the call.
func takenElsewhere(reason string) bool {
	return reason == EndAcceptedElsewhere || reason == EndRejectedElsewhere
}

// endedHere: we declined or left the call.
func endedHere(reason string) bool {
	return reason == EndRejected || reason == "hangup" || reason == "left"
}

// onCallOver notes how the current call ends, before the library ends it.
func (m *Manager) onCallOver(ev any) {
	m.noteTaken(ev)
	switch ev := ev.(type) {
	case *events.CallTerminate:
		m.noteOver(ev.CallID, ev.Timestamp, takenElsewhere(ev.Reason))
	case *events.CallOffer: // the end of a call can look like an offer
		if ev.Data != nil && takenElsewhere(ev.Data.AttrGetter().OptionalString("terminate_reason")) {
			m.noteOver(ev.CallID, ev.Timestamp, true)
		}
	case *events.CallAccept:
		m.noteElsewhere(ev.BasicCallMeta)
	case *events.CallReject:
		m.noteElsewhere(ev.BasicCallMeta)
	}
}

// noteElsewhere: somebody answers or declines a call. From our own account it
// is another device, and the end that follows need not say so.
func (m *Manager) noteElsewhere(meta types.BasicCallMeta) {
	if m.isSelf(meta.From) {
		m.noteOver(meta.CallID, meta.Timestamp, true)
	}
}

func (m *Manager) noteOver(id string, at time.Time, elsewhere bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if w := m.waitingLocked(id); w != nil {
		w.endedAt, w.elsewhere = at, w.elsewhere || elsewhere
		return
	}
	if m.call == nil || m.call.ID() != id {
		return
	}
	m.endedAt = at
	m.elsewhere = m.elsewhere || elsewhere
}

// noteMissedLocked marks call as missed, if it is, now that it ends for reason
// without having been answered here.
func (m *Manager) noteMissedLocked(call *meowcaller.Call, reason string) bool {
	if m.call != call || m.direction != "incoming" || m.answering || m.elsewhere || m.endReason != "" || takenElsewhere(reason) {
		return false
	}
	if endedHere(reason) {
		return false
	}
	m.endReason = EndMissed
	if c := m.heardLocked(call.ID()); m.endedAt.IsZero() && c != nil && !c.At.IsZero() {
		m.endedAt = c.At.Add(groupRingMax) // nobody told us: it rang that long
	}
	return true
}

// noteMissed is noteMissedLocked for a call that the library ends: the listener
// hears of it before the call is forgotten.
func (m *Manager) noteMissed(call *meowcaller.Call, reason string) {
	m.mu.Lock()
	missed := m.noteMissedLocked(call, reason)
	m.mu.Unlock()
	if missed {
		m.notify()
	}
}

// queueMissedLocked is noteMissed for a call that we stop without the library.
// Whoever notifies next delivers it.
func (m *Manager) queueMissedLocked(call *meowcaller.Call, reason string) {
	if !m.noteMissedLocked(call, reason) {
		return
	}
	info := m.infoLocked(call)
	info.State = phaseName(meowcaller.CallPhaseEnded)
	m.notifications = append(m.notifications, info)
}
