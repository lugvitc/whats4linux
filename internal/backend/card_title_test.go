package backend

import (
	"reflect"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

// A card title is plain text (cardContent): formatting markers, mention
// digits and underscores stay verbatim and the whole line is one bold
// entity; only the body is WhatsApp markup.
func TestCardTitlePlainText(t *testing.T) {
	for _, title := range []string{"Size_M_Large", "*Deal*", "_a_ ~b~ ```c```", "@12345 hi"} {
		msg := &waE2E.Message{ButtonsMessage: &waE2E.ButtonsMessage{
			Header:      &waE2E.ButtonsMessage_Text{Text: title},
			ContentText: proto.String("*Now* _on_"),
			ContextInfo: &waE2E.ContextInfo{MentionedJID: []string{"12345@s.whatsapp.net"}},
		}}
		c := convertCard(t, msg)
		want := title + "\nNow on"
		if c.msg.Text != want {
			t.Fatalf("%q: text %q, want %q", title, c.msg.Text, want)
		}
		shift := len(title) + 1
		wantEnts := []model.Entity{
			ent(textfmt.Bold, 0, len(title), ""),
			ent(textfmt.Bold, shift, 3, ""),
			ent(textfmt.Italic, shift+4, 2, ""),
		}
		if !reflect.DeepEqual(c.msg.Entities, wantEnts) {
			t.Fatalf("%q: entities %+v, want %+v", title, c.msg.Entities, wantEnts)
		}
	}
	// A title alone keeps its markers too.
	if text, ents := cardText("_x_", "", nil); text != "_x_" || len(ents) != 1 || ents[0] != ent(textfmt.Bold, 0, 3, "") {
		t.Fatalf("title only: %q %+v", text, ents)
	}
}
