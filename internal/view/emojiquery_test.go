package view

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestEmojiQuery(t *testing.T) {
	long := strings.Repeat("a", MaxEmojiQuery)
	for before, want := range map[string]string{ // "" = no token
		"hi :hea":        "hea",
		":heart_eyes":    "heart_eyes",
		":heart_eyes:":   "", // a closed token is not a query
		"a :+1":          "+1",
		"a :-1":          "-1",
		"(:smile":        "smile", // after an opening bracket
		"\n:wave":        "wave",
		"😄:joy":          "joy", // after another emoji
		"❤️:joy":         "joy",
		"👍🏽:joy":         "joy",
		"שלום :hea":      "hea",
		"שלום:hea":       "",
		":קלב":           "קלב",
		"a :b":           "b",
		"a :b c":         "",
		"12:30":          "", // a time, a ratio
		"3:45":           "",
		"https://x":      "",
		"https:x":        "",
		"note:this":      "",
		"note: this":     "",
		`{"a":true`:      "", // JSON
		"std::vec":       "",
		"::1":            "",
		"fe80::1":        "",
		"2001:db8":       "",
		":":              "",
		"hi :":           "",
		"::":             "",
		"(":              "",
		"":               "",
		":a\xffb":        "",
		":" + long:       long,
		"b :" + long:     long,
		":" + long + "a": "",
	} {
		q, ok := EmojiQuery(before)
		if q != want || ok != (want != "") {
			t.Errorf("EmojiQuery(%q) = %q, %v; want %q", before, q, ok, want)
		}
	}
}

// The last EmojiQueryContext characters decide like the whole text.
func TestEmojiQueryContext(t *testing.T) {
	long := strings.Repeat("é", MaxEmojiQuery)
	for _, before := range []string{"x:" + long, " :" + long, "::" + long, "x :" + long + "é", strings.Repeat("ab ", 50) + ":hea"} {
		rs := []rune(before)
		q, ok := EmojiQuery(before)
		cq, cok := EmojiQuery(string(rs[max(0, len(rs)-EmojiQueryContext):]))
		if q != cq || ok != cok {
			t.Errorf("%q: %q, %v from the whole text, %q, %v from its end", before, q, ok, cq, cok)
		}
	}
}

func FuzzEmojiQuery(f *testing.F) {
	for _, s := range []string{"", ":", "hi :hea", "a::b", ":\xff", "❤️:joy"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, before string) {
		q, ok := EmojiQuery(before)
		if !ok {
			if q != "" {
				t.Fatalf("query %q without a token", q)
			}
			return
		}
		if n := utf8.RuneCountInString(q); n < 1 || n > MaxEmojiQuery || !strings.HasSuffix(before, ":"+q) {
			t.Fatalf("EmojiQuery(%q) = %q", before, q)
		}
	})
}
