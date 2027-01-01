package fake

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestStartVoiceChat(t *testing.T) {
	b := newMB(t, "m6")
	who := groupCallMembers(t, b, GroupChatID)
	if err := b.StartVoiceChat(t.Context(), GroupChatID); err != nil {
		t.Fatal(err)
	}
	c := callUntil(t, b, func(model.Call) bool { return true })
	if c.State != model.CallStateCalling || c.Group == nil || !c.Group.VoiceChat || c.ChatJID != GroupChatID || c.Direction != model.CallOutgoing || c.Video || len(c.Group.People) != len(who) {
		t.Fatalf("%+v %+v", c, c.Group)
	}
	if slices.ContainsFunc(c.Group.People, func(p model.CallPerson) bool { return p.State != model.CallPersonLeft }) {
		t.Fatalf("somebody is rung: %+v", c.Group.People)
	}
	c = callUntil(t, b, func(c model.Call) bool { return c.State != model.CallStateCalling })
	if c.State != model.CallStateActive || c.Group.Joined() != 1 {
		t.Fatalf("%+v %+v", c, c.Group)
	}
	callUntil(t, b, func(c model.Call) bool { return c.Group.Joined() == len(who)-len(who)/5 })
	// It stays open when the others leave.
	for _, id := range who {
		b.SimulatePersonState(id, model.CallPersonLeft)
	}
	if c := b.CurrentCall(); c.State != model.CallStateActive || c.Group.Joined() != 0 {
		t.Fatalf("%+v %+v", c, c.Group)
	}
	if err := b.StartVoiceChat(t.Context(), GroupChatID); !errors.Is(err, model.ErrNotAllowed) {
		t.Fatalf("a second one: %v", err)
	}
}

func TestStartVoiceChatRefusals(t *testing.T) {
	b := newMB(t, "m6")
	for id, want := range map[string]error{AliceChatID: model.ErrInvalid, "1@g.us": model.ErrNotFound} {
		if err := b.StartVoiceChat(t.Context(), id); !errors.Is(err, want) {
			t.Errorf("%s: %v", id, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := b.StartVoiceChat(ctx, GroupChatID); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	who := groupCallMembers(t, b, GroupChatID)
	b.SimulateUnreachable(who[1:]...)
	if err := b.StartVoiceChat(t.Context(), GroupChatID); !errors.Is(err, model.ErrTooFewReachable) {
		t.Error(err)
	}
	b.SimulateUnreachable()
	b.SimulateVoiceChatRefusal(model.CallEndGroupTooLarge)
	if err := b.StartVoiceChat(t.Context(), GroupChatID); err != nil {
		t.Fatal(err)
	}
	if c := callUntil(t, b, inState(model.CallStateEnded)); c.EndReason != model.CallEndGroupTooLarge {
		t.Fatalf("%+v", c)
	}
	callUntil(t, b, inState(model.CallStateIdle))
	b.SimulateVoiceChatRefusal("")
	if err := b.StartVoiceChat(t.Context(), GroupChatID); err != nil {
		t.Fatal(err)
	}
	if c := callUntil(t, b, inState(model.CallStateActive)); c.EndReason != "" {
		t.Fatalf("%+v", c)
	}
	off := newMB(t, "offline")
	if err := off.StartVoiceChat(t.Context(), GroupChatID); !errors.Is(err, model.ErrOffline) {
		t.Error(err)
	}
}

func TestVoiceChatOfOthers(t *testing.T) {
	b := newMB(t, "m6")
	who := groupCallMembers(t, b, GroupChatID)
	b.SimulateVoiceChat(GroupChatID, who[0], false)
	n := waitFor(t, b, isType(model.EventCallNotice)).CallNotice
	if !n.VoiceChat || n.Over || n.Video || n.Caller != "Dad" || n.ChatJID != GroupChatID {
		t.Fatalf("%+v", n)
	}
	if b.CurrentCall().State != model.CallStateIdle {
		t.Fatal("it rings")
	}
	b.SimulateVoiceChatInvite(GroupChatID, who[0])
	c := callUntil(t, b, inState(model.CallStateRinging))
	if !c.Group.VoiceChat || c.Group.Caller != "Dad" || c.Group.Joined() != 1 || slices.Contains(groupCallStates(c), model.CallPersonRinging) {
		t.Fatalf("%+v", c.Group)
	}
	if err := b.AnswerCall(""); err != nil {
		t.Fatal(err)
	}
	callUntil(t, b, func(c model.Call) bool { return c.State == model.CallStateActive && c.Group.Joined() > 1 })
	b.SimulateVoiceChat(GroupChatID, who[0], true)
	if over := waitFor(t, b, isType(model.EventCallNotice)).CallNotice; !over.Over || over.CallID != n.CallID || !over.VoiceChat {
		t.Fatalf("%+v", over)
	}
}

func TestVoiceChatScenario(t *testing.T) {
	b := newMB(t, "m6-voice-chat")
	c := callUntil(t, b, func(model.Call) bool { return true })
	if c.State != model.CallStateRinging || c.Group == nil || !c.Group.VoiceChat || c.Group.JID != GroupChatID {
		t.Fatalf("%+v", c)
	}
}
