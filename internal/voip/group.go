package voip

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"time"

	meowcaller "github.com/purpshell/meowcaller"
	"github.com/purpshell/meowcaller/signaling"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// Group calls. The library talks to the server and mixes the sound; this file
// keeps who is in the call, and group_video.go their pictures.

// What a person does in a group call.
const (
	PersonRinging = "ringing" // called, did not pick up yet
	PersonJoined  = "joined"
	PersonLeft    = "left" // declined, did not answer, or left
)

const (
	// A group call has to be placed to this many others.
	MinGroupPeople = 2
	MaxGroupPeople = 31
	// maxHeardCalls is how many group calls are remembered. The peers decide
	// how many there are.
	maxHeardCalls = 32
)

var (
	ErrTooFewPeople  = errors.New("voip: a group call needs at least two others who can be reached")
	ErrTooManyPeople = errors.New("voip: too many people for a group call")
)

// Variables for the tests.
var (
	// groupAloneAfter is how long we stay in a group call without anybody
	// else: about as long as the others' phones ring.
	groupAloneAfter = 60 * time.Second
	// noticeDelay is how long an announced group call may take to ring here
	// before the user is told that it cannot be answered here.
	noticeDelay = 3 * time.Second
	// groupRingMax is how long a call rings or waits, also one between two, if
	// nobody tells us that it is over. No phone rings longer.
	groupRingMax = 90 * time.Second

	placeGroupFn = func(ctx context.Context, c *meowcaller.Client, targets []string, opts meowcaller.GroupCallOptions) (*meowcaller.Call, error) {
		return c.GroupCallWithOptions(ctx, targets, opts)
	}
	reachableFn = func(ctx context.Context, wa *whatsmeow.Client, members []string) ([]string, error) {
		return reachable(ctx, wa, wa.Store.LIDs.GetLIDForPN, members)
	}
)

// Group is the group part of a call's Info. A Group that was handed out never
// changes.
type Group struct {
	JID    string   `json:"jid"`    // the WhatsApp group; "" for hand-picked people
	People []Person `json:"people"` // everybody but us, as the server lists them
	// VoiceChat: nobody is rung (voice_chat.go). Whoever is not in it has
	// PersonLeft.
	VoiceChat bool `json:"voice_chat"`
	// Open: WhatsApp has the voice chat, others can join it.
	Open bool `json:"open"`
}

// Person is somebody else in a group call.
type Person struct {
	JID        string `json:"jid"`
	Phone      string `json:"phone"` // the JID with their phone number, "" if not known
	State      string `json:"state"`
	Video      bool   `json:"video"` // their camera is on
	VideoError bool   `json:"video_error"`
	// VideoWaits: it is on, but so many others' are shown that this one is not.
	VideoWaits bool `json:"video_waits"`
	Muted      bool `json:"muted"` // their microphone is off, as far as we were told
	HandRaised bool `json:"hand_raised"`
	Sharing    bool `json:"sharing"` // their video shows their screen
	// Guest: they joined by a link, without an account.
	Guest bool `json:"guest"`
	// Name is what they call themselves, as WhatsApp sent it: anything at all.
	Name string `json:"name"`
}

// groupCall is the current group call (guarded by Manager.mu).
type groupCall struct {
	jid       string
	voiceChat bool
	answered  bool     // the server has said who is in it
	people    []Person // without the video part
	alone     *time.Timer

	video map[string]*personVideo // whose pictures are decoded, by Person.JID
	more  map[string]waitingVideo // cameras beyond placesLocked
	seq   uint64                  // numbers the pictures of all people
	sweep *time.Timer

	places uint64                            // how many were given away in this call
	server []meowcaller.GroupCallParticipant // its latest list (people.go)
}

// close stops everything that belongs to an ended group call.
func (g *groupCall) close() {
	if g == nil {
		return
	}
	for _, t := range []*time.Timer{g.alone, g.sweep} {
		if t != nil {
			t.Stop()
		}
	}
	for _, v := range g.video {
		_ = v.rx.Close()
	}
}

// personState maps the server's participant states. Only "connected" counts as
// being in the call; a state we do not know is certainly not that.
func personState(raw string) string {
	switch raw {
	case "connected":
		return PersonJoined
	case "", "selected", "outgoing", "invited", "receipt", "ringing", "preaccept":
		return PersonRinging
	}
	return PersonLeft
}

// isSelf reports whether jid is this account.
func (m *Manager) isSelf(jid types.JID) bool {
	jid = jid.ToNonAD()
	return !jid.IsEmpty() && m.self != nil && slices.ContainsFunc(m.self(), func(j types.JID) bool { return j.ToNonAD() == jid })
}

// peopleFrom lists everybody but ourselves.
func (m *Manager) peopleFrom(st meowcaller.GroupCallState, voiceChat bool) []Person {
	people := make([]Person, 0, len(st.Participants))
	for _, p := range st.Participants {
		if m.isSelf(p.JID) || m.isSelf(p.PN) {
			continue
		}
		person := Person{JID: p.JID.ToNonAD().String(), State: personState(p.State), Guest: p.Guest, Name: p.Name}
		if person.State == PersonRinging && (voiceChat || p.Error != 0) {
			person.State = PersonLeft // may join, but is not rung; or could not be
		}
		if !p.PN.IsEmpty() {
			person.Phone = p.PN.ToNonAD().String()
		}
		people = append(people, person)
	}
	return people
}

// newGroupCall is the group part of a call that is a group call from the start.
func (m *Manager) newGroupCall(st meowcaller.GroupCallState, jid string, voiceChat bool) *groupCall {
	return &groupCall{jid: jid, voiceChat: voiceChat, people: m.peopleFrom(st, voiceChat), server: slices.Clone(st.Participants), video: map[string]*personVideo{}, more: map[string]waitingVideo{}}
}

// infoLocked is what the listener sees of the group call.
func (g *groupCall) infoLocked() *Group {
	if g == nil {
		return nil
	}
	out := &Group{JID: g.jid, VoiceChat: g.voiceChat, Open: g.voiceChat && g.answered, People: slices.Clone(g.people)}
	for i := range out.People {
		p := &out.People[i]
		if v := g.video[p.JID]; v != nil {
			p.Video, p.VideoError = true, v.failed
		} else if w, on := g.more[p.JID]; on {
			p.Video, p.VideoError, p.VideoWaits = true, w.failed, true
		}
	}
	return out
}

// fromServer tells the server's word on a call that we placed from the library's
// own list of those we asked for, which it reports before.
func fromServer(st meowcaller.GroupCallState) bool {
	return slices.ContainsFunc(st.Participants, func(p meowcaller.GroupCallParticipant) bool { return p.State != "outgoing" })
}

// aloneLocked: nobody else is in the call.
func (g *groupCall) aloneLocked() bool {
	return !slices.ContainsFunc(g.people, func(p Person) bool { return p.State == PersonJoined })
}

// PlaceGroup calls members, people of the WhatsApp group, in one call. Those
// who cannot be reached are left out. A tied call is the group's own to
// WhatsApp too, which refuses that (error 412) in a group with more people than
// a call has room for. Otherwise those called do not see which group it is of.
func (m *Manager) PlaceGroup(ctx context.Context, group string, members []string, video, tied bool) error {
	opts := meowcaller.GroupCallOptions{Video: video}
	if tied {
		opts.GroupJID = group
	}
	return m.placeGroup(ctx, group, members, opts)
}

func (m *Manager) placeGroup(ctx context.Context, group string, members []string, opts meowcaller.GroupCallOptions) error {
	return m.start(ctx, group, opts.Video, func() (*meowcaller.Call, error) {
		if len(members) > MaxGroupPeople {
			return nil, ErrTooManyPeople
		}
		if len(members) < MinGroupPeople {
			return nil, ErrTooFewPeople
		}
		targets, err := reachableFn(ctx, m.wa, members)
		if err != nil {
			return nil, fmt.Errorf("look up the people to call: %w", err)
		}
		if len(targets) < MinGroupPeople {
			return nil, ErrTooFewPeople
		}
		call, err := placeGroupFn(ctx, m.client, targets, opts)
		if err != nil {
			return nil, err
		}
		if ctx.Err() != nil { // called off when the phones rang already
			_ = hangupFn(call)
			return nil, ctx.Err()
		}
		if opts.VoiceChat {
			m.rememberVoiceChat(call, group)
		}
		return call, nil
	})
}

// directory is the part of the whatsmeow client that finds people.
type directory interface {
	GetUserInfo(ctx context.Context, jids []types.JID) (map[types.JID]types.UserInfo, error)
	GetUserDevices(ctx context.Context, jids []types.JID) ([]types.JID, error)
}

// reachable returns the LIDs of those members who have a device to call. One
// person without any would make the library refuse the whole call.
func reachable(ctx context.Context, dir directory, lidOf func(context.Context, types.JID) (types.JID, error), members []string) ([]string, error) {
	lids := make([]types.JID, len(members))
	var ask []types.JID
	for i, s := range members {
		j, err := types.ParseJID(s)
		if err != nil || j.User == "" {
			continue
		}
		j = j.ToNonAD()
		if j.Server != types.HiddenUserServer {
			lid, err := lidOf(ctx, j)
			if err != nil || lid.IsEmpty() {
				ask = append(ask, j)
				continue
			}
			j = lid.ToNonAD()
		}
		lids[i] = j
	}
	if len(ask) > 0 {
		infos, err := dir.GetUserInfo(ctx, ask)
		if err != nil {
			return nil, err
		}
		for i, s := range members {
			if j, err := types.ParseJID(s); err == nil && lids[i].IsEmpty() {
				lids[i] = infos[j.ToNonAD()].LID.ToNonAD()
			}
		}
	}
	var users []types.JID
	for _, j := range lids {
		if !j.IsEmpty() && !slices.Contains(users, j) {
			users = append(users, j)
		}
	}
	if len(users) == 0 {
		return nil, nil
	}
	devices, err := dir.GetUserDevices(ctx, users)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, j := range users {
		if slices.ContainsFunc(devices, func(d types.JID) bool { return d.ToNonAD() == j }) {
			out = append(out, j.String())
		}
	}
	return out, nil
}

// onGroupState follows who is in the call. It also comes when somebody is added
// to a call between two, which is a group call from then on.
func (m *Manager) onGroupState(call *meowcaller.Call, st meowcaller.GroupCallState) {
	m.mu.Lock()
	if m.call != call {
		m.mu.Unlock()
		return
	}
	var single *videoReceiver
	before := slices.Clone(m.inCallLocked(call))
	if m.group == nil {
		jid, voiceChat := "", false
		if c := m.heardLocked(call.ID()); c != nil { // it rang before anybody in it was known
			jid, voiceChat = c.group, c.VoiceChat
		}
		m.group = m.newGroupCall(meowcaller.GroupCallState{}, jid, voiceChat)
		// It would show everybody's pictures in turn.
		single, m.videoSink = m.videoSink, nil
		m.videoActive, m.videoFailed = false, false
		m.wakeLocked() // askForVideo: nobody answers any more
		log.Printf("voip: call %s is a group call now", call.ID())
	}
	m.peopleSaidLocked(call, st, before)
	if g := m.group; g.voiceChat && !g.answered && fromServer(st) {
		g.answered = true
		g.stopAloneLocked() // from here on it may take long
	}
	gone := m.group.dropAbsentLocked()
	m.forgetSharesLocked(m.group.people)
	m.watchAloneLocked(call)
	m.mu.Unlock()
	if single != nil {
		call.ReceiveVideo(nil)
		_ = single.Close()
	}
	for _, rx := range gone {
		_ = rx.Close()
	}
	m.notify()
}

func (g *groupCall) stopAloneLocked() {
	if g.alone != nil {
		g.alone.Stop()
		g.alone = nil
	}
}

// watchAloneLocked ends a call that we placed or answered when nobody else is
// in it for groupAloneAfter (a voice chat, once the server knows it: voiceChatAloneAfter): everybody has
// left, or nobody picked up. The server does not end it, and our microphone
// would stay open.
func (m *Manager) watchAloneLocked(call *meowcaller.Call) {
	g := m.group
	if g == nil || m.media != call {
		return
	}
	if !g.aloneLocked() {
		g.stopAloneLocked()
		return
	}
	if g.alone != nil {
		return
	}
	limit := groupAloneAfter
	if g.voiceChat && g.answered || m.link != nil { // nobody was called: others come when they like
		limit = voiceChatAloneAfter
	}
	var timer *time.Timer
	timer = time.AfterFunc(limit, func() {
		m.mu.Lock()
		over := m.call != call || m.group != g || g.alone != timer
		if !over && g.voiceChat && !g.answered {
			m.endReason = EndNoReply
		}
		m.mu.Unlock()
		if over {
			return
		}
		log.Printf("voip: nobody else is in call %s, leaving", call.ID())
		if err := hangupFn(call); err != nil {
			log.Printf("voip: leave call %s: %v", call.ID(), err)
		}
	})
	g.alone = timer
}

// limitRingLocked drops call, which begins to ring or to wait, if it still does
// after groupRingMax.
func (m *Manager) limitRingLocked(call *meowcaller.Call) {
	var t *time.Timer
	t = time.AfterFunc(groupRingMax, func() {
		if m.stopRinging(call, "timeout") {
			log.Printf("voip: call %s rang for too long", call.ID())
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.unansweredLocked(call) { // it is just being answered, which may fail
			t.Reset(ringAgain)
		}
	})
}

// unansweredLocked reports whether call is here, but nobody has taken it yet.
func (m *Manager) unansweredLocked(call *meowcaller.Call) bool {
	return m.call == call && m.direction == "incoming" && m.media != call ||
		m.taking != nil && m.taking.call == call ||
		slices.ContainsFunc(m.waiting, func(w *waitingCall) bool { return w.call == call })
}

// ringsLocked reports whether call is the current one and only rings.
func (m *Manager) ringsLocked(call *meowcaller.Call) bool {
	return m.call == call && m.direction == "incoming" && m.media != call && !m.answeredLocked()
}

// stopRinging forgets call if it rings, or waits, without a word to the server: a
// linked device that rejects or ends the call ends the ringing on the user's
// phone too. It reports whether call rang.
func (m *Manager) stopRinging(call *meowcaller.Call, reason string) bool {
	m.mu.Lock()
	r := m.recordOfLocked(call)
	if r == nil || !m.ringsLocked(call) && m.waitsLocked(r) < 0 {
		m.mu.Unlock()
		return false
	}
	e := m.overLocked(r, reason)
	m.mu.Unlock()
	m.conclude(e)
	return true
}

// leaveMax is how long Leave waits for WhatsApp to be told. (A variable for the
// tests.)
var leaveMax = 3 * time.Second

var errStuck = errors.New("voip: the connection is stuck")

// Leave ends the current call because the app quits or the account is logged
// out, and tells the user of nothing any more. Whoever rings, or waits, is left
// to the user's phone. There are no calls here after that. When it returns,
// nothing is open and the history is complete; it does not wait long for the
// network.
func (m *Manager) Leave() error {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	m.left = true
	m.onNotice, m.onMissed = nil, nil
	call, record := m.call, m.record
	if w := m.taking; w != nil && call != w.call && !w.record.over { // its turn does not come any more
		m.waiting = append(slices.Clone(m.waiting), w)
	}
	m.mu.Unlock()
	m.dropWaiting()
	if call == nil || m.leaveRinging(call) {
		return nil
	}
	m.callOver(record, EndHangup) // before anything that can take time
	told := make(chan error, 1)
	go func() { told <- hangupFn(call) }()
	select {
	case err := <-told:
		return err
	case <-time.After(leaveMax):
		return errStuck
	}
}

// leaveRinging leaves call to the user's phone if it rings. It reports false when
// call is to be hung up: we placed or answered it, and it is not over.
func (m *Manager) leaveRinging(call *meowcaller.Call) bool {
	if m.stopRinging(call, endLeft) {
		return true
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.call != call
}

// Notice is a group call that cannot be answered on this device, because
// WhatsApp only announced it here or because we are in another call.
type Notice struct {
	CallID    string
	GroupJID  string // "" for hand-picked people
	Caller    string
	Video     bool
	VoiceChat bool
	At        time.Time // when it began, by the server's clock
	Over      bool      // a call that was reported before is over
	Left      bool      // a voice chat that goes on, but without us from now on
}

// heardCall is a group call that this device was told about.
type heardCall struct {
	Notice
	id      string
	group   string
	ended   bool      // over for us, or dealt with on another device
	endedAt time.Time // by the server's clock
	engaged bool      // it rings here
	wave    bool      // the latest offer only announces a voice chat
	invited time.Time // when somebody in the voice chat last began to ring us
	own     bool      // the user started it, on another device
	told    bool      // the user knows
	earlier bool      // they knew before it was news again
	waiting bool      // for noticeDelay
}

// endLocked: the call is over for us at this time.
func (c *heardCall) endLocked(at time.Time) {
	c.ended = true
	if at.After(c.endedAt) {
		c.endedAt = at
	}
}

// ringLocked: the server says that the call rings, at this time. Somebody in it
// can ring us again after it was over for us; the call's ID stays the same.
func (c *heardCall) ringLocked(at time.Time) {
	if c.ended && at.After(c.endedAt) {
		c.ended, c.engaged, c.told = false, false, false
		c.At = at
	}
}

// SetOnNotice sets who is told of the group calls that cannot be answered here.
func (m *Manager) SetOnNotice(fn func(Notice)) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.onNotice = fn
	m.mu.Unlock()
}

func (m *Manager) heardLocked(id string) *heardCall {
	for _, c := range m.heard {
		if c.id == id {
			return c
		}
	}
	return nil
}

// hearLocked returns the record of a group call, a new one if need be.
func (m *Manager) hearLocked(meta types.BasicCallMeta, video bool) *heardCall {
	if c := m.heardLocked(meta.CallID); c != nil {
		return c
	}
	caller := meta.CallCreator
	if caller.IsEmpty() {
		caller = meta.From
	}
	c := &heardCall{id: meta.CallID, own: m.isSelf(caller), Notice: Notice{CallID: meta.CallID, Video: video, At: meta.Timestamp}}
	if !caller.IsEmpty() {
		c.Caller = caller.ToNonAD().String()
	}
	if !meta.GroupJID.IsEmpty() {
		c.group = meta.GroupJID.ToNonAD().String()
		c.GroupJID = c.group
	}
	m.addHeardLocked(c)
	return c
}

func (m *Manager) addHeardLocked(c *heardCall) {
	m.heard = append(m.heard, c)
	if n := len(m.heard) - maxHeardCalls; n > 0 {
		m.heard = slices.Delete(m.heard, 0, n)
	}
}

// onCallEvent sees whatsmeow's call events before the library does.
func (m *Manager) onCallEvent(ev any) {
	m.onCallOver(ev)
	switch ev := ev.(type) {
	case *events.CallOffer:
		m.noteOffer(ev)
	case *events.CallOfferNotice:
		if ev.Type != "group" && ev.GroupJID.IsEmpty() {
			return
		}
		m.mu.Lock()
		c := m.hearLocked(ev.BasicCallMeta, ev.Media == "video")
		if voiceChat, _ := voiceChatMarks(ev.Data); voiceChat {
			c.VoiceChat = true
		}
		c.ringLocked(ev.Timestamp)
		m.noticeLocked(c)
		m.mu.Unlock()
	case *events.CallTerminate:
		m.noteEnd(ev.CallID, ev.Timestamp)
	}
}

// noteOffer remembers what the library does not pass on: the group a call
// belongs to, and whether it is over already.
func (m *Manager) noteOffer(ev *events.CallOffer) {
	voiceChat, wave := voiceChatMarks(ev.Data)
	snapshot, group, err := signaling.ParseGroupInviteSnapshot(ev.Data)
	if (err != nil || !group) && !wave { // an announcement may list nobody
		return
	}
	meta := ev.BasicCallMeta
	if meta.GroupJID.IsEmpty() && snapshot != nil {
		meta.GroupJID = snapshot.GroupJID
	}
	attrs := ev.Data.AttrGetter()
	ended := attrs.OptionalString("is_call_ended") == "1" || attrs.OptionalString("terminate_reason") != ""
	m.mu.Lock()
	c := m.hearLocked(meta, signaling.OfferHasVideo(ev.Data))
	c.VoiceChat, c.wave = c.VoiceChat || voiceChat, wave
	if ended {
		m.mu.Unlock()
		m.noteEnd(ev.CallID, meta.Timestamp)
		return
	}
	c.ringLocked(meta.Timestamp)
	switch {
	case wave:
		m.noticeLocked(c)
	case voiceChat && meta.Timestamp.Sub(c.invited) > groupRingMax: // no repetition
		c.invited, c.At = meta.Timestamp, meta.Timestamp
		if m.call == nil || m.call.ID() != c.id {
			// Known, or left before: news all the same.
			c.earlier, c.told, c.engaged = c.earlier || c.told, false, false
		}
	}
	m.mu.Unlock()
}

// noteEnd: a call is over. Who was told of it is told that too.
func (m *Manager) noteEnd(id string, at time.Time) {
	m.mu.Lock()
	c, fn := m.heardLocked(id), m.onNotice
	if c == nil {
		m.mu.Unlock()
		return
	}
	tell := (c.told || c.earlier) && !c.ended && fn != nil
	c.earlier = false
	c.endLocked(at)
	n := c.Notice
	m.mu.Unlock()
	if tell {
		n.Over = true
		go func() {
			m.noticeMu.Lock() // the beginning is told first
			defer m.noticeMu.Unlock()
			fn(n)
		}()
	}
}

// noticeLocked tells the user of a call that does not ring here, unless it does
// so, or ends, within noticeDelay.
func (m *Manager) noticeLocked(c *heardCall) {
	if c.told || c.waiting || c.engaged || c.ended || c.own {
		return
	}
	c.waiting = true
	time.AfterFunc(noticeDelay, func() {
		m.noticeMu.Lock()
		defer m.noticeMu.Unlock()
		m.mu.Lock()
		c.waiting = false
		fn := m.onNotice
		tell := !c.told && !c.engaged && !c.ended && fn != nil
		c.told = c.told || tell
		n := c.Notice
		m.mu.Unlock()
		if tell {
			fn(n)
		}
	})
}

// engage decides whether the library takes up an incoming offer at all.
// Refused, the offer is neither decrypted nor answered in any way, so the
// user's phone goes on ringing. It runs on whatsmeow's event dispatch: it must
// not block.
func (m *Manager) engage(o meowcaller.IncomingOffer) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.left {
		return false
	}
	busy := m.busyLocked()
	if m.call != nil && !callEndedFn(m.call) && m.call.ID() == o.CallID {
		// The offer of the call we have, once more. The library would put a new
		// call in its place, and ours would never end.
		return false
	}
	if m.waitingLocked(o.CallID) != nil {
		return false // likewise
	}
	c := m.heardLocked(o.CallID)
	if c != nil && c.wave {
		return false
	}
	if !o.Group {
		// One between two rings once: this is its offer once more, and what became
		// of it is in the history already.
		r := m.recordLocked(o.CallID)
		return r == nil || !r.over && !callEndedFn(r.call)
	}
	if c != nil && c.ended {
		return false
	}
	if busy {
		if c != nil {
			m.noticeLocked(c)
		}
		return false
	}
	if c != nil {
		c.engaged = true
	}
	return true
}
