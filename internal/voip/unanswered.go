package voip

import (
	"time"

	meowcaller "github.com/purpshell/meowcaller"
	"go.mau.fi/whatsmeow/types/events"
)

// How calls to us that nobody answered here go into the history. One that the
// user declined, or took on another device, was not missed. The news of that can
// come before the end of the call and after it.

// What another device of ours did with a call: the reason that the history has
// for its end. The first two are the server's words.
const (
	EndAcceptedElsewhere = "accepted_elsewhere"
	EndRejectedElsewhere = "rejected_elsewhere"
	EndElsewhere         = "elsewhere" // we do not know which
)

// EndRejected is the reason of a call that was declined, here if it was one to
// us (the library's word).
const EndRejected = "rejected"

// unansweredEnd is the state and the reason that the history gets for a call to
// us that was not answered here and ended for reason. elsewhere: another device
// of ours dealt with it, though the reason may not say so.
func unansweredEnd(reason string, elsewhere bool) (state, why string) {
	switch {
	case takenElsewhere(reason) || reason == EndRejected:
		return "ended", reason
	case elsewhere:
		return "ended", EndElsewhere
	}
	return "missed", reason
}

// takenCall is the last call that another device of ours dealt with.
type takenCall struct{ id, how string }

// missedEntry is the last call that the history has as missed.
type missedEntry struct {
	id      string
	correct func(how string) // it was not
}

// noteTaken remembers what another device of ours did with a call.
func (m *Manager) noteTaken(ev any) {
	var id, how string
	again := false // it rings anew: a voice chat can do so under the same ID
	switch ev := ev.(type) {
	case *events.CallTerminate:
		id, how = ev.CallID, ev.Reason
	case *events.CallOffer:
		if ev.Data == nil {
			return
		}
		attrs := ev.Data.AttrGetter()
		id, how = ev.CallID, attrs.OptionalString("terminate_reason")
		again = how == "" && attrs.OptionalString("is_call_ended") != "1"
	case *events.CallAccept:
		if m.isSelf(ev.From) {
			id, how = ev.CallID, EndAcceptedElsewhere
		}
	case *events.CallReject:
		if m.isSelf(ev.From) {
			id, how = ev.CallID, EndRejectedElsewhere
		}
	}
	if !again && !takenElsewhere(how) {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	entry := m.missedEntry
	if entry != nil && entry.id == id {
		m.missedEntry = nil
	}
	if !again {
		m.taken = takenCall{id, how}
		if entry != nil && entry.id == id {
			go entry.correct(how)
		}
	} else if m.taken.id == id {
		m.taken = takenCall{}
	}
}

// finishUnanswered is finish for a call to us that was not answered here.
func (m *Manager) finishUnanswered(call *meowcaller.Call, record *callRecord, reason string) {
	id, endedAt, written := call.ID(), time.Now().Unix(), make(chan struct{})
	defer close(written)
	m.mu.Lock()
	if m.taken.id == id && !takenElsewhere(reason) {
		reason = m.taken.how
	}
	state, why := unansweredEnd(reason, m.call == call && m.elsewhere)
	if hist := m.history; hist != nil && state == "missed" {
		m.missedEntry = &missedEntry{id: id, correct: func(how string) {
			<-written
			state, why := unansweredEnd(how, true)
			hist.CallEnded(id, state, why, 0, endedAt)
		}}
	}
	m.mu.Unlock()
	m.finish(call, record.started, func(h History) { record.end(h, id, state, why, 0, endedAt) })
}
