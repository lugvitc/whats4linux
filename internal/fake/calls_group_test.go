package fake

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

func groupCallMembers(t *testing.T, b *Backend, group string) []string {
	t.Helper()
	ms, err := b.GroupMembers(t.Context(), group)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, m := range ms {
		if m.JID != selfJID {
			out = append(out, m.JID)
		}
	}
	return out
}

func groupCallStates(c model.Call) (states []string) {
	for _, p := range c.Group.People {
		states = append(states, p.State)
	}
	return states
}

func TestPlaceGroupCall(t *testing.T) {
	b := newMB(t, "m6")
	who := groupCallMembers(t, b, GroupChatID)
	if err := b.PlaceGroupCall(t.Context(), GroupChatID, who, true); err != nil {
		t.Fatal(err)
	}
	c := callUntil(t, b, inState(model.CallStateCalling))
	if c.Group == nil || c.Group.JID != GroupChatID || c.ChatJID != GroupChatID || c.PeerJID != GroupChatID || c.Name == "" ||
		c.Direction != model.CallOutgoing || !c.Video || c.VideoActive || c.Group.Caller != "" || len(c.Group.People) != len(who) {
		t.Fatalf("%+v %+v", c, c.Group)
	}
	if slices.ContainsFunc(c.Group.People, func(p model.CallPerson) bool { return p.State != model.CallPersonRinging || p.ID == "" }) {
		t.Fatalf("%+v", c.Group.People)
	}
	if p := c.Group.People[0]; p.Name != "Dad" {
		t.Fatalf("%+v", p)
	}
	if last := c.Group.People[len(who)-1]; last.JID != UnnamedMemberJID || last.Name != unnamedMemberPhone {
		t.Fatalf("%+v", last)
	}
	early := c
	first := callUntil(t, b, inState(model.CallStateActive))
	if first.Group.Joined() != 1 {
		t.Fatalf("active with %d people", first.Group.Joined())
	}
	last := callUntil(t, b, func(c model.Call) bool {
		return !slices.Contains(groupCallStates(c), model.CallPersonRinging)
	})
	if last.Group.Joined() < 2 || !slices.Contains(groupCallStates(last), model.CallPersonLeft) || !last.VideoActive {
		t.Fatalf("%+v", last.Group)
	}
	if early.Group.Joined() != 0 {
		t.Fatal("an event changed after it was sent")
	}
	// Pictures: one stream per person whose camera is on.
	on := last.Group.People[0]
	f, seq := b.CallPersonVideo(on.ID)
	if !on.Video || seq == 0 || len(f.Data) != f.Width*f.Height*4 || f.Width == 0 {
		t.Fatalf("%+v, picture %d %dx%d", on, seq, f.Width, f.Height)
	}
	for _, id := range []string{"nobody", selfJID, ""} {
		if _, seq := b.CallPersonVideo(id); seq != 0 {
			t.Fatalf("a picture of %q", id)
		}
	}
	if _, seq := b.CallVideo(); seq != 0 {
		t.Fatal("a picture of the whole call")
	}
	b.SimulatePersonVideo(on.ID, false)
	off := callUntil(t, b, func(c model.Call) bool { return !c.Group.People[0].Video })
	if _, seq := b.CallPersonVideo(on.ID); seq != 0 || off.Group.Joined() != last.Group.Joined() {
		t.Fatal("a picture of a camera that is off")
	}
	if err := b.HangUp(""); err != nil {
		t.Fatal(err)
	}
	if c := callUntil(t, b, inState(model.CallStateEnded)); c.VideoActive || c.Group == nil {
		t.Fatalf("%+v", c)
	}
	callUntil(t, b, inState(model.CallStateIdle))
}

func TestPlaceGroupCallRefusals(t *testing.T) {
	b := newMB(t, "m6")
	who := groupCallMembers(t, b, GroupChatID)
	many := make([]string, model.MaxGroupCall+1)
	for i := range many {
		many[i] = direct(i)
	}
	for name, c := range map[string]struct {
		group string
		who   []string
		want  error
	}{
		"a person's chat": {AliceChatID, who, model.ErrInvalid},
		"unknown group":   {"1@g.us", who, model.ErrNotFound},
		"one":             {GroupChatID, who[:1], model.ErrInvalid},
		"too many":        {GroupChatID, many, model.ErrInvalid},
		"ourselves":       {GroupChatID, []string{who[0], selfJID}, model.ErrInvalid},
	} {
		if err := b.PlaceGroupCall(t.Context(), c.group, c.who, false); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	b.SimulateUnreachable(who[1:]...)
	wantErr(t, b.PlaceGroupCall(t.Context(), GroupChatID, who, false), model.ErrTooFewReachable)
	b.SimulateUnreachable(who[0])
	if err := b.PlaceGroupCall(t.Context(), GroupChatID, who, false); err != nil {
		t.Fatal(err)
	}
	if c := b.CurrentCall(); len(c.Group.People) != len(who)-1 {
		t.Fatalf("%+v", c.Group.People)
	}
	wantErr(t, b.PlaceGroupCall(t.Context(), GroupChatID, who, false), model.ErrNotAllowed)
	if err := b.PlaceGroupCall(cancelled(), GroupChatID, who, false); err == nil {
		t.Fatal("cancelled")
	}
	off := newMB(t, "offline")
	wantErr(t, off.PlaceGroupCall(t.Context(), GroupChatID, who, false), model.ErrOffline)
}

func TestIncomingGroupCall(t *testing.T) {
	b := newMB(t, "m6")
	who := groupCallMembers(t, b, GroupChatID)
	b.SimulateIncomingGroupCall(GroupChatID, who[2], false)
	c := callUntil(t, b, inState(model.CallStateRinging))
	if c.Direction != model.CallIncoming || c.PeerJID != who[2] || c.ChatJID != GroupChatID || c.Group.Caller != "Rohit Bhaiya" || c.Group.Joined() != 1 || c.Group.People[0].JID != who[2] {
		t.Fatalf("%+v %+v", c, c.Group)
	}
	b.SimulateIncomingGroupCall(GroupChatID, who[1], true) // ignored: in a call
	if got := b.CurrentCall(); got.ID != c.ID {
		t.Fatal("replaced")
	}
	if err := b.AnswerCall(""); err != nil {
		t.Fatal(err)
	}
	callUntil(t, b, func(c model.Call) bool { return c.Group.Joined() >= 3 })
	// WhatsApp has no video in a group voice call.
	wantErr(t, b.SetCallCamera("", true), model.ErrUnsupported)
	if c := b.CurrentCall(); c.Video || c.CameraError {
		t.Fatalf("%+v", c)
	}
	b.SimulatePersonState(who[0], model.CallPersonLeft)
	callUntil(t, b, func(c model.Call) bool {
		return slices.ContainsFunc(c.Group.People, func(p model.CallPerson) bool { return p.JID == who[0] && p.State == model.CallPersonLeft })
	})
	b.SimulatePersonState("nobody", model.CallPersonLeft)
	b.SimulatePersonVideo("nobody", true)
	noEvent(t, b)
}

// Everybody leaves: so do we.
func TestEmptyGroupCallEnds(t *testing.T) {
	b := newMB(t, "m6")
	who := groupCallMembers(t, b, GroupChatID)
	b.SimulateIncomingGroupCall(GroupChatID, who[0], false)
	if err := b.AnswerCall(""); err != nil {
		t.Fatal(err)
	}
	callUntil(t, b, func(c model.Call) bool {
		return c.State == model.CallStateActive && !slices.Contains(groupCallStates(c), model.CallPersonRinging)
	})
	for _, j := range who {
		b.SimulatePersonState(j, model.CallPersonLeft)
	}
	callUntil(t, b, inState(model.CallStateEnded))
}

func TestGroupCallVideoOnSwitchesTheCall(t *testing.T) {
	b := newMB(t, "m6")
	who := groupCallMembers(t, b, GroupChatID)
	b.SimulateIncomingGroupCall(GroupChatID, who[0], false)
	b.SimulatePersonVideo(who[0], true) // not while it rings
	if b.CurrentCall().Video {
		t.Fatal("video while ringing")
	}
	if err := b.AnswerCall(""); err != nil {
		t.Fatal(err)
	}
	callUntil(t, b, inState(model.CallStateActive))
	b.SimulatePeerCamera(64, 48, 200)
	b.SimulatePersonVideo(who[0], true)
	c := callUntil(t, b, func(c model.Call) bool { return c.VideoActive })
	if !c.Video || c.CameraOn {
		t.Fatalf("%+v", c)
	}
	f, first := b.CallPersonVideo(who[0])
	if f.Width != 64 || f.Height != 48 {
		t.Fatalf("%dx%d", f.Width, f.Height)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, seq := b.CallPersonVideo(who[0]); seq > first {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the picture does not move")
		}
		time.Sleep(time.Millisecond)
	}
	b.SimulateVideoFailure(true)
	b.SimulatePersonVideo(who[0], false)
	b.SimulatePersonVideo(who[0], true)
	callUntil(t, b, func(c model.Call) bool { return c.Group.People[0].VideoError })
	if _, seq := b.CallPersonVideo(who[0]); seq != 0 {
		t.Fatal("a picture that cannot be shown")
	}
	// The camera works in a call that has video.
	if err := b.SetCallCamera("", true); err != nil {
		t.Fatal(err)
	}
}

func TestSimulateCallNotice(t *testing.T) {
	b := newMB(t, "m6")
	who := groupCallMembers(t, b, GroupChatID)
	b.SimulateCallNotice(GroupChatID, who[0], true, false)
	n := waitFor(t, b, isType(model.EventCallNotice)).CallNotice
	if n.ChatJID != GroupChatID || !n.Group || n.Name == "" || n.Caller != "Dad" || !n.Video || n.Over || n.CallID == "" || n.At.IsZero() {
		t.Fatalf("%+v", n)
	}
	b.SimulateCallNotice(GroupChatID, who[0], true, true)
	if over := waitFor(t, b, isType(model.EventCallNotice)).CallNotice; !over.Over || over.CallID != n.CallID {
		t.Fatalf("%+v", over)
	}
	if b.CurrentCall().State != model.CallStateIdle {
		t.Fatal("a call rings")
	}
}

func TestGroupCallScenarios(t *testing.T) {
	for name, video := range map[string]bool{"m6-group-call": false, "m6-group-video-call": true} {
		b := newMB(t, name)
		c := callUntil(t, b, func(model.Call) bool { return true })
		if c.State != model.CallStateRinging || c.Group == nil || c.Group.JID != GroupChatID || c.Video != video {
			t.Fatalf("%s: %+v", name, c)
		}
	}
}

// As many people's pictures are shown as the real backend decodes. Who turns
// their camera on later waits until somebody else's goes off.
func TestGroupCallPicturesAreLimited(t *testing.T) {
	people := make([]model.CallPerson, groupCallPictures+2)
	b := newMB(t, "m6")
	who := groupCallMembers(t, b, GroupChatID)
	b.SimulateIncomingGroupCall(GroupChatID, who[0], false)
	if err := b.AnswerCall(""); err != nil {
		t.Fatal(err)
	}
	callUntil(t, b, inState(model.CallStateActive))
	b.mu.Lock()
	defer b.mu.Unlock()
	for i := range people {
		people[i] = model.CallPerson{ID: string(rune('a' + i)), State: model.CallPersonJoined}
	}
	b.call.Group = &model.CallGroup{JID: GroupChatID, People: people}
	waits := func() (out string) {
		for _, p := range b.call.Group.People {
			if p.VideoWaits {
				out += p.ID
			}
		}
		return out
	}
	turn := func(i int, on bool) { b.setPersonLocked(i, func(p *model.CallPerson) { p.Video = on }) }
	picture := func(id string) bool {
		b.mu.Unlock()
		defer b.mu.Lock()
		_, seq := b.CallPersonVideo(id)
		return seq != 0
	}
	for i := len(people) - 1; i >= 0; i-- {
		turn(i, true)
	}
	if got := waits(); got != "ab" || picture("a") || !picture("f") {
		t.Fatalf("waiting %q", got)
	}
	turn(0, true) // nothing new
	turn(1, false)
	if got := waits(); got != "a" {
		t.Fatalf("waiting %q", got)
	}
	turn(5, false)
	if got := waits(); got != "" || !picture("a") || picture("f") {
		t.Fatalf("waiting %q", got)
	}
}
