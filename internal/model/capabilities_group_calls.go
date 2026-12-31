package model

import (
	"context"
	"errors"
	"time"
)

// How many others a group call can be placed to.
const (
	MinGroupCall = 2
	MaxGroupCall = 31
)

// ErrTooFewReachable: a group call needs at least MinGroupCall others with a
// device that can ring.
var ErrTooFewReachable = errors.New("too few people can be reached")

// CallPerson.State values.
const (
	CallPersonRinging = "ringing" // called, did not pick up yet
	CallPersonJoined  = "joined"
	CallPersonLeft    = "left" // declined, did not answer, or left
)

// Call.EndReason values.
const (
	CallEndRefused       = "refused"         // by WhatsApp
	CallEndGroupTooLarge = "group_too_large" // WhatsApp lets only phones start a voice chat in such a group
	CallEndNoSpeaker     = "no_speaker"      // no speaker could be opened
	CallEndNoReply       = "no_reply"        // WhatsApp said nothing to our voice chat
	CallEndNoConnection  = "no_connection"   // both sides took the call, but it never connected
	CallEndMissed        = "missed"          // a call to us that nobody took or declined, here or on another device
)

// CallGroup is the group part of a call among several people. It never changes
// once it is handed out.
type CallGroup struct {
	JID    string // the group's chat; "" for a call among hand-picked people
	Caller string // who is calling: name or number, "" for our own calls
	People []CallPerson
	// VoiceChat: the group's voice chat. Nobody is rung in it, whoever has not
	// joined has CallPersonLeft. It rings here only when somebody in it
	// invites us.
	VoiceChat bool
	// Open: WhatsApp has the voice chat, others can join it.
	Open bool
	// Link: we joined by a call link. Such a call has no chat; Call.Name and
	// Call.PeerJID are whoever made the link, "" when that is us or not known.
	Link bool
}

// CallPerson is somebody else in a group call.
type CallPerson struct {
	ID         string // names them to CallPersonVideo
	JID        string // canonical
	Name       string // or number; "" when neither is known
	State      string
	Video      bool // their camera is on
	VideoError bool // their video cannot be shown here
	VideoWaits bool // it is on, but as many others' are shown as can be: CallPersonVideo has none
	Muted      bool // their microphone is off, as far as we were told
	HandRaised bool
	Sharing    bool // they share their screen
	// Guest: they joined by a link, without an account. JID is "" then, and
	// Name whatever they typed.
	Guest bool
}

// Joined counts the people who are in the call.
func (g *CallGroup) Joined() int {
	if g == nil {
		return 0
	}
	n := 0
	for _, p := range g.People {
		if p.State == CallPersonJoined {
			n++
		}
	}
	return n
}

// CallNotice is a group call that rings on the user's phone, or a voice chat
// that somebody started, but that cannot be answered here.
type CallNotice struct {
	CallID  string
	ChatJID string // the group's chat, else the caller's
	Name    string // of that chat
	Group   bool   // ChatJID is a group
	Caller  string // name or number
	Video   bool
	At      time.Time
	Over    bool // a call that was announced before is over
	// VoiceChat: nothing rings. The phone can join, and we can with
	// VoiceChatJoinService, or once somebody in it invites us (a ringing Call
	// with the same ID).
	VoiceChat bool
	// Late: a voice chat that began a while ago, when we were not connected.
	Late bool
	// Left: a voice chat that we were in goes on without us, and can be joined
	// again. Not news to the user. That it is over may never be told.
	Left bool
}

// CallGroupService is the optional group half of the call capability. A group
// call that somebody else starts is an ordinary ringing Call with Group set;
// AnswerCall, RejectCall, HangUp, mute and camera work as in any call.
type CallGroupService interface {
	// PlaceGroupCall calls members (at least MinGroupCall and at most
	// MaxGroupCall of them) of the group in one call. Those who cannot be
	// reached are left out; ErrTooFewReachable when too few remain. Other
	// errors match PlaceCall. Never call it on the GTK main thread.
	PlaceGroupCall(ctx context.Context, group string, members []string, video bool) error
	// StartVoiceChat starts the group's voice chat: its members are told and
	// join when they like. Errors match PlaceGroupCall; that WhatsApp refuses
	// it shows later, as the Call's EndReason. Never call it on the GTK main
	// thread.
	StartVoiceChat(ctx context.Context, group string) error
	// CallPersonVideo returns the newest picture of a person in the current
	// group call (CallPerson.ID) and its number: 0 when there is none. Only
	// reads memory, so it may be called on the GTK main thread.
	CallPersonVideo(id string) (VideoFrame, uint64)
}
