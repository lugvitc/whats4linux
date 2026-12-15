package gtkui

import (
	"reflect"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
	"github.com/lugvitc/whats4linux/internal/view"
)

func TestQuoteAccent(t *testing.T) {
	other := "919800030101@s.whatsapp.net"
	cases := []struct {
		name string
		q    model.Quote
		want string
	}{
		{"own", model.Quote{FromMe: true, SenderID: other}, view.QuoteSelfColor},
		{"other", model.Quote{SenderID: other}, view.SenderTextColor(other, false)},
		{"lid", model.Quote{SenderID: "2371@lid"}, view.SenderTextColor("2371@lid", false)},
		{"unknown sender", model.Quote{}, view.QuoteSelfColor},
		{"blank sender", model.Quote{SenderID: "  "}, view.QuoteSelfColor},
	}
	for _, c := range cases {
		if got := quoteAccent(c.q, false); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
	// Stable for one sender, and always a "#RRGGBB" colour.
	if quoteAccent(model.Quote{SenderID: other}, true) != quoteAccent(model.Quote{SenderID: other, Missing: true}, true) {
		t.Fatal("accent depends on more than the sender")
	}
	for _, id := range []string{"a@s.whatsapp.net", "b@s.whatsapp.net", strings.Repeat("9", 4096) + "@s.whatsapp.net", "\xff@lid"} {
		if c := quoteAccent(model.Quote{SenderID: id}, true); len(c) != 7 || c[0] != '#' {
			t.Fatalf("accent %q", c)
		}
	}
}

func TestChatAccentContrast(t *testing.T) {
	for _, dark := range []bool{false, true} {
		// The green quote inset and the reply preview are the most
		// demanding default backgrounds in their respective themes.
		bg := "#cef0c8"
		if dark {
			bg = "#144d37"
		}
		for i := 0; i < 512; i++ {
			q := model.Quote{SenderID: strconv.Itoa(i) + "@lid", FromMe: i == 0}
			color := quoteAccent(q, dark)
			if ratio := themeSelContrast(color, bg, dark); ratio < themeSelMinContrast {
				t.Fatalf("%s on %s = %.2f", color, bg, ratio)
			}
		}
	}
}

func TestReplyLabel(t *testing.T) {
	names := map[string]string{"919800030101@s.whatsapp.net": "Kavya Iyer", "blank@s.whatsapp.net": " \n "}
	name := func(jid string) (string, bool) { n, ok := names[jid]; return n, ok }
	cases := []struct {
		name string
		q    model.Quote
		fn   view.NameFunc
		want string
	}{
		{"self", model.Quote{FromMe: true, SenderID: "919800030101@s.whatsapp.net"}, name, "You"},
		{"named", model.Quote{SenderID: "919800030101@s.whatsapp.net"}, name, "Kavya Iyer"},
		{"phone", model.Quote{SenderID: "919800030199@s.whatsapp.net"}, name, "+919800030199"},
		{"phone device", model.Quote{SenderID: "919800030199:12@s.whatsapp.net"}, name, "+919800030199"},
		{"lid", model.Quote{SenderID: "237128834596345@lid"}, name, "~237128834596345"},
		{"blank name", model.Quote{SenderID: "blank@s.whatsapp.net"}, name, "+blank"},
		{"nil namer", model.Quote{SenderID: "919800030101@s.whatsapp.net"}, nil, "+919800030101"},
		{"unknown", model.Quote{}, name, "Unknown"},
		{"no user part", model.Quote{SenderID: "@s.whatsapp.net"}, name, "Unknown"},
	}
	for _, c := range cases {
		if got := replyLabel(c.q, c.fn); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestQuoteSnippetRich(t *testing.T) {
	bold := []model.Entity{{Type: textfmt.Bold, Offset: 4, Length: 5}}
	text, spans := quoteSnippetRich(model.Quote{Kind: model.KindText, Text: "the final slides", Entities: bold}, nil)
	if text != "the final slides" || len(spans) == 0 {
		t.Fatalf("text %q spans %+v", text, spans)
	}
	var boldSpan bool
	for _, sp := range spans {
		boldSpan = boldSpan || (sp.Bold && text[sp.Start:sp.End] == "final")
	}
	if !boldSpan {
		t.Fatalf("bold not applied: %+v", spans)
	}
	// Placeholders: translated msgids, no spans.
	for _, c := range []struct {
		q    model.Quote
		want string
	}{
		{model.Quote{Kind: model.KindImage}, "📷 Photo"},
		{model.Quote{Kind: model.KindDocument, FileName: "report 📈.pdf"}, "📄 report 📈.pdf"},
		{model.Quote{Kind: model.KindDeleted, Text: "secret"}, "This message was deleted"},
		{model.Quote{Kind: model.KindText, Missing: true}, "Message"},
		{model.Quote{Kind: model.KindPoll, Text: "Lunch?"}, "📊 Lunch?"},
		{model.Quote{Kind: model.KindText, Text: "   "}, "Message"},
		{model.Quote{Kind: model.KindVideo}, "🎥 Video"},
		{model.Quote{Kind: model.KindAudio}, "🎵 Audio"},
		{model.Quote{Kind: model.KindDocument}, "📄 Document"},
		{model.Quote{Kind: model.KindSticker}, "Sticker"},
		{model.Quote{Kind: model.KindPoll}, "📊 Poll"},
		{model.Quote{Kind: model.KindContact}, "👤 Contact"},
		{model.Quote{Kind: model.KindLocation}, "📍 Location"},
	} {
		text, spans := quoteSnippetRich(c.q, nil)
		if text != c.want || spans != nil {
			t.Errorf("%+v: %q %+v, want %q", c.q, text, spans, c.want)
		}
	}
	// Mentions show the resolved name.
	mention := []model.Entity{{Type: textfmt.Mention, Offset: 0, Length: 13, Data: "919800030101@s.whatsapp.net"}}
	name := func(string) (string, bool) { return "Kavya", true }
	if text, _ := quoteSnippetRich(model.Quote{Kind: model.KindText, Text: "@919800030101 hi", Entities: mention}, name); text != "@Kavya hi" {
		t.Fatalf("mention %q", text)
	}
	// A huge quote is cut to quoteSnippetMax bytes on a rune boundary.
	huge := strings.Repeat("ä", 40000) // 80 KB
	text, _ = quoteSnippetRich(model.Quote{Kind: model.KindText, Text: huge}, nil)
	if !strings.HasSuffix(text, "…") || len(text) > quoteSnippetMax+len("…") || !utf8.ValidString(text) {
		t.Fatalf("huge snippet: %d bytes", len(text))
	}
	// Invalid UTF-8 never reaches GTK.
	if text, _ := quoteSnippetRich(model.Quote{Kind: model.KindText, Text: "bad \xff\xfe text"}, nil); !utf8.ValidString(text) {
		t.Fatalf("invalid UTF-8 kept: %q", text)
	}
}

func TestClipRich(t *testing.T) {
	spans := []view.AttrSpan{{Start: 0, End: 3, Bold: true}, {Start: 4, End: 9, Italic: true}, {Start: 10, End: 12, Mono: true}}
	// Short text: unchanged (same spans).
	if text, got := clipRich("abc defgh ij", spans, 64); text != "abc defgh ij" || !reflect.DeepEqual(got, spans) {
		t.Fatalf("short: %q %+v", text, got)
	}
	// Cut at 6: the first span kept, the second clipped, the third dropped.
	text, got := clipRich("abc defgh ij", spans, 6)
	want := []view.AttrSpan{{Start: 0, End: 3, Bold: true}, {Start: 4, End: 6, Italic: true}}
	if text != "abc de…" || !reflect.DeepEqual(got, want) {
		t.Fatalf("cut: %q %+v", text, got)
	}
	// The input spans are not modified.
	if spans[1].End != 9 {
		t.Fatal("input spans mutated")
	}
	// Rune boundary: "ää" is 4 bytes; a cut at 3 keeps one rune.
	if text, _ := clipRich("ää", nil, 3); text != "ä…" {
		t.Fatalf("rune cut %q", text)
	}
	// A cut inside the first rune keeps nothing but the ellipsis.
	if text, _ := clipRich("😀x", nil, 2); text != "…" {
		t.Fatalf("first rune cut %q", text)
	}
	// Invalid UTF-8 is repaired and its spans dropped.
	if text, got := clipRich("a\xffb", spans, 64); text != "a�b" || got != nil {
		t.Fatalf("invalid: %q %+v", text, got)
	}
	// Empty text.
	if text, got := clipRich("", nil, 0); text != "" || got != nil {
		t.Fatalf("empty: %q %+v", text, got)
	}
}

func TestQuotePreviewExplicitLines(t *testing.T) {
	for _, sep := range []string{"\n", "\r", "\r\n", "\u2028", "\u2029"} {
		first := "☕ café" + sep
		text := first + "second" + sep + "hidden"
		got, attrs := quotePreview(text, []view.AttrSpan{{Start: 0, End: len(text)}, {Start: len(first), End: len(first) + 6}, {Start: len(text) - 6, End: len(text)}})
		want := "☕ café\u2028second"
		if got != want+"…" || len(attrs) != 2 || attrs[0].End != len(want) || got[attrs[1].Start:attrs[1].End] != "second" {
			t.Fatalf("%q: %q, %+v", sep, got, attrs)
		}
	}
}
