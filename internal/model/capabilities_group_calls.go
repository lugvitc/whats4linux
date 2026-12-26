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

// CallGroup is the group part of a call among several people. It never changes
// once it is handed out.
type CallGroup struct {
	JID    string // the group's chat; "" for a call among hand-picked people
	Caller string // who is calling: name or number, "" for our own calls
	People []CallPerson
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

// CallNotice is a group call that rings on the user's phone but cannot be
// answered here.
type CallNotice struct {
	CallID  string
	ChatJID string // the group's chat, else the caller's
	Name    string // of that chat
	Group   bool   // ChatJID is a group
	Caller  string // name or number
	Video   bool
	At      time.Time
	Over    bool // a call that was announced before is over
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
	// CallPersonVideo returns the newest picture of a person in the current
	// group call (CallPerson.ID) and its number: 0 when there is none. Only
	// reads memory, so it may be called on the GTK main thread.
	CallPersonVideo(id string) (VideoFrame, uint64)
}
