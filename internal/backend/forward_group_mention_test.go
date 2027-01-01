package backend

import (
	"reflect"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
	"go.mau.fi/whatsmeow/types"
)

// Forwarding and retrying build MentionedJID from the stored entities: it
// names people only, so a group mention stays in the text alone.
func TestOutgoingContentGroupMention(t *testing.T) {
	const person, group = "123@s.whatsapp.net", "123@g.us"
	pnOf := func(j types.JID) types.JID { return j }
	mention := func(off, n int, jid string) model.Entity {
		return model.Entity{Type: textfmt.Mention, Offset: off, Length: n, Data: jid}
	}
	for _, tc := range []struct {
		name string
		ents []model.Entity
		want []string
	}{
		{"parsed", []model.Entity{mention(0, 4, person), mention(9, 9, group)}, []string{person}},
		// Rows stored before the parser knew group tokens.
		{"stored as a person", []model.Entity{mention(0, 4, person), mention(9, 4, person)}, []string{person}},
		{"group only", []model.Entity{mention(9, 9, group)}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := model.Message{Kind: model.KindText, Text: "@123 and @123@g.us", Entities: tc.ents}
			msg := outgoingContent(m, nil, pnOf, 0, nil)
			if got := markupOf(msg); got != m.Text {
				t.Fatalf("text %q, want %q", got, m.Text)
			}
			if got := msg.GetExtendedTextMessage().GetContextInfo().GetMentionedJID(); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("mentioned %v, want %v", got, tc.want)
			}
		})
	}
}
