package textfmt

import (
	"testing"
	"unicode/utf8"
)

func FuzzParse(f *testing.F) {
	seeds := []string{
		"", "*hi*", "_a_ *b*", "*_x_*", "file_name_v2.txt", "2*3*4", "*unclosed",
		"`a *b*`", "*multi\nline*", "~s~", "*😀*", "```\ncode\n```", "```a``` ```b```",
		"> quote\n- bullet\n* star\n1. one", "see https://x.io/a?b=1.", "www.foo.com",
		"hi @919876543210", "@1234 *@1234*", "**bold**", "``````", "> ```a\nb``` c",
		"(https://en.wikipedia.org/wiki/Go_(lang))", "\xff*a*", "*a _b* c_",
	}
	for _, s := range seeds {
		f.Add(s)
	}
	mentions := []string{"919876543210@s.whatsapp.net", "1234@lid", "1@lid"}
	f.Fuzz(func(t *testing.T, in string) {
		text, ents := Parse(in, mentions)
		checkInvariants(t, in, text, ents)
	})
}

// FuzzFormat feeds arbitrary entities to Format: it must not panic, must keep
// valid UTF-8 valid, and its output must parse without violating invariants.
func FuzzFormat(f *testing.F) {
	f.Add("a b\nc", uint8(1), 0, 5, uint8(6), 1, 3, uint8(5), 2, 3)
	f.Add("😀\n> x", uint8(4), 1, 7, uint8(2), 0, 4, uint8(6), 5, 1)
	f.Fuzz(func(t *testing.T, text string, t1 uint8, o1, l1 int, t2 uint8, o2, l2 int, t3 uint8, o3, l3 int) {
		ents := []Entity{
			{Type: EntityType(t1 % 12), Offset: o1, Length: l1},
			{Type: EntityType(t2 % 12), Offset: o2, Length: l2},
			{Type: EntityType(t3 % 12), Offset: o3, Length: l3},
		}
		m := Format(text, ents)
		if utf8.ValidString(text) && !utf8.ValidString(m) {
			t.Fatalf("Format(%q, %+v) = %q is not valid UTF-8", text, ents, m)
		}
		gotText, gotEnts := Parse(m, nil)
		checkInvariants(t, m, gotText, gotEnts)
	})
}
