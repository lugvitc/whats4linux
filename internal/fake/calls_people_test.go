package fake

import (
	"slices"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

// peopleCall is a running call with Alice, or in the big group.
func peopleCall(t *testing.T, group, video bool) (*Backend, model.Call) {
	t.Helper()
	b := newMB(t, "m6")
	if group {
		if err := b.PlaceGroupCall(t.Context(), GroupChatID, groupCallMembers(t, b, GroupChatID)[:3], video); err != nil {
			t.Fatal(err)
		}
		return b, callUntil(t, b, func(c model.Call) bool {
			return c.State == model.CallStateActive && !slices.Contains(groupCallStates(c), model.CallPersonRinging)
		})
	}
	place := b.PlaceCall
	if video {
		place = b.PlaceVideoCall
	}
	if err := place(t.Context(), AliceChatID); err != nil {
		t.Fatal(err)
	}
	return b, callUntil(t, b, inState(model.CallStateActive))
}

func TestAddToCallBetweenTwo(t *testing.T) {
	for _, video := range []bool{false, true} {
		b, before := peopleCall(t, false, video)
		who := groupCallMembers(t, b, GroupChatID)[:2]
		if err := b.AddToCall(t.Context(), "", append([]string{AliceChatID}, who...)); err != nil {
			t.Fatal(err)
		}
		c := callUntil(t, b, func(c model.Call) bool { return c.Group != nil })
		if c.ID != before.ID || c.Name != before.Name || c.ChatJID != before.ChatJID || c.Group.JID != "" || c.Group.Caller != "" ||
			!slices.Equal(groupCallStates(c), []string{model.CallPersonJoined, model.CallPersonRinging, model.CallPersonRinging}) {
			t.Fatalf("%+v %+v", c, c.Group)
		}
		if p := c.Group.People[0]; p.Name == "" || p.Video != video {
			t.Fatalf("%+v", p)
		}
		if _, seq := b.CallPersonVideo(AliceChatID); (seq != 0) != video {
			t.Fatalf("picture %d of a call with video %v", seq, video)
		}
		c = callUntil(t, b, func(c model.Call) bool { return c.Group.Joined() == 3 })
		if c.Group.People[1].Video != video || c.VideoActive != video {
			t.Fatalf("%+v", c.Group)
		}
	}
}

func TestAddToIncomingCall(t *testing.T) {
	b := newMB(t, "m6")
	b.SimulateIncomingCall(AliceChatID)
	who := groupCallMembers(t, b, GroupChatID)
	wantErr(t, b.AddToCall(t.Context(), "", who[:1]), model.ErrNotAllowed) // rings
	if err := b.AnswerCall(""); err != nil {
		t.Fatal(err)
	}
	callUntil(t, b, inState(model.CallStateActive))
	if err := b.AddToCall(t.Context(), "", who[:1]); err != nil {
		t.Fatal(err)
	}
	if c := b.CurrentCall(); c.Group == nil || c.Group.Caller == "" {
		t.Fatalf("%+v", c.Group)
	}
}

func TestAddToGroupCall(t *testing.T) {
	b, c := peopleCall(t, true, false)
	all := groupCallMembers(t, b, GroupChatID)
	in := c.Group.People
	b.SimulatePersonState(in[1].ID, model.CallPersonLeft)
	b.SimulateUnreachable(all[4])
	// One is in it, one has left, two are new, one cannot be reached.
	if err := b.AddToCall(t.Context(), "", []string{in[0].ID, in[1].ID, all[3], all[4], all[5]}); err != nil {
		t.Fatal(err)
	}
	c = callUntil(t, b, func(c model.Call) bool { return len(c.Group.People) == 5 })
	if !slices.Equal(groupCallStates(c), []string{model.CallPersonJoined, model.CallPersonRinging, model.CallPersonJoined, model.CallPersonRinging, model.CallPersonRinging}) {
		t.Fatalf("%v", groupCallStates(c))
	}
	// The fifth declines.
	c = callUntil(t, b, func(c model.Call) bool { return !slices.Contains(groupCallStates(c), model.CallPersonRinging) })
	if c.Group.Joined() != 4 || c.Group.People[4].State != model.CallPersonLeft {
		t.Fatalf("%v", groupCallStates(c))
	}
	// Everybody is in it: nothing happens.
	if err := b.AddToCall(t.Context(), "", []string{in[0].ID}); err != nil {
		t.Fatal(err)
	}
	// Ringing again works, also for somebody who declined.
	if err := b.RingAgain(t.Context(), "", all[5]); err != nil {
		t.Fatal(err)
	}
	callUntil(t, b, func(c model.Call) bool { return c.Group.Joined() == 5 })
	if err := b.RingAgain(t.Context(), "", all[5]); err != nil {
		t.Fatal(err)
	}
	b.SimulateUnreachable(all[5])
	b.SimulatePersonState(all[5], model.CallPersonLeft)
	if err := b.RingAgain(t.Context(), "", all[5]); err != nil {
		t.Fatal(err)
	}
	callUntil(t, b, func(c model.Call) bool { return c.Group.People[4].State == model.CallPersonRinging })
	callUntil(t, b, func(c model.Call) bool { return c.Group.People[4].State == model.CallPersonLeft })
}

func TestAddToCallRefusals(t *testing.T) {
	b := newMB(t, "m6")
	who := groupCallMembers(t, b, GroupChatID)
	wantErr(t, b.AddToCall(t.Context(), "", who[:1]), model.ErrNotAllowed)
	wantErr(t, b.RingAgain(t.Context(), "", who[0]), model.ErrNotAllowed)
	wantErr(t, b.SendCallReaction("", "👍"), model.ErrNotAllowed)
	wantErr(t, b.RaiseCallHand("", true), model.ErrNotAllowed)
	b, _ = peopleCall(t, false, false)
	many := make([]string, model.MaxGroupCall+1)
	for i := range many {
		many[i] = direct(i + 100)
	}
	for name, jids := range map[string][]string{"nobody": nil, "too many": many, "no room": many[:model.MaxGroupCall], "a group": {GroupChatID}, "ourselves": {selfJID}} {
		if err := b.AddToCall(t.Context(), "", jids); err == nil {
			t.Errorf("%s: no error", name)
		} else {
			wantErr(t, err, model.ErrInvalid)
		}
	}
	b.SimulateUnreachable(who[0])
	wantErr(t, b.AddToCall(t.Context(), "", who[:1]), model.ErrTooFewReachable)
	wantErr(t, b.RingAgain(t.Context(), "", AliceChatID), model.ErrInvalid) // a call between two
	if b.CurrentCall().Group != nil {
		t.Fatal("a group call without anybody added")
	}
	if b.AddToCall(cancelled(), "", who[1:2]) == nil || b.RingAgain(cancelled(), "", who[1]) == nil {
		t.Fatal("cancelled")
	}
	wantErr(t, b.SendCallReaction("", ""), model.ErrInvalid)
	off := newMB(t, "offline")
	wantErr(t, off.AddToCall(t.Context(), "", who[:1]), model.ErrOffline)
	wantErr(t, off.RingAgain(t.Context(), "", who[0]), model.ErrOffline)
	wantErr(t, off.SendCallReaction("", "👍"), model.ErrOffline)
	wantErr(t, off.RaiseCallHand("", true), model.ErrOffline)
}

// The call ends while people still ring.
func TestAddToCallThatEnds(t *testing.T) {
	b, _ := peopleCall(t, false, false)
	if err := b.AddToCall(t.Context(), "", groupCallMembers(t, b, GroupChatID)[:3]); err != nil {
		t.Fatal(err)
	}
	if err := b.HangUp(""); err != nil {
		t.Fatal(err)
	}
	c := callUntil(t, b, inState(model.CallStateIdle))
	if c.Group.Joined() != 1 {
		t.Fatalf("%v", groupCallStates(c))
	}
}

func TestCallGestures(t *testing.T) {
	b, c := peopleCall(t, true, false)
	next := func() *model.CallReaction {
		t.Helper()
		return waitFor(t, b, func(ev model.Event) bool { return ev.Type == model.EventCallReaction }).CallReaction
	}
	id := c.Group.People[0].ID
	b.SimulateCallReaction("nobody", "👍")
	b.SimulateCallReaction(id, "🙏")
	if r := next(); *r != (model.CallReaction{CallID: c.ID, PersonID: id, Name: "Dad", Emoji: "🙏"}) {
		t.Fatalf("%+v", r)
	}
	b.SimulateHand(id, true)
	callUntil(t, b, func(c model.Call) bool { return c.Group.People[0].HandRaised })
	b.SimulatePersonState(id, model.CallPersonLeft)
	callUntil(t, b, func(c model.Call) bool { return !c.Group.People[0].HandRaised })
	for _, up := range []bool{true, true, false} {
		if err := b.RaiseCallHand("", up); err != nil || b.CurrentCall().HandRaised != up {
			t.Fatal(err, up)
		}
	}
	if err := b.SendCallReaction("", "👍"); err != nil || !slices.Equal(b.CallReactionsSent(), []string{"👍"}) {
		t.Fatal(err, b.CallReactionsSent())
	}
	if err := b.HangUp(""); err != nil {
		t.Fatal(err)
	}
	b.SimulateCallReaction(id, "👍")
	callUntil(t, b, inState(model.CallStateIdle))

	b, c = peopleCall(t, false, false)
	b.SimulateCallReaction("", "👍")
	if r := next(); *r != (model.CallReaction{CallID: c.ID, Name: c.Name, Emoji: "👍"}) {
		t.Fatalf("%+v", r)
	}
}

// Whatever the other side told us of themselves is theirs in the group, too.
func TestAddToCallKeepsWhatWeKnowOfThem(t *testing.T) {
	b := newMB(t, "m6")
	who := groupCallMembers(t, b, GroupChatID)
	if err := b.PlaceCall(bg, who[0]); err != nil {
		t.Fatal(err)
	}
	callUntil(t, b, inState(model.CallStateActive))
	b.SimulatePersonMuted(who[0], true)
	b.SimulateScreenShare("", true)
	b.SimulateOnHold(true)
	if err := b.AddToCall(bg, "", []string{who[1]}); err != nil {
		t.Fatal(err)
	}
	c := b.CurrentCall()
	if c.PeerMuted || c.PeerSharing || c.PeerOnHold {
		t.Errorf("still as in a call between two: %+v", c)
	}
	if p := c.Group.People[0]; p.JID != who[0] || !p.Muted || !p.Sharing {
		t.Errorf("%+v", p)
	}
	if p := c.Group.People[1]; p.JID != who[1] || p.Muted || p.Sharing {
		t.Errorf("%+v", p)
	}
}

// Whoever got a call from us keeps it as it was.
func TestGroupsInEventsStayAsTheyWere(t *testing.T) {
	b := newTB(t, Options{Scenario: "m6", StatusStep: 50 * time.Millisecond})
	if err := b.StartVoiceChat(bg, GroupChatID); err != nil {
		t.Fatal(err)
	}
	before := b.CurrentCall()
	if before.Group.Open {
		t.Fatalf("open from the beginning: %+v", before.Group)
	}
	callUntil(t, b, func(c model.Call) bool { return c.Group.Open })
	if before.Group.Open {
		t.Error("the group that was handed out before has changed")
	}
}
