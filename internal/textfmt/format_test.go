package textfmt

import (
	"reflect"
	"testing"
)

func TestFormatRoundTrip(t *testing.T) {
	canonical := []string{
		"",
		"plain text",
		"*hi*",
		"_a_ *b*",
		"*_x_*",
		"_*x*_",
		"~*_x_*~",
		"*a _b_ c*",
		"*a*_b_",
		"~s~",
		"`a *b*`",
		"*😀* _ünï_",
		"```\nfunc main() {}\n```",
		"x ```a *b*``` y",
		"> quoted *bold*\n> second",
		"> ```a\nb``` c",
		"- item\n* *star* item\n1. one\n10. ten",
		"see https://x.io/a?b=1. and www.foo.com",
		"*https://x.io*",
		"hi @919876543210 and *@1234*",
		"2*3*4 file_name_v2.txt *unclosed",
		"**bold**",
		"line\r\nbreaks\r\n",
	}
	mentions := []string{"919876543210@s.whatsapp.net", "1234@lid"}
	for _, m := range canonical {
		text, ents := Parse(m, mentions)
		if got := Format(text, ents); got != m {
			t.Errorf("Format(Parse(%q)) = %q (text %q, ents %+v)", m, got, text, ents)
		}
	}
}

func TestFormat(t *testing.T) {
	cases := []struct {
		name string
		text string
		ents []Entity
		want string
	}{
		{name: "no entities", text: "abc", want: "abc"},
		{name: "bold", text: "hi", ents: []Entity{ent(Bold, 0, 2)}, want: "*hi*"},
		{name: "all inline", text: "a b c d", ents: []Entity{ent(Bold, 0, 1), ent(Italic, 2, 1), ent(Strike, 4, 1), ent(Code, 6, 1)},
			want: "*a* _b_ ~c~ `d`"},
		{name: "pre", text: "x\ny", ents: []Entity{ent(Pre, 0, 3)}, want: "```x\ny```"},
		{name: "quote", text: "a\nb", ents: []Entity{ent(Quote, 0, 1), ent(Quote, 2, 1)}, want: "> a\n> b"},
		{name: "unsorted input", text: "ab", ents: []Entity{ent(Italic, 1, 1), ent(Bold, 0, 1)}, want: "*a*_b_"},
		{name: "nested outer first", text: "x", ents: []Entity{ent(Bold, 0, 1), ent(Italic, 0, 1)}, want: "*_x_*"},
		{name: "nested different lengths", text: "abc", ents: []Entity{ent(Italic, 1, 1), ent(Bold, 0, 3)}, want: "*a_b_c*"},
		{name: "markers kept for lists", text: "- a\n1. b", ents: []Entity{ent(BulletItem, 0, 3), ent(NumberedItem, 4, 4)}, want: "- a\n1. b"},
		{name: "url and mention ignored", text: "@1 x.io", ents: []Entity{ent(Mention, 0, 2, "1@lid"), ent(URL, 3, 4, "http://x.io")},
			want: "@1 x.io"},
		{name: "unknown type ignored", text: "ab", ents: []Entity{{Type: 0, Offset: 0, Length: 1}, {Type: 200, Offset: 0, Length: 1}}, want: "ab"},
		{name: "trims whitespace", text: "a b c", ents: []Entity{ent(Bold, 0, 2), ent(Italic, 1, 3)}, want: "*a* _b_ c"},
		{name: "whitespace only dropped", text: " \t ", ents: []Entity{ent(Bold, 0, 3)}, want: " \t "},
		{name: "unicode space trimmed", text: " a ", ents: []Entity{ent(Strike, 0, len(" a "))}, want: " ~a~ "},
		{name: "pre keeps whitespace", text: " a ", ents: []Entity{ent(Pre, 0, 3)}, want: "``` a ```"},
		{name: "negative offset", text: "ab", ents: []Entity{ent(Bold, -1, 2)}, want: "ab"},
		{name: "zero length", text: "ab", ents: []Entity{ent(Bold, 1, 0)}, want: "ab"},
		{name: "negative length", text: "ab", ents: []Entity{ent(Bold, 1, -1)}, want: "ab"},
		{name: "past end", text: "ab", ents: []Entity{ent(Bold, 1, 2)}, want: "ab"},
		{name: "offset past end", text: "ab", ents: []Entity{ent(Bold, 5, 1)}, want: "ab"},
		{name: "length overflow", text: "ab", ents: []Entity{ent(Bold, 1, int(^uint(0)>>1))}, want: "ab"},
		{name: "mid rune start", text: "😀", ents: []Entity{ent(Bold, 1, 3)}, want: "😀"},
		{name: "mid rune end", text: "😀a", ents: []Entity{ent(Bold, 0, 2)}, want: "😀a"},
		{name: "emoji", text: "😀", ents: []Entity{ent(Bold, 0, 4)}, want: "*😀*"},
		{name: "empty text", text: "", ents: []Entity{ent(Bold, 0, 1)}, want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Format(tc.text, tc.ents); got != tc.want {
				t.Errorf("Format(%q, %+v) = %q, want %q", tc.text, tc.ents, got, tc.want)
			}
		})
	}
}

func TestFormatDoesNotMutateInput(t *testing.T) {
	ents := []Entity{ent(Italic, 2, 2), ent(Bold, 0, 2)}
	orig := append([]Entity(nil), ents...)
	Format("a  b", ents)
	if !reflect.DeepEqual(ents, orig) {
		t.Fatalf("Format mutated input: %+v, want %+v", ents, orig)
	}
}

func TestFormatOutputParses(t *testing.T) {
	text := "hello world"
	ents := []Entity{ent(Bold, 0, 5), ent(Italic, 6, 5)}
	m := Format(text, ents)
	gotText, gotEnts := Parse(m, nil)
	if gotText != text || !reflect.DeepEqual(gotEnts, ents) {
		t.Fatalf("Parse(Format) = %q %+v, want %q %+v", gotText, gotEnts, text, ents)
	}
}

// TestFormatComposer checks that entities built by a composer (not by Parse)
// are normalized into markup that Parse reads back as expected.
func TestFormatComposer(t *testing.T) {
	cases := []struct {
		name     string
		text     string
		ents     []Entity
		markup   string
		wantEnts []Entity
	}{
		{name: "bold split at newline", text: "ab\ncd", ents: []Entity{ent(Bold, 0, 5)},
			markup: "*ab*\n*cd*", wantEnts: []Entity{ent(Bold, 0, 2), ent(Bold, 3, 2)}},
		{name: "split skips blank line", text: "a\n\nb", ents: []Entity{ent(Italic, 0, 4)},
			markup: "_a_\n\n_b_", wantEnts: []Entity{ent(Italic, 0, 1), ent(Italic, 3, 1)}},
		{name: "split pieces trimmed", text: "a \n b", ents: []Entity{ent(Strike, 0, 5)},
			markup: "~a~ \n ~b~", wantEnts: []Entity{ent(Strike, 0, 1), ent(Strike, 4, 1)}},
		{name: "code split", text: "x\ny", ents: []Entity{ent(Code, 0, 3)},
			markup: "`x`\n`y`", wantEnts: []Entity{ent(Code, 0, 1), ent(Code, 2, 1)}},
		{name: "trailing newline", text: "a\n", ents: []Entity{ent(Bold, 0, 2)},
			markup: "*a*\n", wantEnts: []Entity{ent(Bold, 0, 1)}},
		{name: "split then nested", text: "a b\nc d", ents: []Entity{ent(Bold, 0, 7), ent(Italic, 2, 3)},
			markup: "*a _b_*\n*_c_ d*", wantEnts: []Entity{ent(Bold, 0, 3), ent(Italic, 2, 1), ent(Bold, 4, 3), ent(Italic, 4, 1)}},
		{name: "crossing dropped", text: "a b c", ents: []Entity{ent(Bold, 0, 3), ent(Italic, 2, 3)},
			markup: "*a b* c", wantEnts: []Entity{ent(Bold, 0, 3)}},
		{name: "crossing dropped regardless of input order", text: "a b c", ents: []Entity{ent(Italic, 2, 3), ent(Bold, 0, 3)},
			markup: "*a b* c", wantEnts: []Entity{ent(Bold, 0, 3)}},
		{name: "crossing after nesting", text: "a b c d", ents: []Entity{ent(Bold, 0, 7), ent(Italic, 2, 3), ent(Strike, 4, 3)},
			markup: "*a _b c_ d*", wantEnts: []Entity{ent(Bold, 0, 7), ent(Italic, 2, 3)}},
		{name: "same style nested dropped", text: "a b c", ents: []Entity{ent(Bold, 0, 5), ent(Bold, 2, 1)},
			markup: "*a b c*", wantEnts: []Entity{ent(Bold, 0, 5)}},
		{name: "nothing inside code", text: "a b", ents: []Entity{ent(Code, 0, 3), ent(Bold, 2, 1)},
			markup: "`a b`", wantEnts: []Entity{ent(Code, 0, 3)}},
		{name: "nothing inside pre", text: "a\nb", ents: []Entity{ent(Pre, 0, 3), ent(Italic, 2, 1)},
			markup: "```a\nb```", wantEnts: []Entity{ent(Pre, 0, 3)}},
		{name: "pre inside inline dropped", text: "a b", ents: []Entity{ent(Bold, 0, 3), ent(Pre, 2, 1)},
			markup: "*a b*", wantEnts: []Entity{ent(Bold, 0, 3)}},
		{name: "inline inside pre-only line", text: "a b", ents: []Entity{ent(Italic, 0, 1), ent(Pre, 2, 1)},
			markup: "_a_ ```b```", wantEnts: []Entity{ent(Italic, 0, 1), ent(Pre, 2, 1)}},
		{name: "quote every line", text: "a\nb\n\nc", ents: []Entity{ent(Quote, 0, 6)},
			markup: "> a\n> b\n\n> c", wantEnts: []Entity{ent(Quote, 0, 1), ent(Quote, 2, 1), ent(Quote, 5, 1)}},
		{name: "quote snaps to line start", text: "xy\nz", ents: []Entity{ent(Quote, 1, 1)},
			markup: "> xy\nz", wantEnts: []Entity{ent(Quote, 0, 2)}},
		{name: "quote ending on newline", text: "a\nb", ents: []Entity{ent(Quote, 0, 2)},
			markup: "> a\nb", wantEnts: []Entity{ent(Quote, 0, 1)}},
		{name: "quote skips blank lines", text: " \na", ents: []Entity{ent(Quote, 0, 3)},
			markup: " \n> a", wantEnts: []Entity{ent(Quote, 2, 1)}},
		{name: "quote with multi-line pre", text: "a\nb", ents: []Entity{ent(Quote, 0, 3), ent(Pre, 0, 3)},
			markup: "> ```a\nb```", wantEnts: []Entity{ent(Quote, 0, 3), ent(Pre, 0, 3)}},
		{name: "quote starting inside pre", text: "a\nb", ents: []Entity{ent(Pre, 0, 3), ent(Quote, 2, 1)},
			markup: "> ```a\nb```", wantEnts: []Entity{ent(Quote, 0, 3), ent(Pre, 0, 3)}},
		{name: "quote after pre", text: "a\nb\nc", ents: []Entity{ent(Pre, 0, 3), ent(Quote, 0, 5)},
			markup: "> ```a\nb```\n> c", wantEnts: []Entity{ent(Quote, 0, 3), ent(Pre, 0, 3), ent(Quote, 4, 1)}},
		{name: "quote before inline", text: "a", ents: []Entity{ent(Bold, 0, 1), ent(Quote, 0, 1)},
			markup: "> *a*", wantEnts: []Entity{ent(Quote, 0, 1), ent(Bold, 0, 1)}},
		{name: "overlapping quotes", text: "a\nb", ents: []Entity{ent(Quote, 0, 3), ent(Quote, 2, 1)},
			markup: "> a\n> b", wantEnts: []Entity{ent(Quote, 0, 1), ent(Quote, 2, 1)}},
		{name: "quoted bullet list", text: "- a\n- b", ents: []Entity{ent(Quote, 0, 7)},
			markup: "> - a\n> - b", wantEnts: []Entity{ent(Quote, 0, 3), ent(Quote, 4, 3)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := Format(tc.text, tc.ents)
			if m != tc.markup {
				t.Fatalf("Format(%q, %+v) = %q, want %q", tc.text, tc.ents, m, tc.markup)
			}
			gotText, gotEnts := Parse(m, nil)
			if gotText != tc.text {
				t.Errorf("Parse(%q) text = %q, want %q", m, gotText, tc.text)
			}
			if !reflect.DeepEqual(gotEnts, tc.wantEnts) {
				t.Errorf("Parse(%q) ents = %+v, want %+v", m, gotEnts, tc.wantEnts)
			}
		})
	}
}
