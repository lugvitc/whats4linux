package voip

import (
	"time"

	meowcaller "github.com/purpshell/meowcaller"
)

// The pictures of a group call: every person has a stream, and so a decoder, of
// their own.

// groupPictures is how many people's pictures are decoded at once. Each takes
// an ffmpeg process, and the call card has no room for more.
const groupPictures = 4

// personQuiet is how long the pictures of a person may stop before their camera
// counts as off. The server does not say whose camera went off. (A variable for
// the tests.)
var personQuiet = 3 * time.Second

// personVideo is one person's video (guarded by Manager.mu).
type personVideo struct {
	rx     *videoReceiver
	last   time.Time // when their newest picture arrived
	frame  VideoFrame
	seq    uint64
	failed bool
}

// personLocked is the ID under which the people list has jid.
func (g *groupCall) personLocked(jid string) string {
	for _, p := range g.people {
		if p.JID == jid || p.Phone == jid {
			return p.JID
		}
	}
	return jid
}

// onPersonVideo takes one access unit of somebody's camera. It is called from
// the call's receive loop, which also carries the sound.
func (m *Manager) onPersonVideo(call *meowcaller.Call, f meowcaller.ParticipantVideoFrame) {
	now := time.Now()
	m.mu.Lock()
	g := m.group
	if m.call != call || g == nil {
		m.mu.Unlock()
		return
	}
	id := g.personLocked(f.Sender.ToNonAD().String())
	v, news := g.video[id], false
	switch {
	case v != nil:
		v.last = now
	case len(g.video) >= groupPictures:
		_, known := g.more[id]
		g.more[id] = now
		news = !known
	default:
		delete(g.more, id)
		v = &personVideo{last: now}
		v.rx = newVideoReceiver(func(f VideoFrame) { m.setPersonFrame(g, v, f) }, func() { m.personVideoTrouble(g, v) })
		g.video[id] = v
		news = true
	}
	m.sweepLocked(g)
	upgraded := !m.video // the server let video into a voice call
	m.video = true
	hist := m.history
	m.mu.Unlock()
	if v != nil {
		if f.Orientation >= 0 {
			v.rx.SetOrientation(f.Orientation)
		}
		_ = v.rx.WriteVideo(f.AccessUnit) // never fails: it reports to personVideoTrouble
	}
	if vh, ok := hist.(historyVideo); ok && upgraded {
		m.saveVideo(call, vh)
	}
	if news || upgraded {
		m.notifyAsync()
	}
}

// saveVideo has a call recorded as a video call, unless it ended.
func (m *Manager) saveVideo(call *meowcaller.Call, vh historyVideo) {
	m.histMu.Lock()
	defer m.histMu.Unlock()
	m.mu.Lock()
	current := m.call == call
	m.mu.Unlock()
	if current {
		vh.SetCallVideo(call.ID(), true)
	}
}

func (m *Manager) setPersonFrame(g *groupCall, v *personVideo, f VideoFrame) {
	m.mu.Lock()
	g.seq++
	v.frame, v.seq = f, g.seq
	recovered := v.failed
	v.failed = false
	m.mu.Unlock()
	if recovered {
		m.notifyAsync()
	}
}

func (m *Manager) personVideoTrouble(_ *groupCall, v *personVideo) {
	m.mu.Lock()
	changed := !v.failed
	v.failed = true
	m.mu.Unlock()
	if changed {
		m.notifyAsync()
	}
}

// dropAbsentLocked takes the video away from everybody who is not in the call.
// The caller closes the receivers without m.mu.
func (g *groupCall) dropAbsentLocked() []*videoReceiver {
	in := map[string]bool{}
	for _, p := range g.people {
		in[p.JID] = p.State == PersonJoined
	}
	return g.dropLocked(func(id string, _ time.Time) bool { return !in[id] })
}

func (g *groupCall) dropLocked(drop func(id string, last time.Time) bool) []*videoReceiver {
	var gone []*videoReceiver
	for id, v := range g.video {
		if drop(id, v.last) {
			delete(g.video, id)
			gone = append(gone, v.rx)
		}
	}
	for id, last := range g.more {
		if drop(id, last) {
			delete(g.more, id)
		}
	}
	return gone
}

// sweepLocked looks for cameras that went off, as long as any is on.
func (m *Manager) sweepLocked(g *groupCall) {
	if g.sweep != nil || len(g.video)+len(g.more) == 0 {
		return
	}
	g.sweep = time.AfterFunc(personQuiet/3, func() {
		m.mu.Lock()
		if m.group != g {
			m.mu.Unlock()
			return
		}
		before := len(g.video) + len(g.more)
		gone := g.dropLocked(func(_ string, last time.Time) bool { return time.Since(last) > personQuiet })
		changed := len(g.video)+len(g.more) != before
		g.sweep = nil
		m.sweepLocked(g)
		m.mu.Unlock()
		for _, rx := range gone {
			_ = rx.Close()
		}
		if changed {
			m.notify()
		}
	})
}

// PersonFrame returns the newest picture of somebody in the current group call
// (Person.JID) and its number: 0 when there is none, else higher than that of
// every earlier picture of the call. The frame data is immutable.
func (m *Manager) PersonFrame(jid string) (VideoFrame, uint64) {
	if m == nil {
		return VideoFrame{}, 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.group == nil || m.group.video[jid] == nil {
		return VideoFrame{}, 0
	}
	v := m.group.video[jid]
	return v.frame, v.seq
}
