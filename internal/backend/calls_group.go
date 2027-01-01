package backend

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/voip"
	"go.mau.fi/whatsmeow/types"
)

var _ model.CallGroupService = (*Backend)(nil)

// callNoticeMaxAge is about as long as a phone rings.
const callNoticeMaxAge = time.Minute

// voiceChatNoticeMaxAge is how old the news of a voice chat may be when we
// connect: after this time WhatsApp ends one that nobody joined.
const voiceChatNoticeMaxAge = time.Hour

// PlaceGroupCall calls members of a group in one call. See
// model.CallGroupService; errors otherwise match PlaceCall. Performs network
// and audio I/O; never call it on the GTK main thread.
func (b *Backend) PlaceGroupCall(ctx context.Context, group string, members []string, video bool) error {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return opErr
	}
	defer done()
	g, err := parseGroupJID(group)
	if err != nil {
		return err
	}
	if n := len(members); n < model.MinGroupCall || n > model.MaxGroupCall {
		return fmt.Errorf("group call to %d people: %w", n, model.ErrInvalid)
	}
	for _, m := range members {
		if j, err := types.ParseJID(m); err != nil || !isDirect(j) || j.User == "" {
			return fmt.Errorf("group call: not a person: %w", model.ErrInvalid)
		}
	}
	v := b.vp()
	if v == nil {
		return ErrNotReady
	}
	if err := b.callOnline(); err != nil {
		return err
	}
	// Not knowing the size is no reason to fail: the size does not matter to an
	// untied call.
	r, err := b.roster(ctx, g.String(), rosterMaxAge)
	tied := err == nil && r.SelfMember && max(len(r.Members), r.ParticipantCount) <= model.MaxGroupCall+1
	return groupCallError(placeGroupCall(v, ctx, g.String(), members, video, tied))
}

// placeGroupCall is a variable for the tests.
var placeGroupCall = (*voip.Manager).PlaceGroup

// StartVoiceChat starts the voice chat of a group. See model.CallGroupService;
// errors otherwise match PlaceCall. Performs network and audio I/O; never call
// it on the GTK main thread.
func (b *Backend) StartVoiceChat(ctx context.Context, group string) error {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return opErr
	}
	defer done()
	g, err := parseGroupJID(group)
	if err != nil {
		return err
	}
	v := b.vp()
	if v == nil {
		return ErrNotReady
	}
	if err := b.callOnline(); err != nil {
		return err
	}
	members, err := b.GroupMembers(ctx, g.String())
	if err != nil {
		return err
	}
	who := others(members, b.selfJIDs())
	if len(who) > voip.MaxGroupPeople {
		if who, err = b.wholeGroup(ctx, g.String()); err != nil {
			return err
		}
	}
	return groupCallError(placeVoiceChat(v, ctx, g.String(), who))
}

// placeVoiceChat is a variable for the tests.
var placeVoiceChat = (*voip.Manager).PlaceVoiceChat

// others lists the people among members who are not in self.
func others(members []model.Member, self map[string]bool) []string {
	var out []string
	for _, m := range members {
		if j, err := types.ParseJID(m.JID); err == nil && isDirect(j) && j.User != "" && !self[m.JID] {
			out = append(out, m.JID)
		}
	}
	return out
}

func groupCallError(err error) error {
	switch {
	case errors.Is(err, voip.ErrTooFewPeople):
		return fmt.Errorf("group call: %w", model.ErrTooFewReachable)
	case errors.Is(err, voip.ErrTooManyPeople):
		return fmt.Errorf("group call: too many people: %w", model.ErrInvalid)
	}
	return markOffline(err)
}

// CallPersonVideo returns the newest picture of somebody in the current group
// call. Only reads memory, like CallVideo.
func (b *Backend) CallPersonVideo(id string) (model.VideoFrame, uint64) {
	v := b.vp()
	if v == nil {
		return model.VideoFrame{}, 0
	}
	f, seq := v.PersonFrame(id)
	return model.VideoFrame{Data: f.Data, Width: f.Width, Height: f.Height}, seq
}

// callPerson is the canonical JID of somebody in a call and their name, or
// number when that is all we know. phone may be "".
func (b *Backend) callPerson(jid, phone string) (string, string) {
	id, err := types.ParseJID(jid)
	if err != nil || id.IsEmpty() || id.User == "" {
		return jid, ""
	}
	id = id.ToNonAD()
	j := b.canon(id)
	if pn, err := types.ParseJID(phone); err == nil && pn.User != "" {
		j = pn.ToNonAD()
	}
	p := types.GroupParticipant{}
	if isLID(id) {
		p.LID = id
	}
	m := b.participantName(j, p)
	if m.Name == "" {
		m.Name = m.Phone
	}
	return j.String(), m.Name
}

// callGroup is the group part of a call for the UI.
func (b *Backend) callGroup(info voip.Info) *model.CallGroup {
	g := &model.CallGroup{JID: info.Group.JID, VoiceChat: info.Group.VoiceChat, Open: info.Group.Open, People: make([]model.CallPerson, 0, len(info.Group.People))}
	if info.Direction == model.CallIncoming {
		_, g.Caller = b.callPerson(info.Peer, "")
	}
	for _, p := range info.Group.People {
		jid, name := b.callPerson(p.JID, p.Phone)
		g.People = append(g.People, model.CallPerson{ID: p.JID, JID: jid, Name: name, State: p.State, Video: p.Video, VideoError: p.VideoError, VideoWaits: p.VideoWaits, Muted: p.Muted, HandRaised: p.HandRaised, Sharing: p.Sharing})
		nameStranger(&g.People[len(g.People)-1], p)
	}
	return g
}

// emitCallNotice publishes a group call that cannot be answered here. It
// writes no row into the chat: the phone, which rings, knows how the call goes
// and sends its own (callLogNotice). News of calls from before we connected is
// dropped: their ringing is over. A voice chat may still go on, and one that we
// have just left does.
func (b *Backend) emitCallNotice(n voip.Notice) {
	age := b.serverNow().Sub(n.At)
	late := !n.Over && !n.Left && age > callNoticeMaxAge
	if late && (!n.VoiceChat || age > voiceChatNoticeMaxAge) {
		return
	}
	out := model.CallNotice{CallID: n.CallID, Video: n.Video, VoiceChat: n.VoiceChat, At: n.At, Over: n.Over, Late: late, Left: n.Left}
	out.ChatJID, out.Caller = b.callPerson(n.Caller, "")
	out.Name = out.Caller
	if n.GroupJID != "" {
		out.ChatJID, out.Group = n.GroupJID, true
		out.Name = b.storedName(n.GroupJID)
	}
	b.publish(model.Event{Type: model.EventCallNotice, CallNotice: &out})
}
