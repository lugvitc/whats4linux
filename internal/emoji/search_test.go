package emoji

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func chars(es []Emoji) []string {
	out := make([]string, len(es))
	for i, e := range es {
		out[i] = e.Char
	}
	return out
}

func TestSearch(t *testing.T) {
	if r := Search("thumbs", 0); len(r) < 2 || r[0].Char != "👍" || r[1].Char != "👎" {
		t.Fatalf("thumbs = %v", chars(r))
	}
	if r := Search("  Thumbs \t  UP ", 0); len(r) == 0 || r[0].Char != "👍" {
		t.Fatalf("multi-word = %v", chars(r))
	}
	heart := Search("HEART", 0)
	if len(heart) < 20 || !slices.Contains(chars(heart), "❤️") {
		t.Fatalf("HEART = %d results", len(heart))
	}
	if !slices.Equal(chars(heart), chars(Search("heart", 0))) {
		t.Fatal("case folding differs")
	}

	// Word-prefix matches come before substring matches.
	for _, q := range []string{"smil", "art", "ear"} {
		res := Search(q, 0)
		if len(res) == 0 {
			t.Fatalf("%q: no results", q)
		}
		inner := false
		for _, e := range res {
			rank := matchRank(get().text[get().byKey[baseKey(e.Char)]], q)
			switch {
			case rank < 0:
				t.Fatalf("%q: %q does not match", q, e.Char)
			case rank == 1:
				inner = true
			case inner:
				t.Fatalf("%q: prefix match %q after substring match", q, e.Char)
			}
		}
		if q != "smil" && !inner {
			t.Errorf("%q: expected some substring matches", q)
		}
	}
	art := Search("art", 0)
	if art[0].Char == "❤️" || !slices.Contains(chars(art), "❤️") {
		t.Errorf("art: heart (substring) must come after prefix matches: %v", chars(art)[:5])
	}

	// Keywords are searched; accents and typographic quotes are folded.
	for q, want := range map[string]string{
		"+1":            "👍",
		"pinata":        "🪅",
		"PIÑATA":        "🪅",
		"cote d'ivoire": "🇨🇮",
		"côte d’ivoire": "🇨🇮",
		"o'clock":       "🕛",
		"turkiye":       "🇹🇷",
		"grin":          "😀",
	} {
		if r := Search(q, 0); !slices.Contains(chars(r), want) {
			t.Errorf("Search(%q) lacks %q: %v", q, want, chars(r))
		}
	}

	// Stable and limited.
	if !slices.Equal(chars(Search("face", 0)), chars(Search("face", 0))) {
		t.Fatal("unstable")
	}
	full := Search("face", 0)
	if r := Search("face", 3); len(r) != 3 || !slices.Equal(chars(r), chars(full[:3])) {
		t.Fatalf("limit 3 = %v", chars(r))
	}
	if r := Search("face", -1); len(r) != len(full) {
		t.Fatal("negative limit must mean no limit")
	}
	if r := Search("face", len(full)+10); len(r) != len(full) {
		t.Fatal("limit above count")
	}
	// The limit also cuts into the substring tier.
	prefixN := 0
	for _, e := range Search("ear", 0) {
		if matchRank(get().text[get().byKey[baseKey(e.Char)]], "ear") == 0 {
			prefixN++
		}
	}
	if r := Search("ear", prefixN+1); len(r) != prefixN+1 {
		t.Fatalf("limit into substring tier: %d", len(r))
	}
}

func TestSearchRejects(t *testing.T) {
	for name, q := range map[string]string{
		"empty":      "",
		"spaces":     " \t\n ",
		"control":    "\x00\x01",
		"65 runes":   strings.Repeat("a", 65),
		"65 emoji":   strings.Repeat("😀", 65),
		"1 MiB":      strings.Repeat("a", 1<<20),
		"invalid":    "hea\xffrt",
		"no match":   "zzqqxxj",
		"separator":  "face\x00eye",
		"64 no hits": strings.Repeat("q", 64),
	} {
		if r := Search(q, 0); r != nil {
			t.Errorf("%s: got %d results", name, len(r))
		}
	}
	// 64 runes is still accepted.
	if q, ok := normalizeQuery(strings.Repeat("é", 64)); !ok || q != strings.Repeat("e", 64) {
		t.Errorf("64 runes rejected: %q %v", q, ok)
	}
}

func TestFold(t *testing.T) {
	for in, want := range map[string]string{
		"":             "",
		"abc":          "abc",
		"ABC":          "abc",
		"Ñandú":        "nandu",
		"Œuvre Straße": "oeuvre strasse",
		"d’ivoire “x”": `d'ivoire "x"`,
		"日本":           "日本",
		"\xff":         "�",
		"a\x00b":       "a\x00b",
	} {
		if got := fold(in); got != want {
			t.Errorf("fold(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMatchRank(t *testing.T) {
	cases := []struct {
		text, q string
		want    int
	}{
		{"heart", "heart", 0},
		{"red heart", "heart", 0},
		{"sweetheart", "heart", 1},
		{"sweetheart\x00heart", "heart", 0},
		{"x\x00heartbeat", "heart", 0},
		{"face", "heart", -1},
		{"ééheart", "heart", 1},
		{"e-heart", "heart", 0},
		{"", "a", -1},
	}
	for _, c := range cases {
		if got := matchRank(c.text, c.q); got != c.want {
			t.Errorf("matchRank(%q, %q) = %d, want %d", c.text, c.q, got, c.want)
		}
	}
}

func TestSearchFast(t *testing.T) {
	get()
	start := time.Now()
	const n = 20
	for range n {
		Search("a", 0)
	}
	if per := time.Since(start) / n; per > 50*time.Millisecond {
		t.Errorf("Search(\"a\") took %v per call", per) // generous bound for -race; see BenchmarkSearch
	}
}

func BenchmarkSearch(b *testing.B) {
	get()
	b.ReportAllocs()
	for b.Loop() {
		Search("a", 0)
	}
}

func BenchmarkSearchWord(b *testing.B) {
	get()
	for b.Loop() {
		Search("heart", 0)
	}
}
