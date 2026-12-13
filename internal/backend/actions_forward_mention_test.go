package backend

import (
	"context"
	"fmt"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
)

// A mention received in a LID-addressed group keeps "@<LID digits>" in
// its text while the entity holds the phone-number JID: the forward
// mentions the LID, so the JID matches the digits recipients see.
func TestForwardLIDMention(t *testing.T) {
	b, _, _, sends := newActionFake(t)
	m := theirRow("t1", "@111 and @999 and @42 hi")
	m.ChatID, m.SenderID = actGroup, actPeer
	m.Entities = []model.Entity{
		{Type: textfmt.Mention, Offset: 0, Length: 4, Data: actPeer},   // LID digits, PN entity
		{Type: textfmt.Mention, Offset: 9, Length: 4, Data: actPeer},   // PN digits, PN entity
		{Type: textfmt.Mention, Offset: 18, Length: 3, Data: "42@lid"}, // LID without a PN
	}
	seedRow(t, b, m)
	drain(b)
	out, err := b.ForwardMessage(context.Background(), actGroup, "t1", []string{fwdB})
	if err != nil || len(out) != 1 {
		t.Fatalf("forward %d %v", len(out), err)
	}
	etm := sends.last(t).msg.GetExtendedTextMessage()
	want := []string{"111@lid", actPeer, "42@lid"}
	if etm.GetText() != "@111 and @999 and @42 hi" || fmt.Sprint(etm.GetContextInfo().GetMentionedJID()) != fmt.Sprint(want) {
		t.Fatalf("forward text %q mentions %v", etm.GetText(), etm.GetContextInfo().GetMentionedJID())
	}
	// The copy stores mentions like a received one: the LID maps to its
	// phone number.
	stored, err := b.st().Message(out[0].ChatID, out[0].ID)
	if err != nil || len(stored.Entities) != 3 || stored.Entities[0].Data != actPeer || stored.Entities[0].Offset != 0 {
		t.Fatalf("stored %+v %v", stored.Entities, err)
	}
}

func TestForwardMentionJID(t *testing.T) {
	cases := []struct {
		text string
		e    model.Entity
		want string
	}{
		{"@999", model.Entity{Type: textfmt.Mention, Offset: 0, Length: 4, Data: "999@s.whatsapp.net"}, "999@s.whatsapp.net"},
		{"@111", model.Entity{Type: textfmt.Mention, Offset: 0, Length: 4, Data: "999@s.whatsapp.net"}, "111@lid"},
		{"x @111", model.Entity{Type: textfmt.Mention, Offset: 2, Length: 4, Data: "111@lid"}, "111@lid"},
		// Spans that do not hold "@<digits>" keep the entity's JID.
		{"@abc", model.Entity{Type: textfmt.Mention, Offset: 0, Length: 4, Data: "999@s.whatsapp.net"}, "999@s.whatsapp.net"},
		{"@", model.Entity{Type: textfmt.Mention, Offset: 0, Length: 1, Data: "999@s.whatsapp.net"}, "999@s.whatsapp.net"},
		{"@12", model.Entity{Type: textfmt.Mention, Offset: 0, Length: 9, Data: "999@s.whatsapp.net"}, "999@s.whatsapp.net"},
		{"@12", model.Entity{Type: textfmt.Mention, Offset: -1, Length: 2, Data: "999@s.whatsapp.net"}, "999@s.whatsapp.net"},
		{"a12", model.Entity{Type: textfmt.Mention, Offset: 0, Length: 3, Data: "999@s.whatsapp.net"}, "999@s.whatsapp.net"},
		{"@12", model.Entity{Type: textfmt.Mention, Offset: 0, Length: 3, Data: "bad"}, "bad"},
	}
	for _, c := range cases {
		if got := forwardMentionJID(c.text, c.e); got != c.want {
			t.Errorf("%q %+v: %q", c.text, c.e, got)
		}
	}
}
