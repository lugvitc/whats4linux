package voip

import "time"

// What our own camera films, for the user to see. It is decoded from what goes
// out, so that the camera is opened once only, by any system's rules, and the
// user sees what the others get.

// ownQuiet is how long a picture of ours stands for the camera without a new one.
// After that the decoder is broken or the camera stuck.
var ownQuiet = 2 * time.Second

// ownPicture is the newest picture of our camera (guarded by Manager.mu).
type ownPicture struct {
	run   *cameraRun // that filmed it
	frame VideoFrame
	seq   uint64 // never starts again
	at    time.Time
}

// OwnFrame returns the newest picture of our own camera, not mirrored, and its
// number. The number is 0 while there is none: the camera is off, has only just
// been opened, its pictures stopped, or the screen is shared in its place. The
// data is immutable.
func (m *Manager) OwnFrame() (VideoFrame, uint64) {
	if m == nil {
		return VideoFrame{}, 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if run := m.own.run; run == nil || run != m.cameraLive || run.ctx.Err() != nil || time.Since(m.own.at) > ownQuiet {
		return VideoFrame{}, 0
	}
	return m.own.frame, m.own.seq
}

// showOwn returns what takes the access units that run sends, and what has to
// be called after the last one. Nobody is told when they cannot be decoded: it
// only means that the user does not see themselves.
func (m *Manager) showOwn(run *cameraRun) (show func(accessUnit []byte), done func()) {
	if run.share != nil { // the user sees their screen, and it would show itself
		return func([]byte) {}, func() {}
	}
	rx := newVideoReceiver(func(f VideoFrame) {
		m.mu.Lock()
		m.own = ownPicture{run: run, frame: f, seq: m.own.seq + 1, at: time.Now()}
		m.mu.Unlock()
	}, func() {})
	return func(au []byte) { _ = rx.WriteVideo(au) }, func() {
		_ = rx.Close()
		m.mu.Lock()
		if m.own.run == run {
			m.own = ownPicture{seq: m.own.seq}
		}
		m.mu.Unlock()
	}
}
