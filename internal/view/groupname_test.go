package view

import (
	"strings"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
)

const clubJID = "120363000000000009@g.us"

// namedGroupText is "*hey* @<group> _now_" from an app that sent the
// group's name along.
func namedGroupText(name string) (string, []model.Entity) {
	text, ents := textfmt.Parse("*hey* @"+clubJID+" _now_", nil)
	for _, e := range ents {
		if e.Type == textfmt.Mention {
			return text, append(ents, ent(textfmt.GroupName, e.Offset, e.Length, name))
		}
	}
	return text, ents
}

func TestGroupNameFromMessage(t *testing.T) {
	text, ents := namedGroupText("Book club")
	known := mnNames(map[string]string{clubJID: "Readers"})
	for _, tc := range []struct {
		name  string
		names NameFunc
		want  string
	}{
		{"unknown group", mnNames(nil), "hey @Book club now"},
		{"no names at all", nil, "hey @Book club now"},
		{"our own name wins", known, "hey @Readers now"},
	} {
		got, spans := RichTextWithNames(text, ents, tc.names)
		shown := strings.Fields(tc.want)
		want := "hey|B / " + strings.Join(shown[1:len(shown)-1], " ") + "|M:" + clubJID + " / now|I"
		if s := strings.Join(mnSpanTexts(got, spans), " / "); got != tc.want || s != want {
			t.Errorf("%s: %q, spans %s; want %q, %s", tc.name, got, s, tc.want, want)
		}
	}
	// A name is only as good as its mention, and right-to-left names stay apart.
	if got, _ := RichTextWithNames("hi there", []model.Entity{ent(textfmt.GroupName, 0, 2, "Book club")}, nil); got != "hi there" {
		t.Errorf("name without a mention: %q", got)
	}
	text, ents = namedGroupText("שחמט")
	if got, _ := RichTextWithNames(text, ents, nil); got != "hey @\u2068שחמט\u2069 now" {
		t.Errorf("right-to-left name: %q", got)
	}
}

// Bubble, chat list, quote and the selection of a quote show the same name;
// the quoted excerpt stays part of the message as it was sent.
func TestGroupNameEverywhere(t *testing.T) {
	text, ents := namedGroupText("Book club")
	m := model.Message{ID: "1", Kind: model.KindText, Text: text, Entities: ents}
	const want = "hey @Book club now"
	shown, _, _ := BubbleRichWithNames(m, mnNames(nil))
	if shown != want {
		t.Errorf("bubble %q", shown)
	}
	m.Kind = model.KindImage
	if got, _ := CaptionRichWithNames(m, mnNames(nil)); got != want {
		t.Errorf("caption %q", got)
	}
	m.Kind = model.KindText
	chat := model.Chat{ID: "a@s.whatsapp.net", Kind: model.ChatDirect, LastMessage: text, LastEntities: ents}
	if got, _ := PreviewRichWithNames(chat, mnNames(nil)); got != want {
		t.Errorf("chat list %q", got)
	}
	start := strings.Index(shown, "@")
	if got := QuoteSelection(m, shown, start, len(shown), mnNames(nil)); got != "@"+clubJID+" now" {
		t.Errorf("quoted excerpt %q", got)
	}
	q := model.Quote{Kind: model.KindText, Text: text, Entities: ents}.WithSelection("@" + clubJID + " now")
	if got, _ := RichTextWithNames(q.Text, q.Entities, mnNames(nil)); !q.Partial || got != "@Book club now" {
		t.Errorf("partial quote %q (%+v)", got, q)
	}
}
