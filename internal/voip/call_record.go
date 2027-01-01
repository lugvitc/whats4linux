package voip

import (
	"log"
	"slices"
	"time"

	meowcaller "github.com/purpshell/meowcaller"
)

// What becomes of a call. The library says that a call is over once, to whoever
// listens at that moment: before the call has a place here, while it goes from
// one to another, or after another call took its place. So every call has one
// record and one listener for as long as it lives (follow), and its end is
// settled in one place (callOver), whichever way it began.

// callRecord is the truth about one call and what became of it.
type callRecord struct {
	call     *meowcaller.Call
	id       string
	incoming bool
	started  chan struct{} // closed once the history has the call
	written  chan struct{} // closed once it has its end

	// Guarded by Manager.mu.
	answered    bool   // we took it, or are about to; one that we placed or joined always is
	joined      bool   // the voice chat of others that let us in (voice_chat_join.go)
	declined    bool   // here
	elsewhere   string // what another device of ours did with it, like EndAcceptedElsewhere
	connectedAt int64
	endedAt     time.Time // by the server's clock, if it said so
	// earlyVideo is the last video state of a voice call that was not answered
	// yet, or of any that waits. It counts once the call is answered.
	earlyVideo *meowcaller.VideoState

	told   bool   // the library said that it is over, but it had no place then
	reason string // of that
	gone   *Info  // it ended, and another call began before we heard why
	over   bool   // callOver has settled its end

	// How the history has it, for correctLocked.
	hist   History
	missed bool
	at     int64
}

// maxRecords is how many calls are remembered. News of a call can come after its
// end.
const maxRecords = 16

// unheardEnd is how long the library may take to say that a call is over which
// is. (A variable for the tests.)
var unheardEnd = time.Second

func newCallRecord(call *meowcaller.Call, direction string) *callRecord {
	return &callRecord{call: call, id: call.ID(), incoming: direction == "incoming", answered: direction != "incoming",
		started: make(chan struct{}), written: make(chan struct{})}
}

// follow begins to listen to a call. It comes before anything else that makes
// the call known here; adoptCall or letWait come next.
func (m *Manager) follow(call *meowcaller.Call, direction string) *callRecord {
	r := newCallRecord(call, direction)
	m.mu.Lock()
	if m.taken.id == r.id {
		r.elsewhere = m.taken.how
	}
	m.records = append(m.records, r)
	if n := len(m.records) - maxRecords; n > 0 {
		m.records = slices.Delete(m.records, 0, n)
	}
	m.mu.Unlock()
	call.OnStateChange(func(phase meowcaller.CallPhase) { m.onPhase(r, phase) })
	call.OnVideoState(func(st meowcaller.VideoState) { m.onPeerVideo(r, st) })
	call.OnEnd(func(reason string) {
		log.Printf("voip: call %s ended: %s", r.id, reason)
		m.callOver(r, reason)
	})
	return r
}

// recordLocked is the record of the call with that ID, the latest one if it rang
// several times.
func (m *Manager) recordLocked(id string) *callRecord {
	if m.record != nil && m.record.id == id {
		return m.record
	}
	for _, r := range slices.Backward(m.records) {
		if r.id == id {
			return r
		}
	}
	return nil
}

// answeredLocked reports whether the current call is one that we took, or are
// about to take.
func (m *Manager) answeredLocked() bool { return m.record != nil && m.record.answered }

// connectedLocked: somebody was talked to.
func (r *callRecord) connectedLocked() {
	r.answered = true
	if r.connectedAt == 0 {
		r.connectedAt = time.Now().Unix()
	}
}

// waitsLocked is the index of r among those who wait, or -1.
func (m *Manager) waitsLocked(r *callRecord) int {
	return slices.IndexFunc(m.waiting, func(w *waitingCall) bool { return w.record == r })
}

func (m *Manager) onPhase(r *callRecord, phase meowcaller.CallPhase) {
	log.Printf("voip: call %s state %s", r.id, phaseName(phase))
	m.mu.Lock()
	if phase == meowcaller.CallPhaseActive {
		r.connectedLocked()
	}
	shown := m.record == r || m.waitsLocked(r) >= 0
	m.mu.Unlock()
	m.letIn(r.call)
	if shown {
		m.notify()
	}
}

func (m *Manager) onPeerVideo(r *callRecord, st meowcaller.VideoState) {
	m.mu.Lock()
	current := m.record == r
	if !current {
		r.earlyVideo = &st
	}
	m.mu.Unlock()
	if current {
		<-r.started // the history must have the call before an upgrade
		m.onVideoState(r.call, st)
	}
}

// settle comes after a call got its place and its beginning in the history. If
// it was over before that, its end counts now.
func (m *Manager) settle(r *callRecord) {
	m.mu.Lock()
	told, reason := r.told, r.reason
	m.mu.Unlock()
	switch {
	case told:
		m.callOver(r, reason)
	case callEndedFn(r.call):
		// The library is about to say so, or did before we listened.
		time.AfterFunc(unheardEnd, func() { m.callOver(r, "") })
	}
}

// callEnd is what is left to do, without Manager.mu, for a call that is over.
type callEnd struct {
	record      *callRecord
	media       *callMedia
	state       string // for the history
	why         string
	connectedAt int64
	missed      *Info // the user is to be told
	tell        func(Info)
}

// callOver settles the end of a call, once. It returns when nothing of the call
// is open any more and the history has its end.
func (m *Manager) callOver(r *callRecord, reason string) {
	m.mu.Lock()
	e := m.overLocked(r, reason)
	m.mu.Unlock()
	m.conclude(e)
}

// overLocked takes a call that is over from its place. conclude does the rest.
// It returns nil if that was done before, or has to wait for settle.
func (m *Manager) overLocked(r *callRecord, reason string) *callEnd {
	i := m.waitsLocked(r)
	switch {
	case r.over:
		return nil
	case m.record != r && i < 0 && r.gone == nil:
		if !r.told {
			r.told, r.reason = true, reason
		}
		return nil
	}
	r.over = true
	e := &callEnd{record: r, connectedAt: r.connectedAt, tell: m.onMissed}
	e.state, e.why = r.outcomeLocked(reason)
	missed := e.state == "missed" && reason != endLeft
	switch {
	case m.record == r:
		e.why = m.endCurrentLocked(e.why, reason, missed)
		m.leftVoiceChatLocked()
		e.media = m.clearLocked()
	case i >= 0:
		w := m.waiting[i]
		m.waiting = slices.Delete(slices.Clone(m.waiting), i, i+1)
		if missed {
			e.missed = w.missedInfo()
		}
	default:
		if r.answered {
			e.why = ownEndReason(r.gone.EndReason, e.why)
		}
		if missed && r.gone.EndReason == "" {
			e.missed = r.gone
		}
	}
	if e.missed != nil {
		e.missed.EndReason, e.missed.EndedAt = EndMissed, m.endTimeLocked(r)
	}
	r.hist, r.at = m.history, time.Now().Unix()
	r.missed = e.state == "missed" && r.hist != nil
	return e
}

// endCurrentLocked says to the user why the current call ends for reason, if
// there is something to say. It returns the reason for the history.
func (m *Manager) endCurrentLocked(why, reason string, missed bool) string {
	m.noteEndReasonLocked(reason)
	m.noteLinkEndLocked(reason)
	m.noteNoConnectionLocked(reason)
	if m.record.answered {
		why = ownEndReason(m.endReason, why)
	}
	if missed && m.endReason == "" {
		m.endReason = EndMissed
		m.record.endedAt = m.endTimeLocked(m.record)
	}
	if m.endReason != "" { // whoever notifies next delivers it
		info := m.infoLocked(m.call)
		info.State = phaseName(meowcaller.CallPhaseEnded)
		m.notifications = append(m.notifications, info)
	}
	return why
}

// outcomeLocked is the state and the reason that the history gets for a call
// that ends for reason.
func (r *callRecord) outcomeLocked(reason string) (state, why string) {
	switch {
	case r.answered:
		return "ended", reason
	case r.declined:
		return "ended", EndRejected
	case r.elsewhere != "" && !takenElsewhere(reason):
		reason = r.elsewhere
	}
	return unansweredEnd(reason)
}

// conclude does what overLocked left to do.
func (m *Manager) conclude(e *callEnd) {
	if e == nil {
		return
	}
	r := e.record
	e.media.close()
	if r.hist != nil {
		<-r.started
		// A video change that was decided before may still be on its way to the
		// history; none is decided any more.
		m.histMu.Lock()
		m.histMu.Unlock() //nolint:staticcheck // barrier
		r.hist.CallEnded(r.id, e.state, e.why, e.connectedAt, r.at)
	}
	close(r.written)
	if e.missed != nil && e.tell != nil {
		e.tell(*e.missed)
	}
	m.notify()
	m.ringNext()
}

// makeRoomLocked forgets the current call, which is over, for another one. If
// nobody said yet why it ended, that is settled when they do.
func (m *Manager) makeRoomLocked() *callMedia {
	if r := m.record; r != nil && !r.over {
		info := m.infoLocked(r.call)
		info.State, info.Second = phaseName(meowcaller.CallPhaseEnded), nil
		r.gone = &info
		m.leftVoiceChatLocked()
	}
	return m.clearLocked()
}
