package fake

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
)

func TestGroupMembers(t *testing.T) {
	ctx := context.Background()
	b := newTB(t, Options{})
	ms, err := b.GroupMembers(ctx, GroupChatID)
	if err != nil {
		t.Fatal(err)
	}
	// me + 5 named senders + 1 member without a name
	if len(ms) != 7 {
		t.Fatalf("members %d: %+v", len(ms), ms)
	}
	if self := ms[0]; self.JID != selfJID || !self.IsAdmin || self.Name != selfProfileName {
		t.Errorf("self %+v", self)
	}
	want := []string{"Dad", "Meera Aunty", "Rohit Bhaiya", "Sneha", "Dadi \U0001F64F"}
	for i, name := range want {
		m := ms[i+1]
		if m.Name != name || m.JID != direct(100000+100+i) || m.IsAdmin {
			t.Errorf("member %d = %+v", i, m)
		}
		if m.Phone != fmt.Sprintf("+91 98001 %05d", 100+i) {
			t.Errorf("member %d phone %q", i, m.Phone)
		}
	}
	if last := ms[6]; last != (model.Member{JID: UnnamedMemberJID, Phone: unnamedMemberPhone}) {
		t.Errorf("unnamed member %+v", last)
	}
	// Member JIDs are the senders' JIDs in the group's messages.
	msgs, _ := b.FetchMessages(ctx, GroupChatID, 200, nil)
	ids := map[string]bool{}
	for _, m := range ms {
		ids[m.JID] = true
	}
	for _, m := range msgs {
		if !ids[m.SenderID] {
			t.Fatalf("sender %s (%s) is not a member", m.SenderID, m.SenderName)
		}
	}
	// Callers get copies.
	ms[1].Name = "changed"
	if again, _ := b.GroupMembers(ctx, GroupChatID); again[1].Name != "Dad" {
		t.Error("GroupMembers returned shared state")
	}
	// Other groups have their own members, without the unnamed one.
	dev, err := b.GroupMembers(ctx, group(2))
	if err != nil || len(dev) != 5 || dev[1].JID != direct(100000+3*100) {
		t.Errorf("dev team %+v %v", dev, err)
	}
}

func TestGroupMembersErrors(t *testing.T) {
	ctx := context.Background()
	b := newTB(t, Options{})
	if _, err := b.GroupMembers(ctx, AliceChatID); err == nil {
		t.Error("direct chat accepted")
	}
	if _, err := b.GroupMembers(ctx, "999@g.us"); err == nil {
		t.Error("unknown group accepted")
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := b.GroupMembers(cctx, GroupChatID); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled ctx: %v", err)
	}
	_ = b.Close()
	if _, err := b.GroupMembers(ctx, GroupChatID); !errors.Is(err, ErrClosed) {
		t.Errorf("closed: %v", err)
	}
	e := newTB(t, Options{Scenario: "empty"})
	if _, err := e.GroupMembers(ctx, GroupChatID); err == nil {
		t.Error("empty scenario has no groups")
	}
	h := newTB(t, Options{Scenario: "huge"})
	if ms, err := h.GroupMembers(ctx, HugeChatID); err != nil || len(ms) != 4 {
		t.Errorf("huge group %+v %v", ms, err)
	}
}

func TestSetTyping(t *testing.T) {
	ctx := context.Background()
	b := newTB(t, Options{})
	if got := b.Presences(); len(got) != 0 {
		t.Fatalf("initial %v", got)
	}
	if err := b.SetTyping(ctx, AliceChatID, true); err != nil {
		t.Fatal(err)
	}
	if err := b.SetTyping(ctx, GroupChatID, false); err != nil {
		t.Fatal(err)
	}
	want := []ChatPresence{{AliceChatID, true}, {GroupChatID, false}}
	if got := b.Presences(); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
	if err := b.SetTyping(ctx, "nobody@s.whatsapp.net", false); err == nil {
		t.Error("unknown chat accepted")
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if err := b.SetTyping(cctx, AliceChatID, false); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled ctx: %v", err)
	}
	// The record is bounded and keeps the newest calls.
	for i := 0; i < maxPresences+10; i++ {
		_ = b.SetTyping(ctx, GroupChatID, true)
	}
	got := b.Presences()
	if len(got) != maxPresences || got[0] != (ChatPresence{GroupChatID, true}) {
		t.Errorf("bounded record: %d, first %+v", len(got), got[0])
	}
	_ = b.Close()
	if err := b.SetTyping(ctx, AliceChatID, false); !errors.Is(err, ErrClosed) {
		t.Errorf("closed: %v", err)
	}
}

func TestSendTextMentions(t *testing.T) {
	ctx := context.Background()
	b := newTB(t, Options{StatusStep: 1 << 40})
	m, err := b.SendText(ctx, GroupChatID, "hi @919800100101 and @x and mail@123")
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Entities) != 1 || m.Entities[0].Type != textfmt.Mention || m.Entities[0].Data != "919800100101@s.whatsapp.net" ||
		m.Entities[0].Offset != 3 || m.Entities[0].Length != 13 {
		t.Fatalf("entities %+v", m.Entities)
	}
	if got := mentionJIDs("@1 @1 @ @a x@2"); !reflect.DeepEqual(got, []string{"1@s.whatsapp.net", "1@s.whatsapp.net", "2@s.whatsapp.net"}) {
		t.Errorf("mentionJIDs %v", got)
	}
}

func TestPhoneOf(t *testing.T) {
	for in, want := range map[string]string{
		"919800100101@s.whatsapp.net": "+91 98001 00101",
		"14155550123@s.whatsapp.net":  "+14155550123",
		"449800100101@s.whatsapp.net": "+449800100101",
	} {
		if got := phoneOf(in); got != want {
			t.Errorf("phoneOf(%s) = %q, want %q", in, got, want)
		}
	}
}
