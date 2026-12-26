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
	// groupRingMax is how long a group call rings if nobody tells us that it
	// is over. No phone rings longer.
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
}

// groupCall is the current group call (guarded by Manager.mu).
type groupCall struct {
	jid    string
	people []Person // without the video part
	alone  *time.Timer
	ring   *time.Timer

	video map[string]*personVideo // whose pictures are decoded, by Person.JID
	more  map[string]waitingVideo // cameras beyond groupPictures
	seq   uint64                  // numbers the pictures of all people
	sweep *time.Timer
}

// close stops everything that belongs to an ended group call.
func (g *groupCall) close() {
	if g == nil {
		return
	}
	for _, t := range []*time.Timer{g.alone, g.ring, g.sweep} {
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

// peopleFrom lists everybody but ourselves.
func (m *Manager) peopleFrom(st meowcaller.GroupCallState) []Person {
	var self []types.JID
	if m.self != nil {
		self = m.self()
	}
	people := make([]Person, 0, len(st.Participants))
	for _, p := range st.Participants {
		me := slices.ContainsFunc(self, func(j types.JID) bool {
			j = j.ToNonAD()
			return !j.IsEmpty() && (j == p.JID.ToNonAD() || j == p.PN.ToNonAD())
		})
		if me {
			continue
		}
		person := Person{JID: p.JID.ToNonAD().String(), State: personState(p.State)}
		if !p.PN.IsEmpty() {
			person.Phone = p.PN.ToNonAD().String()
		}
		people = append(people, person)
	}
	return people
}

// newGroupCall is the group part of a call that is a group call from the start.
func (m *Manager) newGroupCall(st meowcaller.GroupCallState, jid string) *groupCall {
	return &groupCall{jid: jid, people: m.peopleFrom(st), video: map[string]*personVideo{}, more: map[string]waitingVideo{}}
}

// infoLocked is what the listener sees of the group call.
func (g *groupCall) infoLocked() *Group {
	if g == nil {
		return nil
	}
	out := &Group{JID: g.jid, People: slices.Clone(g.people)}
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

// aloneLocked: nobody else is in the call.
func (g *groupCall) aloneLocked() bool {
	return !slices.ContainsFunc(g.people, func(p Person) bool { return p.State == PersonJoined })
}

// PlaceGroup calls members, people of the WhatsApp group, in one call. Those
// who cannot be reached are left out.
func (m *Manager) PlaceGroup(ctx context.Context, group string, members []string, video bool) error {
	return m.start(ctx, group, video, func() (*meowcaller.Call, error) {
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
		call, err := placeGroupFn(ctx, m.client, targets, meowcaller.GroupCallOptions{GroupJID: group, Video: video})
		if err == nil && ctx.Err() != nil { // called off when the phones rang already
			_ = hangupFn(call)
			return nil, ctx.Err()
		}
		return call, err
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
	if m.group == nil {
		m.group = m.newGroupCall(st, "")
		m.limitRingLocked(call)
		// It would show everybody's pictures in turn.
		single, m.videoSink = m.videoSink, nil
		m.videoActive, m.videoFailed = false, false
		log.Printf("voip: call %s is a group call now", call.ID())
	} else {
		m.group.people = m.peopleFrom(st)
	}
	gone := m.group.dropAbsentLocked()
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

// watchAloneLocked ends a call that we placed or answered when nobody else is
// in it for groupAloneAfter: everybody has left, or nobody picked up. The
// server does not end it, and our microphone would stay open.
func (m *Manager) watchAloneLocked(call *meowcaller.Call) {
	g := m.group
	if g == nil || m.media != call {
		return
	}
	if !g.aloneLocked() {
		if g.alone != nil {
			g.alone.Stop()
			g.alone = nil
		}
		return
	}
	if g.alone != nil {
		return
	}
	var timer *time.Timer
	timer = time.AfterFunc(groupAloneAfter, func() {
		m.mu.Lock()
		over := m.call != call || m.group != g || g.alone != timer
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

// limitRingLocked stops the ringing of an incoming group call after
// groupRingMax.
func (m *Manager) limitRingLocked(call *meowcaller.Call) {
	if m.direction != "incoming" {
		return
	}
	m.group.ring = time.AfterFunc(groupRingMax, func() {
		if m.stopRinging(call, "timeout") {
			log.Printf("voip: call %s rang for too long", call.ID())
		}
	})
}

// stopRinging forgets call if it is a group call that rings, without a word to
// the server: a linked device that rejects or ends the call ends the ringing on
// the user's phone too. It reports whether call was one.
func (m *Manager) stopRinging(call *meowcaller.Call, reason string) bool {
	m.mu.Lock()
	if m.call != call || m.group == nil || m.direction != "incoming" || m.media == call || m.answering {
		m.mu.Unlock()
		return false
	}
	missed := m.missed
	old := m.clearLocked()
	m.mu.Unlock()
	old.close()
	missed(reason)
	return true
}

// Leave ends the current call because the app quits or the account is logged
// out, and tells the user of nothing any more. A group call that only rings is
// left to the user's phone.
func (m *Manager) Leave() error {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	m.onNotice = nil
	call := m.call
	m.mu.Unlock()
	if call == nil || m.stopRinging(call, "left") {
		return nil
	}
	return hangupFn(call)
}

// Notice is a group call that cannot be answered on this device, because
// WhatsApp only announced it here or because we are in another call.
type Notice struct {
	CallID   string
	GroupJID string // "" for hand-picked people
	Caller   string
	Video    bool
	At       time.Time // when it began, by the server's clock
	Over     bool      // a call that was reported before is over
}

// heardCall is a group call that this device was told about.
type heardCall struct {
	Notice
	id      string
	group   string
	ended   bool      // over for us, or dealt with on another device
	endedAt time.Time // by the server's clock
	engaged bool      // it rings here
	told    bool      // the user knows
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
	c := &heardCall{id: meta.CallID, Notice: Notice{CallID: meta.CallID, Video: video, At: meta.Timestamp}}
	if !caller.IsEmpty() {
		c.Caller = caller.ToNonAD().String()
	}
	if !meta.GroupJID.IsEmpty() {
		c.group = meta.GroupJID.ToNonAD().String()
		c.GroupJID = c.group
	}
	m.heard = append(m.heard, c)
	if n := len(m.heard) - maxHeardCalls; n > 0 {
		m.heard = slices.Delete(m.heard, 0, n)
	}
	return c
}

// onCallEvent sees whatsmeow's call events before the library does.
func (m *Manager) onCallEvent(ev any) {
	switch ev := ev.(type) {
	case *events.CallOffer:
		m.noteOffer(ev)
	case *events.CallOfferNotice:
		if ev.Type != "group" && ev.GroupJID.IsEmpty() {
			return
		}
		m.mu.Lock()
		c := m.hearLocked(ev.BasicCallMeta, ev.Media == "video")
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
	snapshot, group, err := signaling.ParseGroupInviteSnapshot(ev.Data)
	if err != nil || !group {
		return
	}
	meta := ev.BasicCallMeta
	if meta.GroupJID.IsEmpty() {
		meta.GroupJID = snapshot.GroupJID
	}
	attrs := ev.Data.AttrGetter()
	ended := attrs.OptionalString("is_call_ended") == "1" || attrs.OptionalString("terminate_reason") != ""
	m.mu.Lock()
	c := m.hearLocked(meta, signaling.OfferHasVideo(ev.Data))
	if ended {
		c.endLocked(meta.Timestamp)
	} else {
		c.ringLocked(meta.Timestamp)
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
	tell := c.told && !c.ended && fn != nil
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
	if c.told || c.waiting || c.engaged || c.ended {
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
	busy := m.call != nil && !callEndedFn(m.call)
	if busy && m.call.ID() == o.CallID {
		// The offer of the call we have, once more. The library would put a new
		// call in its place, and ours would never end.
		return false
	}
	if !o.Group {
		return true
	}
	c := m.heardLocked(o.CallID)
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
