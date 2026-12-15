package textfmt

import (
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestMentionAll(t *testing.T) {
	for _, input := range []string{"@all", "Hi @all!", "*@all*", "🎉 @all and @123"} {
		if !HasMentionAll(input) {
			t.Errorf("missed %q", input)
		}
	}
	for _, input := range []string{"foo@all.example", "@allison", "@all2", "@all_name", "https://example.com/@all", "`@all`", "```@all```"} {
		if HasMentionAll(input) {
			t.Errorf("false group mention in %q", input)
		}
	}
	if _, ents := Parse("@all", nil); len(ents) != 0 {
		t.Fatalf("unflagged message notified the group: %+v", ents)
	}
	text, ents := ParseWithAll("Hi @all and @123", []string{"123@lid"}, true)
	if text != "Hi @all and @123" || len(ents) != 2 || ents[0] != (Entity{Type: Mention, Offset: 3, Length: 4}) || ents[1].Data != "123@lid" {
		t.Fatalf("mixed mentions %q %+v", text, ents)
	}
}

type parseCase struct {
	name     string
	in       string
	mentions []string
	text     string
	ents     []Entity
}

func ent(t EntityType, off, n int, data ...string) Entity {
	e := Entity{Type: t, Offset: off, Length: n}
	if len(data) > 0 {
		e.Data = data[0]
	}
	return e
}

func runParseCases(t *testing.T, cases []parseCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			text, ents := Parse(tc.in, tc.mentions)
			if text != tc.text {
				t.Errorf("Parse(%q) text = %q, want %q", tc.in, text, tc.text)
			}
			if !reflect.DeepEqual(ents, tc.ents) {
				t.Errorf("Parse(%q) ents = %+v, want %+v", tc.in, ents, tc.ents)
			}
			checkInvariants(t, tc.in, text, ents)
		})
	}
}

func TestParseInline(t *testing.T) {
	runParseCases(t, []parseCase{
		{name: "bold", in: "*hi*", text: "hi", ents: []Entity{ent(Bold, 0, 2)}},
		{name: "italic and bold", in: "_a_ *b*", text: "a b", ents: []Entity{ent(Italic, 0, 1), ent(Bold, 2, 1)}},
		{name: "nested bold italic", in: "*_x_*", text: "x", ents: []Entity{ent(Bold, 0, 1), ent(Italic, 0, 1)}},
		{name: "nested italic bold", in: "_*x*_", text: "x", ents: []Entity{ent(Italic, 0, 1), ent(Bold, 0, 1)}},
		{name: "triple nesting", in: "~*_x_*~", text: "x", ents: []Entity{ent(Strike, 0, 1), ent(Bold, 0, 1), ent(Italic, 0, 1)}},
		{name: "inner span", in: "*a _b_ c*", text: "a b c", ents: []Entity{ent(Bold, 0, 5), ent(Italic, 2, 1)}},
		{name: "intra-word underscores", in: "file_name_v2.txt", text: "file_name_v2.txt"},
		{name: "arithmetic", in: "2*3*4", text: "2*3*4"},
		{name: "unclosed", in: "*unclosed", text: "*unclosed"},
		{name: "code suppresses inner", in: "`a *b*`", text: "a *b*", ents: []Entity{ent(Code, 0, 5)}},
		{name: "no newline span", in: "*multi\nline*", text: "*multi\nline*"},
		{name: "strike", in: "~s~", text: "s", ents: []Entity{ent(Strike, 0, 1)}},
		{name: "emoji", in: "*😀*", text: "😀", ents: []Entity{ent(Bold, 0, 4)}},
		{name: "opener before space", in: "x * a*", text: "x * a*"},
		{name: "closer after space", in: "*a *", text: "*a *"},
		{name: "opener after letter", in: "a*b*", text: "a*b*"},
		{name: "closer before letter", in: "*a*b", text: "*a*b"},
		{name: "punctuation around", in: "(*a*)", text: "(a)", ents: []Entity{ent(Bold, 1, 1)}},
		{name: "emoji neighbours", in: "😀*a*😀", text: "😀a😀", ents: []Entity{ent(Bold, 4, 1)}},
		{name: "two spans", in: "*a* *b*", text: "a b", ents: []Entity{ent(Bold, 0, 1), ent(Bold, 2, 1)}},
		{name: "adjacent different markers", in: "*a*_b_", text: "ab", ents: []Entity{ent(Bold, 0, 1), ent(Italic, 1, 1)}},
		{name: "empty markers", in: "**", text: "**"},
		{name: "doubled markers", in: "**bold**", text: "*bold*", ents: []Entity{ent(Bold, 1, 4)}},
		{name: "marker run", in: "***", text: "***"},
		{name: "code closed before backtick", in: "`a``", text: "a`", ents: []Entity{ent(Code, 0, 1)}},
		{name: "same type does not nest", in: "*a *b* c*", text: "a *b c*", ents: []Entity{ent(Bold, 0, 4)}},
		{name: "crossing markers leftmost wins", in: "*a _b* c_", text: "a _b c_", ents: []Entity{ent(Bold, 0, 4)}},
		{name: "code of a marker", in: "`*`", text: "*", ents: []Entity{ent(Code, 0, 1)}},
		{name: "multibyte content", in: "_çağ_", text: "çağ", ents: []Entity{ent(Italic, 0, 5)}},
		{name: "lone marker", in: "*", text: "*"},
		{name: "spans per line", in: "*a*\n_b_", text: "a\nb", ents: []Entity{ent(Bold, 0, 1), ent(Italic, 2, 1)}},
		{name: "unicode space is space", in: "* a*", text: "* a*"},
		{name: "empty", in: "", text: ""},
		{name: "plain", in: "hello world", text: "hello world"},
	})
}

func TestParsePre(t *testing.T) {
	block := "```\nfunc main() {\n\tprintln(\"*x*\")\n}\n```"
	content := "\nfunc main() {\n\tprintln(\"*x*\")\n}\n"
	runParseCases(t, []parseCase{
		{name: "multi-line block", in: block, text: content, ents: []Entity{ent(Pre, 0, len(content))}},
		{name: "inline pre", in: "x ```a *b*``` y", text: "x a *b* y", ents: []Entity{ent(Pre, 2, 5)}},
		{name: "no URL in pre", in: "```a\nhttps://x.io```", text: "a\nhttps://x.io", ents: []Entity{ent(Pre, 0, 14)}},
		{name: "no line markers in pre", in: "```a\n> b\n- c```", text: "a\n> b\n- c", ents: []Entity{ent(Pre, 0, 9)}},
		{name: "unclosed fence", in: "```abc", text: "```abc"},
		{name: "empty fence", in: "``````", text: "``````"},
		{name: "lone fence", in: "```", text: "```"},
		{name: "fence at end", in: "a ```", text: "a ```"},
		{name: "two blocks", in: "```a``` ```b```", text: "a b", ents: []Entity{ent(Pre, 0, 1), ent(Pre, 2, 1)}},
		{name: "quote after block", in: "```a```\n> q", text: "a\nq", ents: []Entity{ent(Pre, 0, 1), ent(Quote, 2, 1)}},
		{name: "block inside quote line", in: "> ```a\nb``` c", text: "a\nb c", ents: []Entity{ent(Quote, 0, 5), ent(Pre, 0, 3)}},
		{name: "inline around block", in: "*a* ```b``` _c_", text: "a b c", ents: []Entity{ent(Bold, 0, 1), ent(Pre, 2, 1), ent(Italic, 4, 1)}},
		{name: "no span across block", in: "*a ```b``` c*", text: "*a b c*", ents: []Entity{ent(Pre, 3, 1)}},
		{name: "pre needs no word boundary", in: "x```y```z", text: "xyz", ents: []Entity{ent(Pre, 1, 1)}},
	})
}

func TestParseLines(t *testing.T) {
	runParseCases(t, []parseCase{
		{name: "quote", in: "> quoted", text: "quoted", ents: []Entity{ent(Quote, 0, 6)}},
		{name: "two quote lines", in: "> a\n> b", text: "a\nb", ents: []Entity{ent(Quote, 0, 1), ent(Quote, 2, 1)}},
		{name: "quote then plain", in: "> a\nb", text: "a\nb", ents: []Entity{ent(Quote, 0, 1)}},
		{name: "quote with bold", in: "> *a*", text: "a", ents: []Entity{ent(Quote, 0, 1), ent(Bold, 0, 1)}},
		{name: "nested quote marker literal", in: "> > a", text: "> a", ents: []Entity{ent(Quote, 0, 3)}},
		{name: "quote without space", in: ">no", text: ">no"},
		{name: "empty quote", in: "> ", text: "> "},
		{name: "blank quote", in: ">    \nx", text: ">    \nx"},
		{name: "quote mid line", in: "a > b", text: "a > b"},
		{name: "quote crlf", in: "> a\r\nb", text: "a\r\nb", ents: []Entity{ent(Quote, 0, 2)}},
		{name: "dash bullet", in: "- item", text: "- item", ents: []Entity{ent(BulletItem, 0, 6)}},
		{name: "star bullet", in: "* item", text: "* item", ents: []Entity{ent(BulletItem, 0, 6)}},
		{name: "star bullet with bold", in: "* *b*", text: "* b", ents: []Entity{ent(BulletItem, 0, 3), ent(Bold, 2, 1)}},
		{name: "bullet with bold", in: "- *bold* item", text: "- bold item", ents: []Entity{ent(BulletItem, 0, 11), ent(Bold, 2, 4)}},
		{name: "bullets", in: "- a\n- b", text: "- a\n- b", ents: []Entity{ent(BulletItem, 0, 3), ent(BulletItem, 4, 3)}},
		{name: "numbered", in: "1. first\n2. second", text: "1. first\n2. second",
			ents: []Entity{ent(NumberedItem, 0, 8), ent(NumberedItem, 9, 9)}},
		{name: "numbered multi digit", in: "10. ten", text: "10. ten", ents: []Entity{ent(NumberedItem, 0, 7)}},
		{name: "dash without space", in: "-item", text: "-item"},
		{name: "empty bullet", in: "- ", text: "- "},
		{name: "indented bullet", in: " - item", text: " - item"},
		{name: "numbered without space", in: "1.x", text: "1.x"},
		{name: "numbered without dot", in: "1 x", text: "1 x"},
		{name: "numbered empty", in: "1.  ", text: "1.  "},
		{name: "bare number", in: "42", text: "42"},
		{name: "line after list", in: "- a\nplain", text: "- a\nplain", ents: []Entity{ent(BulletItem, 0, 3)}},
		{name: "bullet with block", in: "- ```x```", text: "- x", ents: []Entity{ent(BulletItem, 0, 3), ent(Pre, 2, 1)}},
	})
}

func TestParseURLs(t *testing.T) {
	runParseCases(t, []parseCase{
		{name: "trailing dot", in: "see https://x.io/a?b=1.", text: "see https://x.io/a?b=1.",
			ents: []Entity{ent(URL, 4, 18, "https://x.io/a?b=1")}},
		{name: "www", in: "www.foo.com", text: "www.foo.com", ents: []Entity{ent(URL, 0, 11, "http://www.foo.com")}},
		{name: "no URL in code", in: "`https://x.io`", text: "https://x.io", ents: []Entity{ent(Code, 0, 12)}},
		{name: "bold URL", in: "*https://x.io*", text: "https://x.io", ents: []Entity{ent(Bold, 0, 12), ent(URL, 0, 12, "https://x.io")}},
		{name: "no italics inside URL", in: "https://x.io/_a_b_", text: "https://x.io/_a_b_",
			ents: []Entity{ent(URL, 0, 17, "https://x.io/_a_b")}},
		{name: "balanced parens kept", in: "(https://en.wikipedia.org/wiki/Go_(lang))", text: "(https://en.wikipedia.org/wiki/Go_(lang))",
			ents: []Entity{ent(URL, 1, 39, "https://en.wikipedia.org/wiki/Go_(lang)")}},
		{name: "comma", in: "visit http://a.b, then", text: "visit http://a.b, then", ents: []Entity{ent(URL, 6, 10, "http://a.b")}},
		{name: "upper case scheme", in: "HTTPS://X.IO", text: "HTTPS://X.IO", ents: []Entity{ent(URL, 0, 12, "https://X.IO")}},
		{name: "mixed case scheme", in: "hTtP://a.b/C", text: "hTtP://a.b/C", ents: []Entity{ent(URL, 0, 12, "http://a.b/C")}},
		{name: "upper case www", in: "WWW.X.IO", text: "WWW.X.IO", ents: []Entity{ent(URL, 0, 8, "http://WWW.X.IO")}},
		{name: "glued to word", in: "xhttps://x.io", text: "xhttps://x.io"},
		{name: "www within a domain", in: "awww.x.io", text: "awww.x.io", ents: []Entity{ent(URL, 0, 9, "https://awww.x.io")}},
		{name: "scheme only", in: "https://", text: "https://"},
		{name: "scheme and punctuation", in: "https://.", text: "https://."},
		{name: "scheme and path only", in: "https:///x", text: "https:///x"},
		{name: "www only", in: "www.", text: "www."},
		{name: "www trimmed into prefix", in: "www.!", text: "www.!"},
		{name: "www dots", in: "www...", text: "www..."},
		{name: "www without tld", in: "www.foo", text: "www.foo"},
		{name: "www dot host", in: "www..com", text: "www..com"},
		{name: "mixed URLs", in: "a.io https://a.io www.b.io", text: "a.io https://a.io www.b.io",
			ents: []Entity{ent(URL, 0, 4, "https://a.io"), ent(URL, 5, 12, "https://a.io"), ent(URL, 18, 8, "http://www.b.io")}},
		{name: "bare with port and path", in: "🌐 (go.dev:8080/a?q=1).", text: "🌐 (go.dev:8080/a?q=1).",
			ents: []Entity{ent(URL, 6, len("go.dev:8080/a?q=1"), "https://go.dev:8080/a?q=1")}},
		{name: "no partial matches", in: "a@example.com ftp://example.org foo.zzz 1.2.3 example.com4", text: "a@example.com ftp://example.org foo.zzz 1.2.3 example.com4"},
		{name: "URL in quote", in: "> https://x.io", text: "https://x.io", ents: []Entity{ent(Quote, 0, 12), ent(URL, 0, 12, "https://x.io")}},
		{name: "quotes trimmed", in: "\"https://x.io/a\"", text: "\"https://x.io/a\"", ents: []Entity{ent(URL, 1, 14, "https://x.io/a")}},
		{name: "unbalanced bracket", in: "[https://x.io/a]", text: "[https://x.io/a]", ents: []Entity{ent(URL, 1, 14, "https://x.io/a")}},
		{name: "code closer inside URL ignored", in: "`https://x.io/a`b` c", text: "https://x.io/a`b c",
			ents: []Entity{ent(Code, 0, 16)}},
		{name: "after emoji", in: "😀https://x.io", text: "😀https://x.io", ents: []Entity{ent(URL, 4, 12, "https://x.io")}},
	})
}

func TestParseMentions(t *testing.T) {
	pn := "919876543210@s.whatsapp.net"
	runParseCases(t, []parseCase{
		{name: "phone mention", in: "hi @919876543210", mentions: []string{pn}, text: "hi @919876543210",
			ents: []Entity{ent(Mention, 3, 13, pn)}},
		{name: "not mentioned", in: "@123", mentions: []string{pn}, text: "@123"},
		{name: "no mentions list", in: "@919876543210", text: "@919876543210"},
		{name: "lid", in: "@1234 ok", mentions: []string{"1234@lid"}, text: "@1234 ok", ents: []Entity{ent(Mention, 0, 5, "1234@lid")}},
		{name: "device jid", in: "@1234", mentions: []string{"1234:5@s.whatsapp.net"}, text: "@1234",
			ents: []Entity{ent(Mention, 0, 5, "1234:5@s.whatsapp.net")}},
		{name: "agent jid", in: "@1234", mentions: []string{"1234.0:5@s.whatsapp.net"}, text: "@1234",
			ents: []Entity{ent(Mention, 0, 5, "1234.0:5@s.whatsapp.net")}},
		{name: "email like", in: "a@1234", mentions: []string{"1234@lid"}, text: "a@1234"},
		{name: "digits run on", in: "@1234x", mentions: []string{"1234@lid"}, text: "@1234x"},
		{name: "longer digits", in: "@12345", mentions: []string{"1234@lid"}, text: "@12345"},
		{name: "bare at", in: "@ x @", mentions: []string{"1234@lid"}, text: "@ x @"},
		{name: "bold mention", in: "*@1234*", mentions: []string{"1234@lid"}, text: "@1234",
			ents: []Entity{ent(Bold, 0, 5), ent(Mention, 0, 5, "1234@lid")}},
		{name: "code mention", in: "`@1234`", mentions: []string{"1234@lid"}, text: "@1234", ents: []Entity{ent(Code, 0, 5)}},
		{name: "invalid jids ignored", in: "@1234 @99", mentions: []string{"", "abc", "@s.whatsapp.net", "12a@s", "99", ":5@s.whatsapp.net"},
			text: "@1234 @99"},
		{name: "first jid wins", in: "@1234", mentions: []string{"1234@lid", "1234@s.whatsapp.net"}, text: "@1234",
			ents: []Entity{ent(Mention, 0, 5, "1234@lid")}},
		{name: "two mentions", in: "@1 and @2.", mentions: []string{"1@lid", "2@lid"}, text: "@1 and @2.",
			ents: []Entity{ent(Mention, 0, 2, "1@lid"), ent(Mention, 7, 2, "2@lid")}},
		{name: "after punctuation", in: "(@1)", mentions: []string{"1@lid"}, text: "(@1)", ents: []Entity{ent(Mention, 1, 2, "1@lid")}},
	})
}

func TestTrimURL(t *testing.T) {
	for in, want := range map[string]string{"": "", ".,!": "", "a)": "a", "(a)": "(a)", "a]": "a", "[a]": "[a]", "a_*~`": "a"} {
		if got := trimURL(in); got != want {
			t.Errorf("trimURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTrimURLManyBrackets(t *testing.T) {
	in := "https://x.io/" + strings.Repeat(")", 65000)
	if got := trimURL(in); got != "https://x.io/" {
		t.Fatalf("trimURL kept %d bytes", len(got))
	}
	_, ents := Parse(in, nil)
	if want := []Entity{ent(URL, 0, 13, "https://x.io/")}; !reflect.DeepEqual(ents, want) {
		t.Fatalf("ents = %+v, want %+v", ents, want)
	}
	start := time.Now()
	trimURL(in)
	if d := time.Since(start); d > 50*time.Millisecond {
		t.Fatalf("trimURL on 65k brackets took %v", d)
	}
	// Linear: 4x the input must cost far less than the 16x a quadratic
	// trim would. Best of several runs to suppress scheduler noise.
	best := func(n int) time.Duration {
		s := "https://x.io/" + strings.Repeat(")", n)
		min := time.Duration(1<<63 - 1)
		for r := 0; r < 15; r++ {
			start := time.Now()
			for k := 0; k < 20; k++ {
				trimURL(s)
			}
			if d := time.Since(start); d < min {
				min = d
			}
		}
		return min
	}
	small, large := best(16000), best(64000)
	if large > 10*small {
		t.Fatalf("trimURL not linear: 16k=%v 64k=%v (ratio %.1f)", small, large, float64(large)/float64(small))
	}
}

func TestParseInvalidUTF8(t *testing.T) {
	text, ents := Parse("\xff*a*", nil)
	if text != "�a" {
		t.Fatalf("text = %q", text)
	}
	want := []Entity{ent(Bold, 3, 1)}
	if !reflect.DeepEqual(ents, want) {
		t.Fatalf("ents = %+v, want %+v", ents, want)
	}
}

func TestParseOffsetsOnRuneBoundaries(t *testing.T) {
	inputs := []string{
		"*😀* _ünïcödé_ ~日本語~ `код`",
		"> «*цитата*»\n- ünï *bold*\n1. 😀😀 _x_",
		"```\n日本語\n``` https://例え.jp/パス 😀",
		"@1234 😀 *@1234*",
		"👩‍👩‍👧 *👩‍👩‍👧* _🇹🇷_",
	}
	for _, in := range inputs {
		text, ents := Parse(in, []string{"1234@lid"})
		if len(ents) == 0 {
			t.Errorf("Parse(%q): expected entities", in)
		}
		checkInvariants(t, in, text, ents)
	}
}

func TestParseLongInput(t *testing.T) {
	in := strings.Repeat("*a _b ", 20000) + strings.Repeat("x* ", 10)
	text, ents := Parse(in, nil)
	checkInvariants(t, in, text, ents)
}

// checkInvariants verifies the properties every Parse result must have.
func checkInvariants(t *testing.T, in, text string, ents []Entity) {
	t.Helper()
	if !utf8.ValidString(text) {
		t.Fatalf("Parse(%q) text is not valid UTF-8", in)
	}
	for i, e := range ents {
		if e.Type < Bold || e.Type > Mention {
			t.Fatalf("Parse(%q) entity %d bad type %+v", in, i, e)
		}
		if e.Offset < 0 || e.Length <= 0 || e.Offset+e.Length > len(text) {
			t.Fatalf("Parse(%q) entity %d out of bounds %+v (len %d)", in, i, e, len(text))
		}
		if !utf8.RuneStart(text[e.Offset]) || (e.Offset+e.Length < len(text) && !utf8.RuneStart(text[e.Offset+e.Length])) {
			t.Fatalf("Parse(%q) entity %d not on rune boundary %+v", in, i, e)
		}
		if i > 0 {
			p := ents[i-1]
			if p.Offset > e.Offset || (p.Offset == e.Offset && p.Length < e.Length) {
				t.Fatalf("Parse(%q) entities not sorted: %+v before %+v", in, p, e)
			}
		}
		for _, o := range ents[:i] {
			oEnd, eEnd := o.Offset+o.Length, e.Offset+e.Length
			if e.Offset < oEnd && eEnd > oEnd {
				t.Fatalf("Parse(%q) entities cross: %+v and %+v", in, o, e)
			}
		}
	}
	if utf8.ValidString(in) {
		if got := Format(text, ents); got != in {
			t.Fatalf("Format(Parse(%q)) = %q", in, got)
		}
	}
}
