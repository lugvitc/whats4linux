package view

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"github.com/lugvitc/whats4linux/internal/textfmt"
)

const deletedText = "🚫 This message was deleted"

// I2: a revoked text message goes store -> view as the deleted placeholder,
// both as a bubble and as the chat-list preview.
func TestRevokedMessageStoreToView(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "data.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	const chat = "123-456@g.us"
	at := time.Unix(1_800_000_000, 0)
	kind := model.ChatGroup
	if err := s.UpsertChat(store.ChatPatch{JID: chat, Kind: &kind}); err != nil {
		t.Fatal(err)
	}
	m := model.Message{ChatID: chat, ID: "m1", SenderID: "9@s.whatsapp.net", At: at, Kind: model.KindText,
		Text: "secret plan", Entities: []model.Entity{{Type: textfmt.Bold, Offset: 0, Length: 6}}}
	if err := s.SaveMessage(m); err != nil {
		t.Fatal(err)
	}
	if err := s.TouchChat(chat, "m1", at, false); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkDeleted(chat, "m1"); err != nil {
		t.Fatal(err)
	}
	msgs, err := s.Messages(chat, 10, nil)
	if err != nil || len(msgs) != 1 {
		t.Fatalf("messages %+v %v", msgs, err)
	}
	text, spans, phLen := BubbleRich(msgs[0])
	if text != deletedText || len(spans) != 0 || phLen != len(deletedText) {
		t.Fatalf("bubble %q %+v %d", text, spans, phLen)
	}
	if got := BubbleText(msgs[0]); got != deletedText {
		t.Fatalf("bubble text %q", got)
	}
	chats, err := s.Chats()
	if err != nil || len(chats) != 1 {
		t.Fatalf("chats %+v %v", chats, err)
	}
	c := chats[0]
	c.LastSender = "Nine"
	if p, sp := PreviewRich(c); p != "Nine: "+deletedText || len(sp) != 0 {
		t.Fatalf("preview %q %+v", p, sp)
	}
}

// Either flag alone renders as deleted, and hides any leftover content.
func TestDeletedRendersFromEitherFlag(t *testing.T) {
	for _, m := range []model.Message{
		{Kind: model.KindImage, Deleted: true, Text: "caption", FileName: "a.jpg",
			Entities: []model.Entity{{Type: textfmt.Bold, Offset: 0, Length: 3}}},
		{Kind: model.KindDeleted, Text: "stale"},
		{Kind: model.KindText, Deleted: true, Text: "hi"},
	} {
		if text, spans, phLen := BubbleRich(m); text != deletedText || spans != nil || phLen != len(deletedText) {
			t.Errorf("BubbleRich(%+v) = %q %+v %d", m, text, spans, phLen)
		}
		if got := BubbleText(m); got != deletedText {
			t.Errorf("BubbleText(%+v) = %q", m, got)
		}
	}
	// A live message that arrives already deleted previews as deleted.
	chats := ApplyNewMessage(nil, model.Message{ChatID: "1@s.whatsapp.net", ID: "x", Kind: model.KindText,
		Text: "gone", Deleted: true, Entities: []model.Entity{{Type: textfmt.Bold, Offset: 0, Length: 4}}}, "", "A")
	if len(chats) != 1 || chats[0].LastKind != model.KindDeleted || chats[0].LastMessage != "" ||
		chats[0].LastEntities != nil || PreviewText(chats[0]) != deletedText {
		t.Fatalf("preview of deleted %+v", chats)
	}
}
