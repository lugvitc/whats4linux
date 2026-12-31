package fake

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

var _ model.CallGroupService = (*Backend)(nil)

// groupState is the group call part of the Backend (guarded by its mu).
type groupState struct {
	unreachable map[string]bool // SimulateUnreachable
	refuse      string          // SimulateVoiceChatRefusal
	seqs        map[string]int  // CallPerson.ID -> pictures made, while the camera is on
	notices     int
	pictures    int                      // SetCallPictures; 0: groupCallPictures
	open        map[string]openVoiceChat // call ID -> voice chats to join
	joinRefused bool                     // SimulateVoiceChatJoinRefused
	speaking    []string                 // SimulateSpeaking
	reactions   []string                 // SendCallReaction
}

// Everybody picks up one after the other, except those who decline; in a video
// call most have their camera on.
func groupCallDeclines(i int) bool { return i%5 == 4 }
func groupCallNoCamera(i int) bool { return i%3 == 2 }

// PlaceGroupCall calls members of a group: calling, ringing, then active with
// the first of them, the others following one StatusStep apart.
func (b *Backend) PlaceGroupCall(ctx context.Context, group string, members []string, video bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !strings.HasSuffix(group, "@g.us") {
		return fmt.Errorf("fake: %q is not a group: %w", group, model.ErrInvalid)
	}
	if n := len(members); n < model.MinGroupCall || n > model.MaxGroupCall {
		return fmt.Errorf("fake: group call to %d people: %w", n, model.ErrInvalid)
	}
	for _, m := range members {
		if !userJID(m) || m == selfJID {
			return fmt.Errorf("fake: call target %q: %w", m, model.ErrInvalid)
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.netLocked(); err != nil {
		return err
	}
	if _, ok := b.chats[group]; !ok {
		return errUnknownChat(group)
	}
	if b.callBusyLocked() {
		return fmt.Errorf("fake: a call is in progress: %w", model.ErrNotAllowed)
	}
	var who []string
	for _, m := range members {
		if !b.group.unreachable[m] {
			who = append(who, m)
		}
	}
	if len(who) < model.MinGroupCall {
		return fmt.Errorf("fake: %w", model.ErrTooFewReachable)
	}
	b.newGroupCallLocked(group, group, model.CallOutgoing, video, who)
	if video {
		b.wantCameraLocked()
	}
	b.setCallLocked(model.CallStateCalling)
	b.walkCallLocked(b.call.ID, model.CallStateRinging, model.CallStateActive)
	return nil
}

// StartVoiceChat starts the voice chat of a group: open a StatusStep later,
// active once the first member joins, the others following one StatusStep
// apart. Some stay away.
func (b *Backend) StartVoiceChat(ctx context.Context, group string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !strings.HasSuffix(group, "@g.us") {
		return fmt.Errorf("fake: %q is not a group: %w", group, model.ErrInvalid)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.netLocked(); err != nil {
		return err
	}
	if _, ok := b.chats[group]; !ok {
		return errUnknownChat(group)
	}
	if b.callBusyLocked() {
		return fmt.Errorf("fake: a call is in progress: %w", model.ErrNotAllowed)
	}
	var who []string
	for _, m := range b.members[group] {
		if m.JID != selfJID && !b.group.unreachable[m.JID] && len(who) < model.MaxGroupCall {
			who = append(who, m.JID)
		}
	}
	if len(who) < model.MinGroupCall {
		return fmt.Errorf("fake: %w", model.ErrTooFewReachable)
	}
	b.newGroupCallLocked(group, group, model.CallOutgoing, false, who)
	b.voiceChatLocked()
	b.setCallLocked(model.CallStateCalling)
	if b.group.refuse != "" {
		b.refuseCallLocked(b.call.ID, b.group.refuse)
		return nil
	}
	b.walkCallLocked(b.call.ID, model.CallStateCalling, model.CallStateActive) // WhatsApp has it, then somebody joins
	return nil
}

// voiceChatLocked makes the group call that was just set up a voice chat.
// Caller holds b.mu.
func (b *Backend) voiceChatLocked() {
	b.call.Group.VoiceChat = true
	for i := range b.call.Group.People {
		b.call.Group.People[i].State = model.CallPersonLeft
	}
}

// SimulateVoiceChatRefusal has WhatsApp refuse the voice chats we start with a
// model.CallEnd... reason ("": no longer).
func (b *Backend) SimulateVoiceChatRefusal(reason string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.group.refuse = reason
}

// refuseCallLocked ends call id one StatusStep later. Caller holds b.mu.
func (b *Backend) refuseCallLocked(id, reason string) {
	b.wg.Add(1)
	go func() {
		defer b.wg.Done()
		select {
		case <-b.done:
			return
		case <-time.After(b.opts.StatusStep):
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.closed || b.call.ID != id || !b.callBusyLocked() {
			return
		}
		b.call.EndReason = reason
		b.setCallLocked(model.CallStateEnded)
		b.walkCallLocked(id, model.CallStateIdle)
	}()
}

// SimulateVoiceChatInvite makes caller, who is in the voice chat of a group,
// ring us. Ignored like SimulateIncomingCall.
func (b *Backend) SimulateVoiceChatInvite(group, caller string) {
	b.incomingGroupCall(group, caller, false, true)
}

// newGroupCallLocked starts a group call with everybody ringing. Caller holds
// b.mu.
func (b *Backend) newGroupCallLocked(group, peer, dir string, video bool, who []string) {
	b.newCallLocked(peer, dir, video)
	g := &model.CallGroup{JID: group}
	if dir == model.CallIncoming {
		g.Caller = b.callPersonNameLocked(peer)
	}
	for _, j := range who {
		g.People = append(g.People, model.CallPerson{ID: j, JID: j, Name: b.callPersonNameLocked(j), State: model.CallPersonRinging})
	}
	b.group.seqs = map[string]int{}
	b.call.ChatJID, b.call.Name = group, b.chats[group].Name
	b.call.VideoActive, b.call.Group = false, g
}

func (b *Backend) callPersonNameLocked(jid string) string {
	if n := b.contactNameLocked(jid); n != "" {
		return n
	}
	return phoneOf(jid)
}

// SimulateUnreachable makes people (only these) unreachable for group calls.
func (b *Backend) SimulateUnreachable(jids ...string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.group.unreachable = map[string]bool{}
	for _, j := range jids {
		b.group.unreachable[j] = true
	}
}

// SimulateIncomingGroupCall makes caller ring us in a call of a group. Ignored
// like SimulateIncomingCall.
func (b *Backend) SimulateIncomingGroupCall(group, caller string, video bool) {
	b.incomingGroupCall(group, caller, video, false)
}

func (b *Backend) incomingGroupCall(group, caller string, video, voiceChat bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.callBusyLocked() {
		return
	}
	if voiceChat {
		b.voiceChatOfLocked(group, caller)
		b.setCallLocked(model.CallStateRinging)
		return
	}
	who := []string{caller}
	for _, m := range b.members[group] {
		if m.JID != selfJID && m.JID != caller {
			who = append(who, m.JID)
		}
	}
	b.newGroupCallLocked(group, caller, model.CallIncoming, video, who)
	b.setPersonLocked(0, func(p *model.CallPerson) { p.State = model.CallPersonJoined })
	b.setCallLocked(model.CallStateRinging)
}

// setPersonLocked changes somebody in the current call; what was handed out
// stays as it is. Caller holds b.mu.
func (b *Backend) setPersonLocked(i int, change func(*model.CallPerson)) {
	g := *b.call.Group
	g.People = slices.Clone(g.People)
	p := &g.People[i]
	was := p.Video
	change(p)
	if p.State != model.CallPersonJoined {
		p.Video, p.HandRaised, p.Sharing = false, false, false
	}
	p.VideoError = p.Video && b.noDecoder
	p.VideoWaits = p.Video && (p.VideoWaits || !was)
	if !p.Video || !was {
		b.group.seqs = maps.Clone(b.group.seqs)
		delete(b.group.seqs, p.ID)
	}
	if p.Video {
		b.group.seqs[p.ID]++
		b.call.Video = true
	}
	groupCallPlaces(g.People, b.picturesLocked())
	b.call.Group = &g
	b.call.VideoActive = slices.ContainsFunc(g.People, func(p model.CallPerson) bool { return p.Video })
}

// groupCallPictures is how many people's pictures the real backend decodes,
// unless SetCallPictures says otherwise.
const groupCallPictures = 4

// groupCallPlaces gives the free ones of n places for pictures to people who
// wait for one, or takes away what is too much.
func groupCallPlaces(people []model.CallPerson, n int) {
	free := n
	for i := range people {
		if p := &people[i]; p.Video && !p.VideoWaits {
			p.VideoWaits = free <= 0
			free--
		}
	}
	for i := range people {
		if p := &people[i]; p.VideoWaits && free > 0 {
			p.VideoWaits = false
			free--
		}
	}
}

// peopleJoinLocked lets the people of a call that just became active pick up.
// Caller holds b.mu.
func (b *Backend) peopleJoinLocked() {
	id, n := b.call.ID, len(b.call.Group.People) // those added later: pickUpLocked
	b.setPersonLocked(0, b.joins(0))             // the caller, else the first to pick up
	b.wg.Add(1)
	go func() {
		defer b.wg.Done()
		for i := 1; ; i++ {
			select {
			case <-b.done:
				return
			case <-time.After(b.opts.StatusStep):
			}
			b.mu.Lock()
			if b.closed || b.call.ID != id || b.call.State != model.CallStateActive || i >= n {
				b.mu.Unlock()
				return
			}
			if p := b.call.Group.People[i]; p.State == model.CallPersonRinging || b.call.Group.VoiceChat && p.State == model.CallPersonLeft {
				b.setPersonLocked(i, b.joins(i))
				b.setCallLocked(b.call.State)
			}
			b.mu.Unlock()
		}
	}()
}

// joins is what person i does when it is their turn. Caller holds b.mu.
func (b *Backend) joins(i int) func(*model.CallPerson) {
	video := b.call.Video && !groupCallNoCamera(i)
	return func(p *model.CallPerson) {
		p.State, p.Video = model.CallPersonJoined, video
		if groupCallDeclines(i) {
			p.State = model.CallPersonLeft
		}
	}
}

// SimulatePersonState moves somebody in the current group call to a state
// (CallPersonJoined...). The call ends when nobody else is left in it, a voice
// chat does not.
func (b *Backend) SimulatePersonState(id, state string) {
	b.changePerson(id, func(p *model.CallPerson) { p.State = state })
}

// SimulatePersonVideo turns the camera of somebody in the active group call on
// or off.
func (b *Backend) SimulatePersonVideo(id string, on bool) {
	b.changePerson(id, func(p *model.CallPerson) { p.Video = on })
}

func (b *Backend) changePerson(id string, change func(*model.CallPerson)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.call.Group == nil || b.call.State != model.CallStateActive {
		return
	}
	i := slices.IndexFunc(b.call.Group.People, func(p model.CallPerson) bool { return p.ID == id })
	if i < 0 {
		return
	}
	b.setPersonLocked(i, change)
	if b.call.Group.Joined() == 0 && !b.call.Group.VoiceChat {
		b.setCallLocked(model.CallStateEnded)
		b.walkCallLocked(b.call.ID, model.CallStateIdle)
		return
	}
	b.setCallLocked(b.call.State)
}

// CallPersonVideo returns a synthetic picture of somebody whose camera is on.
func (b *Backend) CallPersonVideo(id string) (model.VideoFrame, uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.call.State != model.CallStateActive || b.noDecoder || b.group.seqs[id] == 0 {
		return model.VideoFrame{}, 0
	}
	i := slices.IndexFunc(b.call.Group.People, func(p model.CallPerson) bool { return p.ID == id })
	if b.call.Group.People[i].VideoWaits {
		return model.VideoFrame{}, 0
	}
	w, h := b.peerW, b.peerH
	if w == 0 || h == 0 {
		w, h = fakeVideoW, fakeVideoH
	}
	step := 0
	if b.peerFPS > 0 {
		step = int(time.Since(b.videoStart) * time.Duration(b.peerFPS) / time.Second)
	}
	// A picture of its own for everybody, so that the wrong one shows.
	return fakePersonFrame(w, h, i, step), uint64(b.group.seqs[id])<<32 | uint64(step+1)
}

// fakePersonFrame is person i's fakeVideoFrame: the colours differ.
func fakePersonFrame(w, h, i, step int) model.VideoFrame {
	f := fakeVideoFrame(w, h, (step+i)%fakeVideoCycle)
	tint := [3]byte{byte(60 + i*70), byte(200 - i*50), byte(90 + i*110)}
	for p := 0; p < len(f.Data); p += 4 {
		for c := range 3 {
			f.Data[p+c] = byte((int(f.Data[p+c]) + 2*int(tint[c])) / 3)
		}
	}
	return f
}

// SimulateCallNotice announces a group call that cannot be answered here, or
// (over) that the last one announced is over.
func (b *Backend) SimulateCallNotice(group, caller string, video, over bool) {
	b.callNotice(model.CallNotice{Video: video, Over: over}, group, caller)
}

// SimulateVoiceChat announces a voice chat that caller started in a group, or
// (over) that the one that runs in the group is over. JoinVoiceChat joins it.
func (b *Backend) SimulateVoiceChat(group, caller string, over bool) {
	b.callNotice(model.CallNotice{VoiceChat: true, Over: over}, group, caller)
}

func (b *Backend) callNotice(n model.CallNotice, group, caller string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !n.Over {
		b.group.notices++
	}
	n.CallID = fmt.Sprintf("fake-notice-%d", b.group.notices)
	for id, v := range b.group.open {
		if n.VoiceChat && n.Over && v.group == group {
			n.CallID = id // our own has another ID
		}
	}
	n.ChatJID, n.Name, n.Group = group, b.chats[group].Name, true
	n.Caller, n.At = b.callPersonNameLocked(caller), b.opts.Now()
	b.emitLocked(model.Event{Type: model.EventCallNotice, CallNotice: &n})
	if n.VoiceChat {
		b.noteVoiceChatLocked(n, caller)
	}
}
