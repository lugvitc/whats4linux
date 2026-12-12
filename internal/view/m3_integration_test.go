package view

import (
	"strings"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
)

// The chat-list preview shows mentions by name, like the bubble.
func TestPreviewRichWithNames(t *testing.T) {
	text := "hi @919800030100 and @4242"
	ents := []model.Entity{
		{Type: textfmt.Mention, Offset: 3, Length: 13, Data: "919800030100@s.whatsapp.net"},
		{Type: textfmt.Mention, Offset: 21, Length: 5, Data: "4242@lid"},
		{Type: textfmt.Bold, Offset: 0, Length: 2},
	}
	names := func(jid string) (string, bool) {
		if jid == "919800030100@s.whatsapp.net" {
			return "Owen", true
		}
		return "", false
	}
	c := model.Chat{ID: "g@g.us", Kind: model.ChatGroup, LastMessage: text, LastEntities: ents, LastSender: "Kavya"}
	got, spans := PreviewRichWithNames(c, names)
	if got != "Kavya: hi @Owen and @4242" {
		t.Fatalf("preview %q", got)
	}
	// Only text styles survive (no mention spans); bold stays on "hi".
	if len(spans) != 1 || got[spans[0].Start:spans[0].End] != "hi" || spans[0].Mention != "" {
		t.Fatalf("spans %+v", spans)
	}
	// nil names: PreviewRich (raw digits).
	if raw, _ := PreviewRichWithNames(c, nil); raw != "Kavya: "+text {
		t.Fatalf("raw %q", raw)
	}
	if raw, _ := PreviewRich(c); raw != "Kavya: "+text {
		t.Fatalf("PreviewRich %q", raw)
	}
	// Media with a caption mentioning someone; a name with a newline stays
	// on one line.
	nl := func(string) (string, bool) { return "Two\nLines", true }
	m := model.Chat{ID: "d@s.whatsapp.net", LastKind: model.KindImage, LastMessage: "@919800030100", LastFromMe: true,
		LastEntities: []model.Entity{{Type: textfmt.Mention, Offset: 0, Length: 13, Data: "919800030100@s.whatsapp.net"}}}
	if got, _ := PreviewRichWithNames(m, nl); !strings.HasSuffix(got, ": @Two Lines") || strings.Contains(got, "\n") {
		t.Fatalf("media preview %q", got)
	}
	// Pin notices ignore names (no text).
	pin := model.Chat{ID: "g@g.us", Kind: model.ChatGroup, LastKind: model.KindPinNotice, LastFromMe: true}
	if got, _ := PreviewRichWithNames(pin, names); got != "You pinned a message" {
		t.Fatalf("pin %q", got)
	}
}

func TestHasMention(t *testing.T) {
	if HasMention(nil) || HasMention([]model.Entity{{Type: textfmt.Bold}, {Type: textfmt.Mention}}) {
		t.Fatal("no mention with a JID")
	}
	if !HasMention([]model.Entity{{Type: textfmt.Bold}, {Type: textfmt.Mention, Data: "1@s.whatsapp.net"}}) {
		t.Fatal("mention missed")
	}
}

// Resolved mention names are bidi-safe: controls removed, RTL names
// isolated (FSI … PDI) in bubbles and previews; Latin names unchanged.
func TestMentionNameIsolated(t *testing.T) {
	text := "hi @1 and @2 and @3"
	ents := []model.Entity{
		{Type: textfmt.Mention, Offset: 3, Length: 2, Data: "1@s.whatsapp.net"},
		{Type: textfmt.Mention, Offset: 10, Length: 2, Data: "2@s.whatsapp.net"},
		{Type: textfmt.Mention, Offset: 17, Length: 2, Data: "3@s.whatsapp.net"},
	}
	names := map[string]string{
		"1@s.whatsapp.net": "فاطمة",
		"2@s.whatsapp.net": "evil\u202Egnp",
		"3@s.whatsapp.net": "\u202E\u2066",
	}
	name := func(jid string) (string, bool) { n, ok := names[jid]; return n, ok }
	got, _ := RichTextWithNames(text, ents, name)
	if want := "hi @\u2068فاطمة\u2069 and @evilgnp and @3"; got != want {
		t.Fatalf("bubble %q, want %q", got, want)
	}
	c := model.Chat{ID: "g@g.us", Kind: model.ChatGroup, LastMessage: text, LastEntities: ents, LastSender: "K"}
	if p, _ := PreviewRichWithNames(c, name); p != "K: "+got {
		t.Fatalf("preview %q", p)
	}
}
