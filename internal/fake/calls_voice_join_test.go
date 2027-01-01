package fake

import (
	"context"
	"errors"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

// voiceChatOfOthers announces a voice chat in the group and gives its ID.
func voiceChatOfOthers(t *testing.T, b *Backend, group string) string {
	t.Helper()
	b.SimulateVoiceChat(group, groupCallMembers(t, b, group)[0], false)
	return waitFor(t, b, isType(model.EventCallNotice)).CallNotice.CallID
}

func TestJoinVoiceChat(t *testing.T) {
	b := newMB(t, "m6")
	id := voiceChatOfOthers(t, b, GroupChatID)
	if err := b.JoinVoiceChat(t.Context(), GroupChatID, id); err != nil {
		t.Fatal(err)
	}
	c := callUntil(t, b, func(model.Call) bool { return true })
	if c.State != model.CallStateConnecting || c.ID != id || c.ChatJID != GroupChatID || c.Direction != model.CallIncoming || c.Video || !c.Group.VoiceChat || c.Group.Joined() != 1 {
		t.Fatalf("%+v %+v", c, c.Group)
	}
	callUntil(t, b, func(c model.Call) bool { return c.State == model.CallStateActive && c.Group.Joined() > 1 })
	// Once more: we are in it.
	if err := b.JoinVoiceChat(t.Context(), GroupChatID, id); err != nil || b.CurrentCall().State != model.CallStateActive {
		t.Fatalf("%v, %+v", err, b.CurrentCall())
	}
	// It runs on without us, and we may come back.
	if err := b.HangUp(""); err != nil {
		t.Fatal(err)
	}
	callUntil(t, b, inState(model.CallStateIdle))
	if err := b.JoinVoiceChat(t.Context(), GroupChatID, id); err != nil {
		t.Fatal(err)
	}
	callUntil(t, b, inState(model.CallStateActive))
	// Its end is ours.
	b.SimulateVoiceChat(GroupChatID, c.PeerJID, true)
	callUntil(t, b, inState(model.CallStateEnded))
	callUntil(t, b, inState(model.CallStateIdle))
	if err := b.JoinVoiceChat(t.Context(), GroupChatID, id); !errors.Is(err, model.ErrVoiceChatOver) {
		t.Fatal(err)
	}
}

// Our own voice chat also goes on without us once others are in it.
func TestLeaveVoiceChat(t *testing.T) {
	left := func(b *Backend, id string) {
		t.Helper()
		if err := b.HangUp(""); err != nil {
			t.Fatal(err)
		}
		if n := waitFor(t, b, isType(model.EventCallNotice)).CallNotice; !n.Left || n.Over || !n.VoiceChat || !n.Group || n.CallID != id || n.ChatJID != GroupChatID {
			t.Fatalf("%+v", n)
		}
	}
	b := newMB(t, "m6")
	if err := b.StartVoiceChat(t.Context(), GroupChatID); err != nil {
		t.Fatal(err)
	}
	id := callUntil(t, b, func(c model.Call) bool { return c.State == model.CallStateActive && c.Group.Joined() > 0 }).ID
	for range 2 {
		left(b, id)
		callUntil(t, b, inState(model.CallStateIdle))
		if err := b.JoinVoiceChat(t.Context(), GroupChatID, id); err != nil {
			t.Fatal(err)
		}
		c := callUntil(t, b, func(c model.Call) bool { return c.State == model.CallStateActive && c.Group.Joined() > 1 })
		if c.ID != id || c.Direction != model.CallOutgoing || c.ChatJID != GroupChatID || !c.Group.VoiceChat || c.Group.Caller != "" {
			t.Fatalf("%+v %+v", c, c.Group)
		}
		for _, p := range c.Group.People {
			if p.ID == selfJID || p.ID == GroupChatID {
				t.Fatalf("%+v", c.Group.People)
			}
		}
	}

	left(b, id)
	b.SimulateVoiceChat(GroupChatID, "", true)
	if n := waitFor(t, b, isType(model.EventCallNotice)).CallNotice; !n.Over || n.CallID != id {
		t.Fatalf("%+v", n)
	}
	if err := b.JoinVoiceChat(t.Context(), GroupChatID, id); !errors.Is(err, model.ErrVoiceChatOver) {
		t.Fatal(err)
	}

	// Somebody else's: the notice still says whose it is.
	b = newMB(t, "m6")
	id = voiceChatOfOthers(t, b, GroupChatID)
	if err := b.JoinVoiceChat(t.Context(), GroupChatID, id); err != nil {
		t.Fatal(err)
	}
	callUntil(t, b, inState(model.CallStateActive))
	left(b, id)

	// Nobody has come yet: nothing goes on.
	b = newMB(t, "m6")
	if err := b.StartVoiceChat(t.Context(), GroupChatID); err != nil {
		t.Fatal(err)
	}
	id = callUntil(t, b, inState(model.CallStateCalling)).ID
	if err := b.HangUp(""); err != nil {
		t.Fatal(err)
	}
	callUntil(t, b, inState(model.CallStateIdle))
	if err := b.JoinVoiceChat(t.Context(), GroupChatID, id); !errors.Is(err, model.ErrVoiceChatOver) {
		t.Fatal(err)
	}
}

func TestJoinVoiceChatThatRings(t *testing.T) {
	b := newMB(t, "m6")
	id := voiceChatOfOthers(t, b, GroupChatID)
	b.SimulateVoiceChatInvite(GroupChatID, groupCallMembers(t, b, GroupChatID)[1])
	if c := callUntil(t, b, inState(model.CallStateRinging)); c.ID != id {
		t.Fatalf("%s rings, not %s", c.ID, id)
	}
	if err := b.JoinVoiceChat(t.Context(), GroupChatID, id); err != nil {
		t.Fatal(err)
	}
	if c := callUntil(t, b, inState(model.CallStateActive)); c.ID != id {
		t.Fatalf("%+v", c)
	}
}

func TestJoinVoiceChatRefusals(t *testing.T) {
	b := newMB(t, "m6")
	id := voiceChatOfOthers(t, b, GroupChatID)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	b.SimulateVoiceChatJoinRefused(true)
	for _, c := range []struct {
		ctx       context.Context
		group, id string
		want      error
	}{
		{ctx, GroupChatID, id, context.Canceled},
		{t.Context(), AliceChatID, id, model.ErrInvalid},
		{t.Context(), GroupChatID, "x", model.ErrVoiceChatOver},
		{t.Context(), "1@g.us", id, model.ErrVoiceChatOver},
		{t.Context(), GroupChatID, id, model.ErrVoiceChatRefused},
	} {
		if err := b.JoinVoiceChat(c.ctx, c.group, c.id); !errors.Is(err, c.want) {
			t.Errorf("%q in %q: %v, want %v", c.id, c.group, err, c.want)
		}
	}
	if st := b.CurrentCall().State; st != model.CallStateIdle {
		t.Fatalf("a call: %s", st)
	}
	b.SimulateVoiceChatJoinRefused(false)
	if err := b.PlaceCall(t.Context(), M6CallPeerID); err != nil {
		t.Fatal(err)
	}
	if err := b.JoinVoiceChat(t.Context(), GroupChatID, id); !errors.Is(err, model.ErrNotAllowed) {
		t.Fatalf("beside another call: %v", err)
	}
	off := newMB(t, "offline")
	if err := off.JoinVoiceChat(t.Context(), GroupChatID, id); !errors.Is(err, model.ErrOffline) {
		t.Error(err)
	}
}

// A group has one voice chat at a time: a new one takes the place of the old.
func TestJoinVoiceChatAfterAnother(t *testing.T) {
	for range 8 { // it was up to the order of a map
		b := newMB(t, "m6")
		old, id := voiceChatOfOthers(t, b, GroupChatID), voiceChatOfOthers(t, b, GroupChatID)
		if err := b.JoinVoiceChat(t.Context(), GroupChatID, old); !errors.Is(err, model.ErrVoiceChatOver) {
			t.Fatalf("the old one: %v", err)
		}
		if err := b.JoinVoiceChat(t.Context(), GroupChatID, id); err != nil {
			t.Fatal(err)
		}
		if c := b.CurrentCall(); c.ID != id {
			t.Fatalf("in %s, not %s", c.ID, id)
		}
	}
}
