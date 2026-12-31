package voip

import (
	"cmp"
	"errors"
	"log"
	"slices"
	"sync/atomic"
	"time"

	meowcaller "github.com/purpshell/meowcaller"
)

// Call waiting: whoever calls while we are in a call is not turned away. The
// call goes on ringing, on the user's phone too, until the user takes or
// declines it, it is over, or the current call is: then it rings here like any
// other. The first of those who wait is Info.Second.

// Second is somebody who calls while another call goes on.
type Second struct {
	ID    string `json:"id"`
	Peer  string `json:"peer"`
	Video bool   `json:"video"`
}

var errCallOver = errors.New("voip: the call is over")

// callRecord is what the history has of a call. A call keeps it when it begins
// or stops to wait.
type callRecord struct {
	started chan struct{} // closed once the history has the call
	ended   atomic.Bool   // and its end
}

func newCallRecord() *callRecord { return &callRecord{started: make(chan struct{})} }

// end writes how the call ended, once: the library also tells the end of a call
// that we left to the phone, and may tell it to who listened before.
func (r *callRecord) end(hist History, id, state, reason string, connectedAt, endedAt int64) {
	if r.ended.CompareAndSwap(false, true) {
		hist.CallEnded(id, state, reason, connectedAt, endedAt)
	}
}

// waitingCall is an incoming call between two that waits.
type waitingCall struct {
	call      *meowcaller.Call
	peer      string
	video     bool
	record    *callRecord
	over      string // why it ended, if that was told while it was being taken
	endedAt   time.Time
	elsewhere bool // as Manager.elsewhere
	// earlyVideo is as Manager.earlyVideo: video says what the call was offered
	// as and what the user saw, whatever the caller does since.
	earlyVideo *meowcaller.VideoState
}

// SetOnMissed sets who hears of waiting calls that nobody took. Those of the
// current call are told by its Info.EndReason.
func (m *Manager) SetOnMissed(fn func(Info)) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.onMissed = fn
	m.mu.Unlock()
}

// secondLocked is Info.Second: nobody while one of them is being taken.
func (m *Manager) secondLocked() *Second {
	if len(m.waiting) == 0 || m.taking != nil {
		return nil
	}
	w := m.waiting[0]
	return &Second{ID: w.call.ID(), Peer: w.peer, Video: w.video}
}

// waitingLocked is the call that waits, or is being taken, with that ID.
func (m *Manager) waitingLocked(id string) *waitingCall {
	if m.taking != nil && m.taking.call.ID() == id {
		return m.taking
	}
	for _, w := range m.waiting {
		if w.call.ID() == id {
			return w
		}
	}
	return nil
}

// letWait makes call wait for the current one to end.
func (m *Manager) letWait(call *meowcaller.Call) {
	w := &waitingCall{call: call, peer: call.Peer().String(), video: callIsVideoFn(call), record: newCallRecord()}
	m.mu.Lock()
	if m.left {
		m.mu.Unlock()
		return
	}
	m.waiting = append(slices.Clone(m.waiting), w)
	m.limitRingLocked(call)
	hist := m.history
	m.mu.Unlock()
	m.watchWaiting(w)
	if hist != nil {
		hist.CallStarted(call.ID(), w.peer, w.peer, "incoming", phaseName(meowcaller.CallPhaseRinging), time.Now().Unix(), w.video)
	}
	close(w.record.started)
	m.notify()
	m.ringNext() // the current call may be over by now
}

func (m *Manager) watchWaiting(w *waitingCall) {
	w.call.OnVideoState(func(st meowcaller.VideoState) {
		m.mu.Lock()
		current := m.call == w.call // since just now
		if !current {
			w.earlyVideo = &st
		}
		m.mu.Unlock()
		if current {
			<-w.record.started
			m.onVideoState(w.call, st)
		}
	})
	w.call.OnEnd(func(reason string) { m.waitingEnded(w, reason) })
	if callEndedFn(w.call) {
		m.waitingEnded(w, "ended") // before anybody listened
	}
}

// waitingEnded: the call is over, as far as it waits (else watch hears of it).
func (m *Manager) waitingEnded(w *waitingCall, reason string) {
	m.mu.Lock()
	i := slices.Index(m.waiting, w)
	if i < 0 {
		if m.taking == w {
			w.over = reason // for finishTaking
		}
		m.mu.Unlock()
		return
	}
	m.waiting = slices.Delete(slices.Clone(m.waiting), i, i+1)
	hist, tell := m.history, m.onMissed
	missed := Info{ID: w.call.ID(), Peer: w.peer, ChatJID: w.peer, Direction: "incoming",
		State: phaseName(meowcaller.CallPhaseEnded), Video: w.video, EndReason: EndMissed, EndedAt: w.endedAt}
	if w.elsewhere || takenElsewhere(reason) || endedHere(reason) {
		tell = nil
	}
	m.mu.Unlock()
	log.Printf("voip: waiting call %s ended: %s", w.call.ID(), reason)
	if hist != nil {
		state, why := unansweredEnd(reason, w.elsewhere)
		end := func() { w.record.end(hist, w.call.ID(), state, why, 0, time.Now().Unix()) }
		select {
		case <-w.record.started:
			end()
		default: // letWait, which may be who calls us, has yet to write the start
			go func() { <-w.record.started; end() }()
		}
	}
	if tell != nil {
		tell(missed)
	}
	m.notify()
}

// ringNext makes the first call that waits the current one, if there is none.
func (m *Manager) ringNext() {
	m.mu.Lock()
	if m.call != nil || m.taking != nil || m.left || len(m.waiting) == 0 {
		m.mu.Unlock()
		return
	}
	w := m.takeWaitingLocked(0)
	m.mu.Unlock()
	m.finishTaking(w, m.ringWaiting(w))
}

func (m *Manager) waitingIndexLocked(id string) int {
	return slices.IndexFunc(m.waiting, func(w *waitingCall) bool { return w.call.ID() == id })
}

// takeWaitingLocked takes call i out of the queue. finishTaking has to follow.
func (m *Manager) takeWaitingLocked(i int) *waitingCall {
	w := m.waiting[i]
	m.waiting = slices.Delete(slices.Clone(m.waiting), i, i+1)
	m.taking = w
	return w
}

// finishTaking: w is the current call, or with an error waits on.
func (m *Manager) finishTaking(w *waitingCall, err error) {
	m.mu.Lock()
	m.taking = nil
	if err != nil && !m.left { // else Leave dropped it
		m.waiting = slices.Insert(slices.Clone(m.waiting), 0, w)
	}
	over := w.overLocked()
	m.mu.Unlock()
	if err != nil && callEndedFn(w.call) {
		m.waitingEnded(w, over) // while nobody listened
	}
	m.notify()
	m.ringNext() // w may be over by now, and whoever waits behind it has nobody else to ring them
}

// overLocked is why w ended, as far as anybody said.
func (w *waitingCall) overLocked() string { return cmp.Or(w.over, "ended") }

// ringWaiting makes w the current call, which rings.
func (m *Manager) ringWaiting(w *waitingCall) error {
	if callEndedFn(w.call) {
		return errCallOver
	}
	if err := m.adoptWaiting(w); err != nil {
		return err
	}
	if callEndedFn(w.call) { // perhaps before watch listened
		m.mu.Lock()
		missed := m.missed
		current := m.call == w.call
		over := w.overLocked()
		m.mu.Unlock()
		if current && missed != nil {
			m.noteMissed(w.call, over)
			missed(over)
		}
	}
	return nil
}

// ringAgain is how soon limitRingLocked looks at a call once more. (A variable
// for the tests.)
var ringAgain = time.Second

// ringSettle is how long nothing can be done to a call that waited as to the
// current one: what the user clicked just then was meant for the call before.
const ringSettle = 500 * time.Millisecond

// tooSoonLocked reports whether the current call took the place of another one
// under the user's hands.
func (m *Manager) tooSoonLocked() bool {
	return !m.answering && !m.ringsSince.IsZero() && time.Since(m.ringsSince) < ringSettle
}

// secondIsCurrent reports whether the call with that ID waited and is the
// current one by now, ringing.
func (m *Manager) secondIsCurrent(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.call == nil || m.call.ID() != id || m.ringsSince.IsZero() {
		return false
	}
	m.ringsSince = time.Time{}.Add(1) // it is meant, however soon
	return true
}

// AnswerSecond answers the call with that ID, which waits. The current one is
// ended first; if it only rings, it waits in turn. Like Answer it does network
// and device I/O.
func (m *Manager) AnswerSecond(id string) error {
	if m == nil {
		return errors.New("voip is not ready")
	}
	if m.secondIsCurrent(id) {
		return m.Answer()
	}
	m.mu.Lock()
	i := m.waitingIndexLocked(id)
	if i < 0 || m.taking != nil || m.left {
		m.mu.Unlock()
		return ErrNoActiveCall
	}
	if callEndedFn(m.waiting[i].call) {
		m.mu.Unlock()
		return errCallOver // nothing is ended for it
	}
	w := m.takeWaitingLocked(i)
	current := m.call
	m.mu.Unlock()
	if current != nil && !m.setAside(current) {
		if err := hangupFn(current); err != nil {
			log.Printf("voip: ending call %s for another: %v", current.ID(), err) // over all the same
		}
	}
	err := m.ringWaiting(w)
	m.finishTaking(w, err)
	if err != nil {
		return err
	}
	return m.AnswerSecond(id) // the current one now
}

// setAside ends the ringing of call here without a word to the caller, whom the
// user can still answer on the phone. It reports false when call does more than
// ring, and so has to be hung up.
func (m *Manager) setAside(call *meowcaller.Call) bool {
	m.mu.Lock()
	if m.group != nil || m.left { // only a call between two waits, and none after Leave
		m.mu.Unlock()
		return m.leaveRinging(call)
	}
	if !m.ringsLocked(call) {
		m.mu.Unlock()
		return false
	}
	w := &waitingCall{call: call, peer: m.peer, video: m.video, record: m.record, endedAt: m.endedAt, elsewhere: m.elsewhere, earlyVideo: m.earlyVideo}
	old := m.clearLocked()
	m.waiting = slices.Insert(slices.Clone(m.waiting), 0, w)
	m.mu.Unlock()
	old.close()
	m.watchWaiting(w)
	return true
}

// RejectSecond declines the call with that ID, which waits.
func (m *Manager) RejectSecond(id string) error {
	if m == nil {
		return errors.New("voip is not ready")
	}
	if m.secondIsCurrent(id) {
		return m.Reject()
	}
	m.mu.Lock()
	i := m.waitingIndexLocked(id)
	if i < 0 {
		m.mu.Unlock()
		return ErrNoActiveCall
	}
	w := m.waiting[i]
	call := w.call
	w.over = "rejected" // its turn may come meanwhile, when nobody listens
	m.mu.Unlock()
	if err := rejectFn(call); err != nil {
		if !callEndedFn(call) {
			m.mu.Lock()
			w.over = ""
			m.mu.Unlock()
		}
		return err
	}
	log.Printf("voip: rejected waiting call %s", call.ID())
	return nil
}

// dropWaiting leaves everybody who waits to the user's phone.
func (m *Manager) dropWaiting() {
	m.mu.Lock()
	gone := m.waiting
	m.mu.Unlock()
	for _, w := range gone {
		m.waitingEnded(w, "left")
	}
}
