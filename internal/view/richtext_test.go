package view

import (
	"math"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
)

func ent(t model.EntityType, off, n int, data ...string) model.Entity {
	e := model.Entity{Type: t, Offset: off, Length: n}
	if len(data) > 0 {
		e.Data = data[0]
	}
	return e
}

func spansEqual(t *testing.T, got, want []AttrSpan) {
	t.Helper()
	if len(got) == 0 && len(want) == 0 {
		return
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("spans\n got %+v\nwant %+v", got, want)
	}
}

func TestPangoAttrs(t *testing.T) {
	cases := []struct {
		name string
		text string
		ents []model.Entity
		want []AttrSpan
	}{
		{name: "no entities", text: "plain"},
		{name: "overlapping bold and italic", text: "abcdef",
			ents: []model.Entity{ent(textfmt.Bold, 0, 4), ent(textfmt.Italic, 2, 4)},
			want: []AttrSpan{{Start: 0, End: 2, Bold: true}, {Start: 2, End: 4, Bold: true, Italic: true}, {Start: 4, End: 6, Italic: true}}},
		{name: "nested same start", text: "abcd",
			ents: []model.Entity{ent(textfmt.Strike, 0, 4), ent(textfmt.Bold, 0, 2)},
			want: []AttrSpan{{Start: 0, End: 2, Bold: true, Strike: true}, {Start: 2, End: 4, Strike: true}}},
		{name: "adjacent equal styles merge", text: "abcd",
			ents: []model.Entity{ent(textfmt.Bold, 0, 2), ent(textfmt.Bold, 2, 2)},
			want: []AttrSpan{{Start: 0, End: 4, Bold: true}}},
		{name: "gap keeps spans apart", text: "ab cd",
			ents: []model.Entity{ent(textfmt.Bold, 0, 2), ent(textfmt.Bold, 3, 2)},
			want: []AttrSpan{{Start: 0, End: 2, Bold: true}, {Start: 3, End: 5, Bold: true}}},
		{name: "code and pre are mono", text: "a b",
			ents: []model.Entity{ent(textfmt.Code, 0, 1), ent(textfmt.Pre, 2, 1)},
			want: []AttrSpan{{Start: 0, End: 1, Mono: true}, {Start: 2, End: 3, Mono: true}}},
		{name: "mention with JID", text: "hi @123 there",
			ents: []model.Entity{ent(textfmt.Mention, 3, 4, "123@s.whatsapp.net")},
			want: []AttrSpan{{Start: 3, End: 7, Mention: "123@s.whatsapp.net"}}},
		{name: "mention without data uses its text", text: "@123",
			ents: []model.Entity{ent(textfmt.Mention, 0, 4)},
			want: []AttrSpan{{Start: 0, End: 4, Mention: "@123"}}},
		{name: "url with normalized data", text: "see x.io now",
			ents: []model.Entity{ent(textfmt.URL, 4, 4, "https://x.io")},
			want: []AttrSpan{{Start: 4, End: 8, Link: "https://x.io"}}},
		{name: "url without data uses its text", text: "https://x.io",
			ents: []model.Entity{ent(textfmt.URL, 0, 12)},
			want: []AttrSpan{{Start: 0, End: 12, Link: "https://x.io"}}},
		{name: "inner link wins", text: "abcdef",
			ents: []model.Entity{ent(textfmt.URL, 0, 6, "outer"), ent(textfmt.URL, 2, 2, "inner")},
			want: []AttrSpan{{Start: 0, End: 2, Link: "outer"}, {Start: 2, End: 4, Link: "inner"}, {Start: 4, End: 6, Link: "outer"}}},
		{name: "bold url", text: "x.io",
			ents: []model.Entity{ent(textfmt.Bold, 0, 4), ent(textfmt.URL, 0, 4, "https://x.io")},
			want: []AttrSpan{{Start: 0, End: 4, Bold: true, Link: "https://x.io"}}},
		{name: "quote lines merge", text: "a\nb\nc",
			ents: []model.Entity{ent(textfmt.Quote, 2, 1), ent(textfmt.Quote, 0, 1)},
			want: []AttrSpan{{Start: 0, End: 3, Quote: true}}},
		{name: "quote blocks apart stay apart", text: "a\n\nb",
			ents: []model.Entity{ent(textfmt.Quote, 0, 1), ent(textfmt.Quote, 3, 1)},
			want: []AttrSpan{{Start: 0, End: 1, Quote: true}, {Start: 3, End: 4, Quote: true}}},
		{name: "quote not joined across other char", text: "a b",
			ents: []model.Entity{ent(textfmt.Quote, 0, 1), ent(textfmt.Quote, 2, 1)},
			want: []AttrSpan{{Start: 0, End: 1, Quote: true}, {Start: 2, End: 3, Quote: true}}},
		{name: "overlapping and contained quotes", text: "abcdef",
			ents: []model.Entity{ent(textfmt.Quote, 0, 4), ent(textfmt.Quote, 2, 4), ent(textfmt.Quote, 1, 1)},
			want: []AttrSpan{{Start: 0, End: 6, Quote: true}}},
		{name: "quote with bold", text: "ab",
			ents: []model.Entity{ent(textfmt.Quote, 0, 2), ent(textfmt.Bold, 1, 1)},
			want: []AttrSpan{{Start: 0, End: 1, Quote: true}, {Start: 1, End: 2, Bold: true, Quote: true}}},
		{name: "list items styled", text: "- a\n1. b",
			ents: []model.Entity{ent(textfmt.BulletItem, 0, 3), ent(textfmt.NumberedItem, 4, 4)},
			want: []AttrSpan{{Start: 0, End: 3, Bullet: true}, {Start: 4, End: 8, Numbered: true}}},
		{name: "multi-byte", text: "héllo 😀 wörld",
			ents: []model.Entity{ent(textfmt.Bold, 0, 6), ent(textfmt.Italic, 7, 4), ent(textfmt.Strike, 12, 6)},
			want: []AttrSpan{{Start: 0, End: 6, Bold: true}, {Start: 7, End: 11, Italic: true}, {Start: 12, End: 18, Strike: true}}},
		{name: "invalid entities ignored", text: "héllo",
			ents: []model.Entity{
				ent(textfmt.Bold, -1, 2), ent(textfmt.Bold, 0, 0), ent(textfmt.Bold, 0, -3),
				ent(textfmt.Bold, 2, 1), // splits é
				ent(textfmt.Bold, 0, 2), // ends inside é
				ent(textfmt.Bold, 4, 9), // past the end
				ent(textfmt.Bold, math.MaxInt, math.MaxInt),
				ent(textfmt.Bold, 1, math.MaxInt),
				ent(0, 0, 1), // unknown type
			}},
		{name: "unknown type next to bold", text: "ab",
			ents: []model.Entity{ent(99, 0, 2), ent(textfmt.Bold, 1, 1)},
			want: []AttrSpan{{Start: 1, End: 2, Bold: true}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			spansEqual(t, PangoAttrs(c.text, c.ents), c.want)
		})
	}
}

func TestPangoAttrsFromParse(t *testing.T) {
	text, ents := textfmt.Parse("*bold _both_* ~st~ `code` https://example.com @15551234 é", []string{"15551234@s.whatsapp.net"})
	got := PangoAttrs(text, ents)
	find := func(sub string) AttrSpan {
		t.Helper()
		i := strings.Index(text, sub)
		for _, sp := range got {
			if sp.Start == i && sp.End == i+len(sub) {
				return sp
			}
		}
		t.Fatalf("no span for %q in %q: %+v", sub, text, got)
		return AttrSpan{}
	}
	if sp := find("bold "); !sp.Bold || sp.Italic {
		t.Errorf("bold: %+v", sp)
	}
	if sp := find("both"); !sp.Bold || !sp.Italic {
		t.Errorf("both: %+v", sp)
	}
	if sp := find("st"); !sp.Strike {
		t.Errorf("strike: %+v", sp)
	}
	if sp := find("code"); !sp.Mono {
		t.Errorf("code: %+v", sp)
	}
	if sp := find("https://example.com"); sp.Link != "https://example.com" {
		t.Errorf("url: %+v", sp)
	}
	if sp := find("@15551234"); sp.Mention != "15551234@s.whatsapp.net" {
		t.Errorf("mention: %+v", sp)
	}
}

// TestPangoAttrsProperties checks invariants over random multi-byte texts
// and random (often invalid) entities: spans are sorted, disjoint, non-empty,
// inside the text, on rune boundaries and styled.
func TestPangoAttrsProperties(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	alphabet := []string{"a", "b", " ", "\n", "é", "😀", "中", "*"}
	for iter := 0; iter < 3000; iter++ {
		var b strings.Builder
		for n := rng.IntN(30); n > 0; n-- {
			b.WriteString(alphabet[rng.IntN(len(alphabet))])
		}
		text := b.String()
		var ents []model.Entity
		for n := rng.IntN(8); n > 0; n-- {
			ents = append(ents, model.Entity{
				Type:   model.EntityType(rng.IntN(12)),
				Offset: rng.IntN(len(text)+3) - 1,
				Length: rng.IntN(len(text)+3) - 1,
				Data:   "d",
			})
		}
		for _, fn := range []func(string, []model.Entity) (string, []AttrSpan){
			func(s string, e []model.Entity) (string, []AttrSpan) { return s, PangoAttrs(s, e) },
			RichText,
		} {
			out, spans := fn(text, ents)
			prevEnd := 0
			for _, sp := range spans {
				if sp.Start < prevEnd || sp.End <= sp.Start || sp.End > len(out) {
					t.Fatalf("bad span %+v (prev end %d) in %q from %q %+v", sp, prevEnd, out, text, ents)
				}
				if !runeBoundary(out, sp.Start) || !runeBoundary(out, sp.End) {
					t.Fatalf("span %+v splits a rune in %q", sp, out)
				}
				if !sp.styled() {
					t.Fatalf("unstyled span %+v", sp)
				}
				prevEnd = sp.End
			}
			if !utf8.ValidString(out) && utf8.ValidString(text) {
				t.Fatalf("output %q not valid UTF-8", out)
			}
		}
	}
}

func TestRichText(t *testing.T) {
	cases := []struct {
		name, in, text string
		want           []AttrSpan
	}{
		{name: "plain", in: "hello", text: "hello"},
		{name: "fenced block drops fence newlines", in: "```\ncode\n```", text: "code",
			want: []AttrSpan{{Start: 0, End: 4, Mono: true}}},
		{name: "block then bold", in: "```\nx\n```\n*b*", text: "x\nb",
			want: []AttrSpan{{Start: 0, End: 1, Mono: true}, {Start: 2, End: 3, Bold: true}}},
		{name: "only one newline trimmed per side", in: "```\n\nx\n\n```", text: "\nx\n",
			want: []AttrSpan{{Start: 0, End: 3, Mono: true}}},
		{name: "inline block untouched", in: "a ```b``` c", text: "a b c",
			want: []AttrSpan{{Start: 2, End: 3, Mono: true}}},
		{name: "mid-line newline-only block kept", in: "x```\n```y", text: "x\ny",
			want: []AttrSpan{{Start: 1, End: 2, Mono: true}}},
		{name: "newline-only block alone vanishes", in: "```\n```", text: ""},
		{name: "multi-byte inside block", in: "```\né😀\n```\n_i_", text: "é😀\ni",
			want: []AttrSpan{{Start: 0, End: 6, Mono: true}, {Start: 7, End: 8, Italic: true}}},
		{name: "block mid-line keeps its separating newlines", in: "foo ```\ncode\nmore\n``` bar", text: "foo \ncode\nmore\n bar",
			want: []AttrSpan{{Start: 4, End: 15, Mono: true}}},
		{name: "block after a line keeps the trailing newline before text", in: "foo\n```\ncode\n``` bar", text: "foo\ncode\n bar",
			want: []AttrSpan{{Start: 4, End: 9, Mono: true}}},
		{name: "block before a newline drops both", in: "a ```x``` b\n```\ny\n```\nz", text: "a x b\ny\nz",
			want: []AttrSpan{{Start: 2, End: 3, Mono: true}, {Start: 6, End: 7, Mono: true}}},
		{name: "bullet list renders bullet dot", in: "- one\n* two", text: "• one\n• two",
			want: []AttrSpan{{Start: 0, End: len("• one"), Bullet: true}, {Start: len("• one\n"), End: len("• one\n• two"), Bullet: true}}},
		{name: "bullet list shifts nested bold span", in: "- *bold*", text: "• bold",
			want: []AttrSpan{{Start: 0, End: len("• "), Bullet: true}, {Start: len("• "), End: len("• bold"), Bold: true, Bullet: true}}},
		{name: "numbered list preserved", in: "1. first\n2. second", text: "1. first\n2. second",
			want: []AttrSpan{{Start: 0, End: 8, Numbered: true}, {Start: 9, End: 18, Numbered: true}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			plain, ents := textfmt.Parse(c.in, nil)
			text, spans := RichText(plain, ents)
			if text != c.text {
				t.Fatalf("text = %q, want %q", text, c.text)
			}
			spansEqual(t, spans, c.want)
		})
	}
	// Entities that would be invalid are dropped before trimming.
	text, spans := RichText("\nab\n", []model.Entity{ent(textfmt.Pre, 0, 4), ent(textfmt.Pre, 3, 9)})
	if text != "ab" || len(spans) != 1 || spans[0] != (AttrSpan{Start: 0, End: 2, Mono: true}) {
		t.Fatalf("got %q %+v", text, spans)
	}
	// A one-byte block of "\n" mid-line is kept; at the start of a line
	// before more text it is dropped once, not twice.
	text, spans = RichText("a\nb", []model.Entity{ent(textfmt.Pre, 1, 1)})
	if text != "a\nb" || len(spans) != 1 || spans[0] != (AttrSpan{Start: 1, End: 2, Mono: true}) {
		t.Fatalf("got %q %+v", text, spans)
	}
	text, spans = RichText("a\n\nb", []model.Entity{ent(textfmt.Pre, 2, 1)})
	if text != "a\nb" || len(spans) != 0 {
		t.Fatalf("got %q %+v", text, spans)
	}
}

func TestSingleLine(t *testing.T) {
	text, spans := singleLine("a\r\nb\nc\rd", []AttrSpan{{Start: 0, End: 4, Bold: true}, {Start: 1, End: 3, Italic: true}, {Start: 2, End: 3, Strike: true}})
	if text != "a b c d" {
		t.Fatalf("text = %q", text)
	}
	spansEqual(t, spans, []AttrSpan{{Start: 0, End: 3, Bold: true}, {Start: 1, End: 2, Italic: true}})
	text, spans = singleLine("abc", []AttrSpan{{Start: 0, End: 1, Bold: true}})
	if text != "abc" || len(spans) != 1 {
		t.Fatalf("unchanged: %q %+v", text, spans)
	}
}

func TestPreviewRich(t *testing.T) {
	boldLink := []model.Entity{ent(textfmt.Bold, 0, 8), ent(textfmt.URL, 0, 4, "https://x.io"), ent(textfmt.Mention, 9, 4, "1@s.whatsapp.net"), ent(textfmt.Quote, 14, 1)}
	cases := []struct {
		name string
		c    model.Chat
		text string
		want []AttrSpan
	}{
		{name: "direct", c: model.Chat{LastMessage: "x.io bob @123\nq", LastEntities: boldLink}, text: "x.io bob @123 q",
			want: []AttrSpan{{Start: 0, End: 8, Bold: true}}},
		{name: "group sender prefix", c: model.Chat{Kind: model.ChatGroup, LastSender: "Tom", LastMessage: "hi *b*", LastEntities: []model.Entity{ent(textfmt.Italic, 0, 2)}},
			text: "Tom: hi *b*", want: []AttrSpan{{Start: 5, End: 7, Italic: true}}},
		{name: "own group message has no prefix", c: model.Chat{Kind: model.ChatGroup, LastFromMe: true, LastSender: "Me", LastMessage: "ok", LastEntities: []model.Entity{ent(textfmt.Bold, 0, 2)}},
			text: "ok", want: []AttrSpan{{Start: 0, End: 2, Bold: true}}},
		{name: "photo caption", c: model.Chat{LastKind: model.KindImage, LastMessage: "nice\npic", LastEntities: []model.Entity{ent(textfmt.Strike, 5, 3)}},
			text: "📷 Photo: nice pic", want: []AttrSpan{{Start: len("📷 Photo: nice "), End: len("📷 Photo: nice pic"), Strike: true}}},
		{name: "photo without caption", c: model.Chat{LastKind: model.KindImage}, text: "📷 Photo"},
		{name: "code block", c: model.Chat{LastMessage: "\nfmt\n", LastEntities: []model.Entity{ent(textfmt.Pre, 0, 5)}}, text: "fmt",
			want: []AttrSpan{{Start: 0, End: 3, Mono: true}}},
		{name: "link-only spans vanish", c: model.Chat{LastMessage: "x.io", LastEntities: []model.Entity{ent(textfmt.URL, 0, 4, "https://x.io")}}, text: "x.io"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			text, spans := PreviewRich(c.c)
			if text != c.text {
				t.Fatalf("text = %q, want %q", text, c.text)
			}
			spansEqual(t, spans, c.want)
			if PreviewText(c.c) != text {
				t.Fatal("PreviewText differs from PreviewRich")
			}
		})
	}
	// Adjacent spans that only differed by link merge once links are removed.
	got := textStyleOnly([]AttrSpan{{Start: 0, End: 2, Bold: true, Link: "a"}, {Start: 2, End: 4, Bold: true}})
	spansEqual(t, got, []AttrSpan{{Start: 0, End: 4, Bold: true}})
}

func TestBubbleRich(t *testing.T) {
	text, spans, ph := BubbleRich(model.Message{Kind: model.KindText, Text: "hi bold", Entities: []model.Entity{ent(textfmt.Bold, 3, 4)}})
	if text != "hi bold" || ph != 0 {
		t.Fatalf("text = %q ph=%d", text, ph)
	}
	spansEqual(t, spans, []AttrSpan{{Start: 3, End: 7, Bold: true}})

	text, spans, ph = BubbleRich(model.Message{Kind: model.KindImage, Text: "cap _i_", Entities: []model.Entity{ent(textfmt.Italic, 4, 1)}})
	if want := "📷 Photo\ncap _i_"; text != want || ph != len("📷 Photo") {
		t.Fatalf("text = %q ph=%d", text, ph)
	}
	spansEqual(t, spans, []AttrSpan{{Start: ph + 1 + 4, End: ph + 1 + 5, Italic: true}})

	text, spans, ph = BubbleRich(model.Message{Kind: model.KindDocument, FileName: "a.pdf"})
	if text != "📄 a.pdf" || ph != len(text) || spans != nil {
		t.Fatalf("doc = %q ph=%d spans=%+v", text, ph, spans)
	}
	text, _, ph = BubbleRich(model.Message{Kind: model.KindDeleted, Deleted: true})
	if text != "🚫 This message was deleted" || ph != len(text) {
		t.Fatalf("deleted = %q", text)
	}
}

// TestSameChatCoversEveryField flips each field of model.Chat in turn: a
// field added to the model but not to SameChat fails here.
func TestSameChatCoversEveryField(t *testing.T) {
	base := model.Chat{ID: "a", LastAt: time.Unix(5, 0), LastEntities: []model.Entity{ent(textfmt.Bold, 0, 1)}}
	if !SameChat(base, base) {
		t.Fatal("chat differs from itself")
	}
	same := base
	same.LastAt = time.Unix(5, 0).In(time.FixedZone("x", 3600))
	same.LastEntities = append([]model.Entity(nil), base.LastEntities...)
	if !SameChat(base, same) {
		t.Fatal("equal instants or copied entities compare different")
	}
	rt := reflect.TypeOf(base)
	for i := 0; i < rt.NumField(); i++ {
		other := base
		f := reflect.ValueOf(&other).Elem().Field(i)
		switch f.Kind() {
		case reflect.Pointer:
			f.Set(reflect.New(f.Type().Elem()))
		case reflect.String:
			f.SetString(f.String() + "x")
		case reflect.Int:
			f.SetInt(f.Int() + 1)
		case reflect.Bool:
			f.SetBool(!f.Bool())
		case reflect.Slice:
			f.Set(reflect.ValueOf([]model.Entity{ent(textfmt.Italic, 0, 1)}))
		case reflect.Struct: // time.Time
			f.Set(reflect.ValueOf(time.Unix(99, 0)))
		default:
			t.Fatalf("field %s: unhandled kind %s", rt.Field(i).Name, f.Kind())
		}
		if SameChat(base, other) {
			t.Errorf("SameChat ignores field %s", rt.Field(i).Name)
		}
	}
}

func TestSameChatChannelSummary(t *testing.T) {
	a, b := model.Chat{Channel: &model.ChannelSummary{Followers: 5}}, model.Chat{Channel: &model.ChannelSummary{Followers: 5}}
	if !SameChat(a, b) {
		t.Fatal("independent copies of a summary differ")
	}
	b.Channel.Followers++
	if SameChat(a, b) {
		t.Fatal("follower count change ignored")
	}
}

func TestMessageLinksWithoutMetadata(t *testing.T) {
	text := "🙂 @42 go.dev/a_(b). code.io https://example.org www.test.com"
	at := func(part string) int { return strings.Index(text, part) }
	m := model.Message{Kind: model.KindText, Text: text, Entities: []model.Entity{
		ent(textfmt.Mention, at("@42"), 3, "42@s.whatsapp.net"),
		ent(textfmt.Bold, at("go.dev"), 6),
		ent(textfmt.Code, at("code.io"), 7),
		ent(textfmt.URL, at("https://"), len("https://example.org"), "https://example.org"),
	}}
	resolve := func(string) (string, bool) { return "name.com", true }
	body, spans, _ := BubbleRichWithNames(m, resolve)
	lookup := func(part string) AttrSpan {
		i := strings.Index(body, part)
		for _, s := range spans {
			if i >= s.Start && i < s.End {
				return s
			}
		}
		return AttrSpan{}
	}
	if s := lookup("go.dev"); s.Link != "https://go.dev/a_(b)" || !s.Bold || lookup("/a_").Link != s.Link || lookup(". code").Link != "" {
		t.Fatalf("bare domain or punctuation in %q: %+v", body, spans)
	}
	if lookup("name.com").Link != "" || lookup("code.io").Link != "" || lookup("https://").Link != "https://example.org" || lookup("www.test.com").Link != "http://www.test.com" {
		t.Fatalf("unexpected spans in %q: %+v", body, spans)
	}
	m.Kind = model.KindImage
	if caption, attrs := CaptionRichWithNames(m, resolve); caption != body || !reflect.DeepEqual(attrs, spans) {
		t.Fatal("caption differs from message")
	}
	if len(m.Entities) != 4 || m.Text != text {
		t.Fatal("changed original message")
	}
}

func TestBubbleIgnoresInvalidLinks(t *testing.T) {
	for _, text := range []string{"ftp://example.com", "file:///example.org", "https://user@example.org", "https://example.org/%zz"} {
		m := model.Message{Kind: model.KindText, Text: text, Entities: []model.Entity{ent(textfmt.URL, 0, len(text), text)}}
		if _, spans, _ := BubbleRich(m); len(spans) != 0 {
			t.Errorf("%q: %+v", text, spans)
		}
	}
}
