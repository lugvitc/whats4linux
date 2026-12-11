package store

import (
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
)

// I2: a revoked message reads back as KindDeleted (whatever it was) with no
// text, entities or file name, in the timeline and as a chat's last message.
func TestDeletedReadsAsKindDeleted(t *testing.T) {
	s := newTestStore(t)
	const chat = "1@s.whatsapp.net"
	txt := model.Message{ChatID: chat, ID: "t", SenderID: chat, At: time.Unix(1, 0), Kind: model.KindText,
		Text: "secret *bold*", Entities: []model.Entity{{Type: textfmt.Bold, Offset: 7, Length: 4}}}
	doc := model.Message{ChatID: chat, ID: "d", SenderID: chat, At: time.Unix(2, 0), Kind: model.KindDocument, Text: "cap"}
	for _, m := range []model.Message{txt, doc} {
		if err := s.SaveMessage(m); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SaveMedia(chat, "d", Media{FileName: "plan.pdf"}); err != nil {
		t.Fatal(err)
	}
	if err := s.TouchChat(chat, "d", time.Unix(2, 0), false); err != nil {
		t.Fatal(err)
	}
	if c, err := s.Chat(chat); err != nil || c.LastKind != model.KindDocument || c.LastMessage != "cap" {
		t.Fatalf("before revoke %+v %v", c, err)
	}
	for _, id := range []string{"t", "d"} {
		if err := s.MarkDeleted(chat, id); err != nil {
			t.Fatal(err)
		}
	}
	msgs, err := s.Messages(chat, 10, nil)
	if err != nil || len(msgs) != 2 {
		t.Fatalf("messages %+v %v", msgs, err)
	}
	for _, m := range msgs {
		if !m.Deleted || m.Kind != model.KindDeleted || m.Text != "" || m.FileName != "" || len(m.Entities) != 0 {
			t.Fatalf("deleted message %+v", m)
		}
	}
	if m, err := s.Message(chat, "d"); err != nil || m.Kind != model.KindDeleted || m.FileName != "" {
		t.Fatalf("Message %+v %v", m, err)
	}
	c, err := s.Chat(chat)
	if err != nil || c.LastKind != model.KindDeleted || c.LastMessage != "" || len(c.LastEntities) != 0 {
		t.Fatalf("chat preview %+v %v", c, err)
	}
	// A message saved already deleted reads the same way.
	if err := s.SaveMessage(model.Message{ChatID: chat, ID: "x", SenderID: chat, At: time.Unix(3, 0),
		Kind: model.KindImage, Text: "gone", Deleted: true}); err != nil {
		t.Fatal(err)
	}
	if m, err := s.Message(chat, "x"); err != nil || m.Kind != model.KindDeleted || m.Text != "" {
		t.Fatalf("saved deleted %+v %v", m, err)
	}
}
