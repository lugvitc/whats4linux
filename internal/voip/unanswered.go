package voip

import (
	"slices"
	"time"

	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/types/events"
)

// How calls to us that nobody answered here go into the history. One that the
// user declined, or took on another device, was not missed. The library only says
// that a call is over; whatsmeow's events, which we see first, tell what our
// other devices did. They can come before the end of the call and after it.

// What another device of ours did with a call: the reason that the history has
// for its end, in the server's words.
const (
	EndAcceptedElsewhere = "accepted_elsewhere"
	EndRejectedElsewhere = "rejected_elsewhere"
)

const (
	// EndRejected is the reason of a call that was declined, here if it was one
	// to us (the library's word).
	EndRejected = "rejected"
	EndHangup   = "hangup" // we ended it: likewise
	endLeft     = "left"   // we left it to the user's phone, see Leave
)

// takenElsewhere: another device of our account answered or declined the call.
func takenElsewhere(reason string) bool {
	return reason == EndAcceptedElsewhere || reason == EndRejectedElsewhere
}

// unansweredEnd is the state and the reason that the history gets for a call to
// us that was not answered here and ended for reason.
func unansweredEnd(reason string) (state, why string) {
	if takenElsewhere(reason) || reason == EndRejected || reason == EndHangup {
		return "ended", reason
	}
	return "missed", reason
}

// takenCall is the last call that another device of ours dealt with. The news of
// it can come before the call does.
type takenCall struct{ id, how string }

// onCallOver notes what whatsmeow's event says of the end of a call, before the
// library ends it.
func (m *Manager) onCallOver(ev any) {
	switch ev := ev.(type) {
	case *events.CallTerminate:
		m.noteOver(ev.CallID, ev.Timestamp, ev.Reason)
	case *events.CallOffer:
		if ev.Data == nil {
			return
		}
		attrs := ev.Data.AttrGetter()
		reason := attrs.OptionalString("terminate_reason")
		if takenElsewhere(reason) { // the end of a call can look like an offer
			m.noteOver(ev.CallID, ev.Timestamp, reason)
		} else if reason == "" && attrs.OptionalString("is_call_ended") != "1" && groupOffer(ev.Data) {
			m.ringsAnew(ev.CallID)
		}
	case *events.CallAccept: // on another device, and the end that follows need not say so
		if m.isSelf(ev.From) {
			m.noteOver(ev.CallID, ev.Timestamp, EndAcceptedElsewhere)
		}
	case *events.CallReject:
		if m.isSelf(ev.From) {
			m.noteOver(ev.CallID, ev.Timestamp, EndRejectedElsewhere)
		}
	}
}

func groupOffer(offer *waBinary.Node) bool {
	_, group := offer.GetOptionalChildByTag("group_info")
	voiceChat, _ := voiceChatMarks(offer) // the announcement of one may list nobody
	return group || voiceChat
}

func (m *Manager) noteOver(id string, at time.Time, reason string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	taken := takenElsewhere(reason)
	if taken {
		m.taken = takenCall{id, reason}
	}
	r := m.recordLocked(id)
	if r == nil {
		return
	}
	if !r.over {
		r.endedAt = at
	}
	if taken {
		r.elsewhere = reason
		m.correctLocked(r)
	}
}

// ringsAnew: a group call, or a voice chat, can ring again under the same ID.
// What became of it before says nothing of now.
func (m *Manager) ringsAnew(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.taken.id == id {
		m.taken = takenCall{}
	}
	m.records = slices.DeleteFunc(m.records, func(r *callRecord) bool { return r.id == id && r.over })
}

// correctLocked: the history has r as missed, and it was not.
func (m *Manager) correctLocked(r *callRecord) {
	if !r.missed {
		return
	}
	r.missed = false
	state, why := unansweredEnd(r.elsewhere)
	go func() {
		<-r.written
		r.hist.CallEnded(r.id, state, why, 0, r.at)
	}()
}
