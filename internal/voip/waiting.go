package voip

import (
	"errors"
	"log"
	"slices"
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

// waitingCall is an incoming call between two that waits.
type waitingCall struct {
	call   *meowcaller.Call
	record *callRecord
	peer   string
	// video is what the call was offered as and what the user saw, whatever the
	// caller does since (callRecord.earlyVideo).
	video bool

	// What it was as the current call before, if setAside made it wait: the
	// fields of Manager with these names.
	muted, cameraChosen, videoActive bool
}

// secondLocked is Info.Second: nobody while one of them is being taken.
func (m *Manager) secondLocked() *Second {
	i := m.ringsNextLocked()
	if i < 0 || m.taking != nil {
		return nil
	}
	w := m.waiting[i]
	return &Second{ID: w.call.ID(), Peer: w.peer, Video: w.video}
}

// ringsNextLocked is the index of the first of those who wait, or -1. One that is
// over is only there until the library says why.
func (m *Manager) ringsNextLocked() int {
	return slices.IndexFunc(m.waiting, func(w *waitingCall) bool { return !callEndedFn(w.call) })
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

// letWait makes the call of r wait for the current one to end.
func (m *Manager) letWait(r *callRecord) {
	call := r.call
	w := &waitingCall{call: call, record: r, peer: call.Peer().String()}
	w.video = callIsVideoFn(call)
	w.videoActive = w.video
	m.mu.Lock()
	if m.left {
		m.mu.Unlock()
		return
	}
	m.waiting = append(slices.Clone(m.waiting), w)
	m.limitRingLocked(call)
	hist := m.history
	m.mu.Unlock()
	if hist != nil {
		hist.CallStarted(call.ID(), w.peer, w.peer, "incoming", phaseName(meowcaller.CallPhaseRinging), time.Now().Unix(), w.video)
	}
	close(r.started)
	m.notify()
	m.settle(r)
	m.ringNext() // the current call may be over by now
}

// ringNext makes the first call that waits the current one, if there is none.
func (m *Manager) ringNext() {
	m.mu.Lock()
	i := m.ringsNextLocked()
	if m.call != nil || m.taking != nil || m.left || i < 0 {
		m.mu.Unlock()
		return
	}
	w := m.takeWaitingLocked(i)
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
	if err != nil && !m.left { // else Leave drops it
		m.waiting = slices.Insert(slices.Clone(m.waiting), 0, w)
	}
	m.mu.Unlock()
	m.settle(w.record)
	m.notify()
	m.ringNext() // w may be over by now, and whoever waits behind it has nobody else to ring them
}

// ringWaiting makes w the current call, which rings.
func (m *Manager) ringWaiting(w *waitingCall) error {
	if callEndedFn(w.call) {
		return errCallOver
	}
	return m.adoptCall(w.record, w.peer, w)
}

// ringAgainLocked gives the current call back what it was before it waited.
func (m *Manager) ringAgainLocked(w *waitingCall) {
	m.ringsSince = time.Now()
	m.muted, m.cameraChosen, m.videoActive = w.muted, w.cameraChosen, w.videoActive
	if st := w.record.earlyVideo; st != nil && m.video { // to be answered as a video call anyway
		w.record.earlyVideo = nil
		m.videoActive = st.Active
		if st.Active {
			m.videoSink.SetSignalingOrientation(st.Orientation)
		}
	}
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
	return !m.answeredLocked() && !m.ringsSince.IsZero() && time.Since(m.ringsSince) < ringSettle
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
// ring, and so has to be hung up. One that we forgot meanwhile is not: it may
// still ring on the phone.
func (m *Manager) setAside(call *meowcaller.Call) bool {
	m.mu.Lock()
	if m.group != nil || m.left { // only a call between two waits, and none after Leave
		m.mu.Unlock()
		return m.leaveRinging(call)
	}
	if !m.ringsLocked(call) {
		defer m.mu.Unlock()
		return m.call != call
	}
	w := &waitingCall{call: call, record: m.record, peer: m.peer, video: m.video,
		muted: m.muted, cameraChosen: m.cameraChosen, videoActive: m.videoActive}
	old := m.clearLocked()
	m.waiting = slices.Insert(slices.Clone(m.waiting), 0, w)
	m.mu.Unlock()
	old.close()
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
	call := m.waiting[i].call
	m.mu.Unlock()
	if err := m.decline(call); err != nil {
		return err
	}
	log.Printf("voip: rejected waiting call %s", call.ID())
	return nil
}

// decline has the library decline call. That is how it ends then, whatever else
// happens to it meanwhile.
func (m *Manager) decline(call *meowcaller.Call) error {
	m.mu.Lock()
	r := m.recordOfLocked(call)
	if r == nil {
		m.mu.Unlock()
		return ErrNoActiveCall
	}
	r.declined = true
	m.mu.Unlock()
	err := rejectFn(call)
	if err != nil && !callEndedFn(call) {
		m.mu.Lock()
		r.declined = false
		m.mu.Unlock()
	}
	return err
}

// recordOfLocked is the record of call if it has a place here.
func (m *Manager) recordOfLocked(call *meowcaller.Call) *callRecord {
	if m.call == call {
		return m.record
	}
	if m.taking != nil && m.taking.call == call && !m.taking.record.over { // else Leave dropped it
		return m.taking.record
	}
	for _, w := range m.waiting {
		if w.call == call {
			return w.record
		}
	}
	return nil
}

// dropWaiting leaves everybody who waits to the user's phone.
func (m *Manager) dropWaiting() {
	m.mu.Lock()
	gone := m.waiting
	m.mu.Unlock()
	for _, w := range gone {
		m.stopRinging(w.call, endLeft)
	}
}
