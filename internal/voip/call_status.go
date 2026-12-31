package voip

import (
	"cmp"
	"time"

	meowcaller "github.com/purpshell/meowcaller"
	"go.mau.fi/whatsmeow/types"
)

// How the current call is going: how well the others are received, who is muted
// and who speaks. The library measures, this file judges.

// Info.Quality values besides "", a good connection.
const (
	QualityWeak         = "weak"         // much of the others' sound is lost
	QualityReconnecting = "reconnecting" // nothing at all arrives any more
	QualitySilent       = "silent"       // connected, but no sound of the others arrives
)

const (
	// relayQuietMax: the relay acknowledges the sound that we send all the
	// time. When it is quiet for this long, we are cut off. The library gives a
	// call between two up after 35 seconds.
	relayQuietMax = 4 * time.Second
	// audioQuietMax is how long the others may send no sound at all. Whoever
	// says nothing still sends a packet now and then. Of people whose
	// microphone we were told nothing about, we do not know that they send:
	// they get longer.
	audioQuietMax    = 8 * time.Second
	audioQuietUnsure = 20 * time.Second
	// audioPause ends the count of lost packets.
	audioPause = 3 * time.Second

	// Of the packets in the last lossTicks seconds, that many lost make the
	// connection weak, and less than lossGood good again. One person who speaks
	// sends 16 a second.
	lossTicks = 6
	lossMin   = 40
	lossWeak  = 0.2
	lossGood  = 0.1

	// qualitySettle is for how many seconds a better state must last to show. A
	// worse one shows at once, it took its time already.
	qualitySettle = 2

	// How loud somebody must be to begin to speak and to go on, from 0 to 1
	// (RMS), and how long they still count as speaking after that: words have
	// pauses between them.
	speakStart = 0.02
	speakKeep  = 0.01
	speakHold  = 700 * time.Millisecond
)

// Variables for the tests.
var (
	qualityTick  = time.Second
	callStatsFn  = func(c *meowcaller.Call) meowcaller.MediaStats { return c.MediaStats() }
	callLevelsFn = func(c *meowcaller.Call) map[types.JID]float32 { return c.AudioLevels() }
	watchMutesFn = func(c *meowcaller.Call, fn func(who types.JID, muted bool)) { c.OnParticipantMute(fn) }
	watchHoldsFn = func(c *meowcaller.Call, fn func(who types.JID, held bool)) { c.OnHold(fn) }
)

// callStatus is the current call's (guarded by Manager.mu).
type callStatus struct {
	quality string
	mutes   personFlags          // whose microphone we were told about
	holds   personFlags          // who put the call on hold, or took it up again
	spoke   map[string]time.Time // when they were last heard speaking
	stop    chan struct{}        // ends the quality watch (nil: it does not run)
}

// clear forgets the call.
func (s *callStatus) clear() {
	if s.stop != nil {
		close(s.stop)
	}
	*s = callStatus{}
}

// personFlags is what people in the call told us of themselves, by Person.JID.
type personFlags map[string]bool

// peer is the flag of the other side in a call between two, and whether we were
// told.
func (f personFlags) peer() (on, told bool) {
	for _, x := range f {
		on, told = on || x, true
	}
	return on, told
}

// onFlag: somebody in the call told us that flags, one of m.status, is on or
// off for them.
func (m *Manager) onFlag(call *meowcaller.Call, flags *personFlags, who types.JID, on bool) {
	id := who.ToNonAD().String()
	m.mu.Lock()
	if m.call != call {
		m.mu.Unlock()
		return
	}
	news := (*flags)[id] != on
	if *flags == nil {
		*flags = personFlags{}
	}
	(*flags)[id] = on
	m.mu.Unlock()
	if news {
		m.notify()
	}
}

// addStatusLocked adds what is known of the current call to info.
func (m *Manager) addStatusLocked(info *Info) {
	info.Quality = m.status.quality
	if info.Group == nil {
		info.PeerMuted, _ = m.status.mutes.peer()
		info.PeerOnHold, _ = m.status.holds.peer()
		return
	}
	for i := range info.Group.People {
		p := &info.Group.People[i]
		p.Muted = p.State == PersonJoined && m.status.mutes[p.JID]
	}
}

// hearing is whether somebody in the call should be heard now.
type hearing int

const (
	hearNobody  hearing = iota // all are muted or hold the call, or nobody is there
	hearPerhaps                // we were not told that they are muted
	hearSomebody
)

func (m *Manager) hearingLocked() hearing {
	of := func(held, muted, told bool) hearing {
		switch {
		case held || muted:
			return hearNobody
		case !told:
			return hearPerhaps
		}
		return hearSomebody
	}
	if m.group == nil {
		held, _ := m.status.holds.peer()
		muted, told := m.status.mutes.peer()
		return of(held, muted, told)
	}
	all := hearNobody
	for _, p := range m.group.people {
		if p.State == PersonJoined {
			muted, told := m.status.mutes[p.JID]
			all = max(all, of(m.status.holds[p.JID], muted, told))
		}
	}
	return all
}

// watchQualityLocked keeps Info.Quality up to date until call is over.
func (m *Manager) watchQualityLocked(call *meowcaller.Call) {
	if m.status.stop != nil {
		return
	}
	stop, tick, measure := make(chan struct{}), qualityTick, callStatsFn
	m.status.stop = stop
	go func() {
		t := time.NewTicker(tick)
		defer t.Stop()
		var w qualityWatch
		for {
			select {
			case <-stop:
				return
			case now := <-t.C:
				if m.checkQuality(call, &w, now, measure(call)) {
					m.notify()
				}
			}
		}
	}()
}

// checkQuality reports whether the quality is another one than before.
func (m *Manager) checkQuality(call *meowcaller.Call, w *qualityWatch, now time.Time, stats meowcaller.MediaStats) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.call != call {
		return false
	}
	quality := w.look(now, stats, m.hearingLocked())
	news := quality != m.status.quality
	m.status.quality = quality
	return news
}

// qualityWatch judges what a call receives, looking once a second.
type qualityWatch struct {
	expect hearing
	since  time.Time               // since when expect holds and the relay answers
	window []meowcaller.MediaStats // of the last seconds, to count losses in
	weak   bool

	shown  string
	better int // looks in a row that were better than what is shown
}

func (w *qualityWatch) look(now time.Time, stats meowcaller.MediaStats, expect hearing) string {
	return w.settle(w.judge(now, stats, expect))
}

// judge says how it is right now.
func (w *qualityWatch) judge(now time.Time, stats meowcaller.MediaStats, expect hearing) string {
	if stats.LastRelay.IsZero() {
		return "" // not measured: we look only once there was sound
	}
	if w.since.IsZero() || expect != w.expect {
		w.expect, w.since = expect, now
	}
	if now.Sub(stats.LastRelay) >= relayQuietMax {
		w.since = now // the sound comes back later than the relay
		w.forgetLoss()
		return QualityReconnecting
	}
	if now.Sub(stats.LastAudio) >= audioPause {
		w.forgetLoss()
	} else {
		w.countLoss(stats)
	}
	quiet := min(now.Sub(stats.LastAudio), now.Sub(w.since))
	if expect == hearSomebody && quiet >= audioQuietMax || expect == hearPerhaps && quiet >= audioQuietUnsure {
		return QualitySilent
	}
	if w.weak {
		return QualityWeak
	}
	return ""
}

func (w *qualityWatch) forgetLoss() { w.window, w.weak = nil, false }

func (w *qualityWatch) countLoss(stats meowcaller.MediaStats) {
	w.window = append(w.window, stats)
	if len(w.window) > lossTicks+1 {
		w.window = w.window[1:]
	}
	first := w.window[0]
	lost := stats.AudioLost - first.AudioLost
	all := stats.AudioPackets - first.AudioPackets + lost
	limit := lossWeak
	if w.weak {
		limit = lossGood
	}
	w.weak = all >= lossMin && float64(lost) >= limit*float64(all)
}

// settle keeps what is shown from flickering.
func (w *qualityWatch) settle(now string) string {
	rank := map[string]int{QualityWeak: 1, QualitySilent: 2, QualityReconnecting: 3}
	if w.better++; rank[now] >= rank[w.shown] || w.better >= qualitySettle {
		w.shown, w.better = now, 0
	}
	return w.shown
}

// Speaking lists who speaks right now: Person.JIDs, or Info.Peer in a call
// between two. It only reads memory.
func (m *Manager) Speaking() []string { return m.speakingAt(time.Now()) }

func (m *Manager) speakingAt(now time.Time) []string {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	call, live := m.call, m.mediaReady
	m.mu.Unlock()
	if !live {
		return nil
	}
	levels := callLevelsFn(call)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.call != call {
		return nil
	}
	m.status.hear(now, levels)
	if m.group == nil {
		if muted, _ := m.status.mutes.peer(); muted || len(m.status.spoke) == 0 {
			return nil
		}
		return []string{cmp.Or(m.peer, call.Peer().String())}
	}
	var out []string
	for _, p := range m.group.people {
		if _, speaks := m.status.spoke[p.JID]; speaks && p.State == PersonJoined && !m.status.mutes[p.JID] {
			out = append(out, p.JID)
		}
	}
	return out
}

// hear keeps in spoke who speaks at levels, or did a moment ago.
func (s *callStatus) hear(now time.Time, levels map[types.JID]float32) {
	for id, at := range s.spoke {
		if now.Sub(at) >= speakHold {
			delete(s.spoke, id)
		}
	}
	for who, level := range levels {
		id := who.ToNonAD().String()
		if _, speaks := s.spoke[id]; level >= speakStart || speaks && level >= speakKeep {
			if s.spoke == nil {
				s.spoke = map[string]time.Time{}
			}
			s.spoke[id] = now
		}
	}
}
