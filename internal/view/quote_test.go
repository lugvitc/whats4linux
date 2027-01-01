package view

import (
	"strings"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
)

func TestQuoteSnippet(t *testing.T) {
	big := strings.Repeat("x", 10<<10)
	cases := []struct {
		name string
		q    model.Quote
		want string
	}{
		{"text", model.Quote{Text: "hello"}, "hello"},
		{"caption wins", model.Quote{Kind: model.KindImage, Text: "cap"}, "cap"},
		{"image", model.Quote{Kind: model.KindImage}, "📷 Photo"},
		{"video", model.Quote{Kind: model.KindVideo}, "🎥 Video"},
		{"audio", model.Quote{Kind: model.KindAudio}, "🎵 Audio"},
		{"doc", model.Quote{Kind: model.KindDocument, FileName: "a 😀.pdf"}, "📄 a 😀.pdf"},
		{"doc newline name", model.Quote{Kind: model.KindDocument, FileName: "a\nb"}, "📄 a b"},
		{"doc bad utf8", model.Quote{Kind: model.KindDocument, FileName: "a\xffb"}, "📄 a�b"},
		{"doc no name", model.Quote{Kind: model.KindDocument}, "📄 Document"},
		{"sticker", model.Quote{Kind: model.KindSticker}, "Sticker"},
		{"poll question", model.Quote{Kind: model.KindPoll, Text: "Lunch?"}, "📊 Lunch?"},
		{"poll bare", model.Quote{Kind: model.KindPoll}, "📊 Poll"},
		{"contact", model.Quote{Kind: model.KindContact}, "👤 Contact"},
		{"location", model.Quote{Kind: model.KindLocation}, "📍 Location"},
		{"deleted", model.Quote{Kind: model.KindDeleted, Text: "secret"}, "This message was deleted"},
		{"missing no text", model.Quote{Missing: true}, "Message"},
		{"missing text", model.Quote{Missing: true, Text: "old"}, "old"},
		{"missing image", model.Quote{Missing: true, Kind: model.KindImage}, "📷 Photo"},
		{"whitespace text", model.Quote{Text: " \n"}, "Message"},
		{"unsupported", model.Quote{Kind: model.KindUnsupported}, "Message"},
		{"huge", model.Quote{Text: big}, big},
	}
	for _, c := range cases {
		if got := QuoteSnippet(c.q); got != c.want {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
	}
}

func TestQuoteOf(t *testing.T) {
	m := model.Message{ID: "1", SenderID: "a@s.whatsapp.net", FromMe: true, Kind: model.KindImage, Text: "cap",
		Entities: []model.Entity{{Offset: 0, Length: 1}}, Media: &model.Media{FileName: "f.png", ThumbPath: "/t"}}
	q := QuoteOf(m)
	if q.MessageID != "1" || !q.FromMe || q.Kind != model.KindImage || q.Text != "cap" || q.FileName != "f.png" || q.ThumbPath != "/t" || len(q.Entities) != 1 || q.Missing {
		t.Fatalf("%+v", q)
	}
	m.FileName = "own.png"
	if QuoteOf(m).FileName != "own.png" {
		t.Fatal("message file name wins")
	}
	if q := QuoteOf(model.Message{ID: "2", Kind: model.KindText, Deleted: true, Text: "gone"}); q.Kind != model.KindDeleted || q.Text != "" {
		t.Fatalf("deleted: %+v", q)
	}
	if q := QuoteOf(model.Message{Kind: model.KindPoll, Poll: &model.Poll{Question: "Q?"}}); q.Text != "Q?" {
		t.Fatalf("poll: %+v", q)
	}
	if q := QuoteOf(model.Message{Kind: model.KindPoll}); q.Text != "" {
		t.Fatalf("poll without data: %+v", q)
	}
}

func TestQuoteSender(t *testing.T) {
	names := func(j string) (string, bool) {
		switch j {
		case "a@s.whatsapp.net":
			return " Alice\n", true
		case "blank@s.whatsapp.net":
			return "  ", true
		}
		return "", false
	}
	cases := []struct {
		q    model.Quote
		nf   NameFunc
		want string
		self bool
	}{
		{model.Quote{FromMe: true, SenderID: "a@s.whatsapp.net"}, names, "You", true},
		{model.Quote{SenderID: "a@s.whatsapp.net"}, names, "Alice", false},
		{model.Quote{SenderID: "b@s.whatsapp.net"}, names, "+b", false},
		{model.Quote{SenderID: "blank@s.whatsapp.net"}, names, "+blank", false},
		{model.Quote{SenderID: "123:5@s.whatsapp.net"}, nil, "+123", false},
		{model.Quote{SenderID: "999@lid"}, names, "~999", false},
		{model.Quote{}, names, "Unknown", false},
		{model.Quote{SenderID: "@s.whatsapp.net"}, nil, "Unknown", false},
	}
	for _, c := range cases {
		got, self := QuoteSender(c.q, c.nf)
		if got != c.want || self != c.self {
			t.Errorf("%+v: got %q,%v want %q,%v", c.q, got, self, c.want, c.self)
		}
	}
}

func TestQuoteSelection(t *testing.T) {
	m := model.Message{Kind: model.KindText, Text: "é @123 hello world", Entities: []model.Entity{
		{Type: textfmt.Mention, Offset: 3, Length: 4, Data: "123@s.whatsapp.net"},
		{Type: textfmt.Bold, Offset: 8, Length: 11},
	}}
	name := func(string) (string, bool) { return "My local name", true }
	shown, _ := RichTextWithNames(m.Text, m.Entities, name)
	end := strings.Index(shown, "hello") + 3
	got := QuoteSelection(m, shown, 5, end, name)
	if got != "@123 hel" {
		t.Fatalf("excerpt %q from %q", got, shown)
	}
	q := QuoteOf(m).WithSelection(got)
	if !q.Partial || len(q.Entities) != 2 || q.Entities[0].Offset != 0 || q.Entities[1].Offset != 5 || q.Entities[1].Length != 3 || m.Entities[1].Length != 11 {
		t.Fatalf("styles changed: %+v", q)
	}
	if s, _ := RichTextWithNames(q.Text, q.Entities, name); !strings.Contains(s, "My local name") {
		t.Fatalf("mention lost: %q", s)
	}
	if got := QuoteSelection(m, shown, 0, len(shown), name); got != "" {
		t.Fatalf("whole-message selection: %q", got)
	}
}

func TestQuoteSelectionSynthesizedGroupMention(t *testing.T) {
	const group = "123@g.us"
	m := model.Message{Kind: model.KindText, Text: "hi @123@g.us now"}
	names := func(jid string) (string, bool) {
		if jid == group {
			return "Group", true
		}
		return "", false
	}

	shown, _ := RichTextWithNames(m.Text, nil, names)
	if shown != "hi @Group now" {
		t.Fatalf("resolved shown %q", shown)
	}
	if got := QuoteSelection(m, shown, 0, len("hi @Group"), names); got != "hi @123@g.us" {
		t.Fatalf("resolved excerpt %q", got)
	}
	if got := QuoteSelection(m, shown, len("hi "), len("hi @Group"), names); got != "@123@g.us" {
		t.Fatalf("resolved selection %q", got)
	}
	if got := QuoteSelection(m, shown, len("hi @G"), len("hi @Gro"), names); got != "@123@g.us" {
		t.Fatalf("resolved partial selection %q", got)
	}

	for _, fallback := range []NameFunc{nil, func(string) (string, bool) { return "", false }} {
		raw, _ := RichTextWithNames(m.Text, nil, fallback)
		if raw != "hi @123 now" {
			t.Fatalf("fallback shown %q", raw)
		}
		if got := QuoteSelection(m, raw, len("hi "), len("hi @123"), fallback); got != "@123@g.us" {
			t.Fatalf("fallback selection %q", got)
		}
		if strings.Contains(QuoteSelection(m, raw, len("hi "), len("hi @123"), fallback), " now") {
			t.Fatal("selection leaked surrounding text")
		}
	}
}
