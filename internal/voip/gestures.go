package voip

import (
	"errors"
	"slices"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	meowcaller "github.com/purpshell/meowcaller"
)

// Reactions and raised hands: what people in a call tell each other without
// speaking.

const (
	// reactionGap is the least time between two reactions of one person that
	// are passed on, reactionsPerSecond how many there are of everybody. The
	// others decide how many they send.
	reactionGap        = 250 * time.Millisecond
	reactionsPerSecond = 16
	// reactionBacklog is how many wait for a listener that is busy.
	reactionBacklog = 16
	// maxEmoji is the longest emoji in bytes; a family has 25, a flag of a part
	// of a country 28.
	maxEmoji = 40
)

// ErrNoEmoji: a reaction is a single emoji.
var ErrNoEmoji = errors.New("voip: not an emoji")

// Variables for the tests.
var (
	reactFn     = func(c *meowcaller.Call, emoji string) error { return c.SendReaction(emoji) }
	raiseHandFn = func(c *meowcaller.Call, raised bool) error { return c.SetHandRaised(raised) }
)

// Reaction is an emoji that somebody else in the call sent.
type Reaction struct {
	CallID string
	Person string // Person.JID; "" in a call between two
	Emoji  string
}

// gestures is guarded by Manager.mu, except handMu.
type gestures struct {
	handMu  sync.Mutex // orders what the server is told about our hand
	raised  bool       // our hand
	onReact func(Reaction)
	waiting []Reaction
	telling bool // somebody hands them on
	last    map[string]time.Time
	second  time.Time // when the current one began, and how many it had
	count   int
}

// clearLocked forgets the gestures of an ended call.
func (g *gestures) clearLocked() {
	g.raised, g.waiting, g.last, g.count = false, nil, nil, 0
}

// SetOnReaction sets who is told of the others' reactions. fn is never called
// twice at the same time.
func (m *Manager) SetOnReaction(fn func(Reaction)) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.gestures.onReact = fn
	m.mu.Unlock()
}

// watchGestures registers for the gestures of call.
func (m *Manager) watchGestures(call *meowcaller.Call) {
	call.OnReaction(func(r meowcaller.CallReaction) { m.onReaction(call, r) })
	call.OnHandRaise(func(st meowcaller.HandRaiseState) { m.onHand(call, st) })
}

// onReaction runs in the loop that receives the call's sound: it must not wait
// for anybody.
func (m *Manager) onReaction(call *meowcaller.Call, r meowcaller.CallReaction) {
	if r.Removed || !isEmoji(r.Emoji) {
		return
	}
	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	g := &m.gestures
	if m.call != call || g.onReact == nil || m.isSelf(r.Sender) {
		return
	}
	out := Reaction{CallID: call.ID(), Emoji: r.Emoji}
	if m.group != nil {
		out.Person = m.group.personLocked(r.Sender.ToNonAD().String())
	}
	if !g.roomLocked(out.Person, now) {
		return
	}
	g.waiting = append(g.waiting, out)
	if !g.telling {
		g.telling = true
		go m.tellReactions()
	}
}

// roomLocked: another reaction of person can be passed on.
func (g *gestures) roomLocked(person string, now time.Time) bool {
	if now.Sub(g.second) >= time.Second {
		g.second, g.count = now, 0
	}
	if now.Sub(g.last[person]) < reactionGap || g.count >= reactionsPerSecond || len(g.waiting) >= reactionBacklog {
		return false
	}
	if g.last == nil {
		g.last = map[string]time.Time{}
	}
	g.last[person] = now
	g.count++
	return true
}

func (m *Manager) tellReactions() {
	for {
		m.mu.Lock()
		g := &m.gestures
		if len(g.waiting) == 0 {
			g.telling = false
			m.mu.Unlock()
			return
		}
		r, fn := g.waiting[0], g.onReact
		g.waiting = g.waiting[1:]
		m.mu.Unlock()
		if fn != nil {
			fn(r)
		}
	}
}

// SendReaction shows an emoji to the others in the call id. It takes about half
// a second: the library sends it several times over, packets get lost.
func (m *Manager) SendReaction(id, emoji string) error {
	if !isEmoji(emoji) {
		return ErrNoEmoji
	}
	call, err := m.running(id)
	if err != nil {
		return err
	}
	return reactFn(call, emoji)
}

// RaiseHand raises or lowers our hand in the group call id.
func (m *Manager) RaiseHand(id string, raised bool) error {
	call, err := m.running(id)
	if err != nil {
		return err
	}
	m.gestures.handMu.Lock()
	defer m.gestures.handMu.Unlock()
	if err := raiseHandFn(call, raised); err != nil {
		return err
	}
	if !m.ownHand(call, raised) {
		return ErrNoActiveCall
	}
	return nil
}

// ownHand notes what became of our hand; false if call is over.
func (m *Manager) ownHand(call *meowcaller.Call, raised bool) bool {
	m.mu.Lock()
	current, changed := m.call == call, m.gestures.raised != raised
	if current {
		m.gestures.raised = raised
	}
	m.mu.Unlock()
	if current && changed {
		m.notify()
	}
	return current
}

// onHand follows the hands in a group call; the library tells us of ours too.
func (m *Manager) onHand(call *meowcaller.Call, st meowcaller.HandRaiseState) {
	if m.isSelf(st.Participant) {
		m.ownHand(call, st.Raised)
		return
	}
	who := st.Participant.ToNonAD()
	m.mu.Lock()
	if m.call != call || m.group == nil {
		m.mu.Unlock()
		return
	}
	i := slices.IndexFunc(m.group.server, func(p meowcaller.GroupCallParticipant) bool { return p.JID.ToNonAD() == who })
	if i < 0 || m.group.server[i].HandRaised == st.Raised {
		m.mu.Unlock()
		return
	}
	m.group.server[i].HandRaised = st.Raised
	m.settleLocked(m.group.people)
	m.mu.Unlock()
	m.notify()
}

// isEmoji tells an emoji from other text, which a reaction may contain as well.
// It asks for the kind of its characters only, so an emoji that is newer than
// this program counts too.
func isEmoji(s string) bool {
	if len(s) > maxEmoji || !utf8.ValidString(s) {
		return false
	}
	picture := false
	for _, r := range s {
		switch {
		case r == '\u200d', r == '\ufe0f', unicode.Is(unicode.Mn, r), r >= 0xe0020 && r <= 0xe007f: // joins and variants
		case r == '\u20e3', r == '\u2139': // the frame of a key, the information sign
			picture = true
		case r >= '0' && r <= '9', r == '#', r == '*': // in such a frame
		case r == utf8.RuneError:
			return false
		case unicode.IsSymbol(r) && r > unicode.MaxASCII, r == '\u203c', r == '\u2049', r == '\u3030', r == '\u303d':
			picture = true
		default:
			return false
		}
	}
	return picture
}
