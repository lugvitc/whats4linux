package backend

import (
	"context"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

func TestExpirationOnSend(t *testing.T) {
	b, _, _, sends := newActionFake(t)
	ctx := context.Background()
	// No timer: the message is sent as is.
	if _, err := b.SendText(ctx, actDM, "plain"); err != nil {
		t.Fatal(err)
	}
	if m := sends.last(t).msg; m.GetConversation() != "plain" || m.ExtendedTextMessage != nil {
		t.Fatalf("no timer: %v", m)
	}
	// Direct chat with a 24 h timer: text becomes an extended text with the expiration.
	b.recordTimer(actDM, 86400, 1)
	m, err := b.SendText(ctx, actDM, "secret *x*")
	if err != nil {
		t.Fatal(err)
	}
	ext := sends.last(t).msg.GetExtendedTextMessage()
	if ext.GetText() != "secret *x*" || ext.GetContextInfo().GetExpiration() != 86400 || sends.last(t).msg.Conversation != nil {
		t.Fatalf("direct timer: %v", sends.last(t).msg)
	}
	if stored := mustMsg(t, b, actDM, m.ID); stored.Text != "secret x" || len(stored.Entities) != 1 {
		t.Fatalf("stored %+v", stored)
	}
	// A reply keeps its quote and gains the expiration.
	seed(t, b, actDM, actDM, "q1", t0, "q")
	if _, err := b.SendTextWith(ctx, actDM, "re", model.SendOptions{QuotedID: "q1"}); err != nil {
		t.Fatal(err)
	}
	if ci := sends.last(t).msg.GetExtendedTextMessage().GetContextInfo(); ci.GetStanzaID() != "q1" || ci.GetExpiration() != 86400 {
		t.Fatalf("reply: %v", ci)
	}
	// Reactions carry no expiration.
	if err := b.React(ctx, actDM, "q1", "👍"); err != nil {
		t.Fatal(err)
	}
	if r := sends.last(t).msg; r.GetReactionMessage() == nil || r.ExtendedTextMessage != nil {
		t.Fatalf("reaction: %v", r)
	}
	// A group with a stored 7-day timer; a LID chat ID resolves to its PN timer.
	b.recordTimer(actGroup, 604800, 1)
	if _, err := b.SendText(ctx, actGroup, "group"); err != nil {
		t.Fatal(err)
	}
	if ci := sends.last(t).msg.GetExtendedTextMessage().GetContextInfo(); ci.GetExpiration() != 604800 {
		t.Fatalf("group: %v", ci)
	}
	b.recordTimer(actPeer, 3600, 1)
	if _, err := b.SendText(ctx, "111@lid", "lid"); err != nil {
		t.Fatal(err)
	}
	if ci := sends.last(t).msg.GetExtendedTextMessage().GetContextInfo(); ci.GetExpiration() != 3600 {
		t.Fatalf("lid: %v", ci)
	}
}

func TestExpirationMutator(t *testing.T) {
	b, _, _, _ := newActionFake(t)
	b.recordTimer(actDM, 600, 1)
	expirationMutator(b, actDM, nil) // no panic
	// An explicit expiration is kept.
	m := &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("x"),
		ContextInfo: &waE2E.ContextInfo{Expiration: proto.Uint32(5)}}}
	expirationMutator(b, actDM, m)
	if m.GetExtendedTextMessage().GetContextInfo().GetExpiration() != 5 {
		t.Fatalf("explicit expiration replaced: %v", m)
	}
	// Non-content messages are untouched.
	for _, m := range []*waE2E.Message{
		{ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_REVOKE.Enum()}},
		{PinInChatMessage: &waE2E.PinInChatMessage{}},
		{ReactionMessage: &waE2E.ReactionMessage{}},
	} {
		before := proto.Clone(m)
		expirationMutator(b, actDM, m)
		if !proto.Equal(before, m) {
			t.Errorf("changed %v", m)
		}
	}
	// Unknown or malformed chats have no timer.
	m = &waE2E.Message{Conversation: proto.String("x")}
	expirationMutator(b, "garbage", m)
	if m.GetConversation() != "x" {
		t.Fatalf("garbage chat changed %v", m)
	}
}

func TestEnsureContextInfo(t *testing.T) {
	existing := &waE2E.ContextInfo{StanzaID: proto.String("s")}
	for name, m := range map[string]*waE2E.Message{
		"conversation": {Conversation: proto.String("x")},
		"extended":     {ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("x")}},
		"image":        {ImageMessage: &waE2E.ImageMessage{}},
		"video":        {VideoMessage: &waE2E.VideoMessage{}},
		"audio":        {AudioMessage: &waE2E.AudioMessage{}},
		"document":     {DocumentMessage: &waE2E.DocumentMessage{}},
		"sticker":      {StickerMessage: &waE2E.StickerMessage{}},
		"contact":      {ContactMessage: &waE2E.ContactMessage{}},
		"location":     {LocationMessage: &waE2E.LocationMessage{}},
		"poll":         {PollCreationMessage: &waE2E.PollCreationMessage{}},
		"poll v2":      {PollCreationMessageV2: &waE2E.PollCreationMessage{}},
		"poll v3":      {PollCreationMessageV3: &waE2E.PollCreationMessage{}},
		"image ci":     {ImageMessage: &waE2E.ImageMessage{ContextInfo: existing}},
	} {
		ci := ensureContextInfo(m)
		if ci == nil {
			t.Errorf("%s: nil", name)
			continue
		}
		ci.Expiration = proto.Uint32(9)
		if got := contextInfoAny(m); got != ci {
			t.Errorf("%s: context info not attached (%v)", name, m)
		}
		if name == "conversation" && (m.Conversation != nil || m.GetExtendedTextMessage().GetText() != "x") {
			t.Errorf("conversation not converted: %v", m)
		}
		if name == "image ci" && ci != existing {
			t.Error("existing context info replaced")
		}
	}
	for _, m := range []*waE2E.Message{{}, {ReactionMessage: &waE2E.ReactionMessage{}}, {PollUpdateMessage: &waE2E.PollUpdateMessage{}}} {
		if ci := ensureContextInfo(m); ci != nil {
			t.Errorf("ensureContextInfo(%v) = %v", m, ci)
		}
	}
}

// contextInfoAny reads back the ContextInfo ensureContextInfo attached.
func contextInfoAny(m *waE2E.Message) *waE2E.ContextInfo {
	switch {
	case m.ExtendedTextMessage != nil:
		return m.ExtendedTextMessage.ContextInfo
	case m.ImageMessage != nil:
		return m.ImageMessage.ContextInfo
	case m.VideoMessage != nil:
		return m.VideoMessage.ContextInfo
	case m.AudioMessage != nil:
		return m.AudioMessage.ContextInfo
	case m.DocumentMessage != nil:
		return m.DocumentMessage.ContextInfo
	case m.StickerMessage != nil:
		return m.StickerMessage.ContextInfo
	case m.ContactMessage != nil:
		return m.ContactMessage.ContextInfo
	case m.LocationMessage != nil:
		return m.LocationMessage.ContextInfo
	case m.PollCreationMessage != nil:
		return m.PollCreationMessage.ContextInfo
	case m.PollCreationMessageV2 != nil:
		return m.PollCreationMessageV2.ContextInfo
	case m.PollCreationMessageV3 != nil:
		return m.PollCreationMessageV3.ContextInfo
	}
	return nil
}
