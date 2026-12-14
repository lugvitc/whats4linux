package emoji

import (
	"strings"
	"testing"
)

func mustLookup(t *testing.T, s string) Emoji {
	t.Helper()
	e, ok := Lookup(s)
	if !ok {
		t.Fatalf("Lookup(%q) failed", s)
	}
	return e
}

func TestWithTone(t *testing.T) {
	cases := []struct {
		base string
		tone Tone
		want string
	}{
		{"👍", ToneMedium, "👍🏽"},
		{"👍", ToneLight, "👍🏻"},
		{"👍", ToneDark, "👍🏿"},
		{"👍", ToneNone, "👍"},
		{"👍", Tone(6), "👍"},
		{"👍", Tone(255), "👍"},
		{"❤️", ToneDark, "❤️"},
		{"🇺🇸", ToneMedium, "🇺🇸"},
		// ZWJ sequences use the exact emoji-test variant (tone after each person).
		{"🧑‍🤝‍🧑", ToneMedium, "\U0001F9D1\U0001F3FD‍\U0001F91D‍\U0001F9D1\U0001F3FD"},
		{"👩‍❤️‍💋‍👨", ToneMediumDark, "\U0001F469\U0001F3FE‍❤️‍\U0001F48B‍\U0001F468\U0001F3FE"},
		// 🕵️‍♂️: base has FE0F after the detective, the toned form drops it.
		{"🕵️‍♂️", ToneLight, "\U0001F575\U0001F3FB‍♂️"},
		{"🚶‍➡️", ToneMediumLight, "\U0001F6B6\U0001F3FC‍➡️"},
	}
	for _, c := range cases {
		if got := mustLookup(t, c.base).WithTone(c.tone); got != c.want {
			t.Errorf("%q tone %d = %q (%+q), want %q", c.base, c.tone, got, got, c.want)
		}
	}
}

func TestToneable(t *testing.T) {
	if !mustLookup(t, "👍").Toneable() || mustLookup(t, "❤️").Toneable() || (Emoji{}).Toneable() {
		t.Fatal("Toneable wrong")
	}
	if (Emoji{Char: "x"}).WithTone(ToneDark) != "x" {
		t.Fatal("zero emoji WithTone")
	}
}

func TestTones(t *testing.T) {
	ts := Tones()
	if len(ts) != 6 || ts[0] != ToneNone || ts[5] != ToneDark {
		t.Fatalf("Tones = %v", ts)
	}
	seen := map[string]bool{}
	for _, tn := range ts {
		c := tn.Color()
		if !tn.Valid() || len(c) != 7 || !strings.HasPrefix(c, "#") || seen[c] {
			t.Errorf("tone %d colour %q", tn, c)
		}
		seen[c] = true
	}
	if Tone(6).Valid() || Tone(6).Color() != ToneNone.Color() {
		t.Error("invalid tone handling")
	}
}

func TestBaseKey(t *testing.T) {
	cases := map[string]string{
		"":        "",
		"abc":     "abc",
		"❤️":      "❤",
		"👍🏽":      "👍",
		"🏻":       "",
		"🕵🏻‍♂️":   "🕵‍♂",
		"\xff👍🏻":  "�👍",
		"🧑🏻‍🤝‍🧑🏼": "🧑‍🤝‍🧑",
	}
	for in, want := range cases {
		if got := baseKey(in); got != want {
			t.Errorf("baseKey(%+q) = %+q, want %+q", in, got, want)
		}
	}
}

func TestLookup(t *testing.T) {
	found := map[string]string{
		"👍":       "👍",
		"👍🏽":      "👍",  // toned
		"❤":       "❤️", // unqualified
		"❤️":      "❤️",
		"🕵‍♂":     "🕵️‍♂️", // unqualified ZWJ
		"🕵🏿‍♂️":   "🕵️‍♂️", // toned ZWJ
		"🧑🏻‍🤝‍🧑🏼": "🧑‍🤝‍🧑", // mixed tones
		"🇺🇸":      "🇺🇸",
		"#⃣":      "#️⃣",
		"🏴󠁧󠁢󠁥󠁮󠁧󠁿": "🏴󠁧󠁢󠁥󠁮󠁧󠁿",
		"👨‍👩‍👧‍👦": "👨‍👩‍👧‍👦",
	}
	for in, want := range found {
		e, ok := Lookup(in)
		if !ok || e.Char != want {
			t.Errorf("Lookup(%+q) = %q, %v; want %q", in, e.Char, ok, want)
		}
	}
	missing := []string{"", "a", "#", "🏻", "\xff", "\xf0\x9f", "👍👍", "👍 ",
		strings.Repeat("👍", 16), strings.Repeat("x", 64), strings.Repeat("‍", 30)}
	for _, in := range missing {
		if e, ok := Lookup(in); ok {
			t.Errorf("Lookup(%+q) = %q, want miss", in, e.Char)
		}
	}
}
