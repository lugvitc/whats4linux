package emoji

import (
	"slices"
	"strings"
	"testing"
)

func TestSuggestShortcodes(t *testing.T) {
	// The first suggestion for a shortcode as chat apps spell it.
	for q, want := range map[string]string{
		"+1": "👍", "-1": "👎", "100": "💯", "thumbsup": "👍", "thumbs_up": "👍", "thumbs-up": "👍", "Thumbsup": "👍",
		"thu": "👍", "hea": "❤️", "heart": "❤️", "heart_eyes": "😍", "broken_heart": "💔", "kissing_heart": "😘",
		"smi": "😄", "smile": "😄", "sweat_smile": "😅", "joy": "😂", "rofl": "🤣", "sob": "😭", "cry": "😢",
		"fire": "🔥", "fir": "🔥", "tada": "🎉", "pray": "🙏", "clap": "👏", "ok": "👌", "ok_hand": "👌", "wave": "👋",
		"raised_hands": "🙌", "muscle": "💪", "eyes": "👀", "rocket": "🚀", "sun": "☀️", "star": "⭐", "cat": "🐈",
		"white_check_mark": "✅", "stuck_out_tongue": "😛", "pinata": "🪅", "piñata": "🪅", "zzz": "💤",
	} {
		got := Suggest(q, 8)
		if len(got) == 0 || got[0].Char != want {
			t.Errorf("Suggest(%q) = %v, want %s first", q, chars(got), want)
		}
	}
}

// Every shortcode names an emoji of the data and is offered first.
func TestShortcodeTable(t *testing.T) {
	seen := map[string]bool{}
	for _, s := range shortcodes {
		e, ok := Lookup(s.char)
		if !ok || seen[s.code] || fold(s.code) != s.code {
			t.Errorf("bad shortcode %q (%s)", s.code, s.char)
			continue
		}
		seen[s.code] = true
		if got := Suggest(s.code, 1); len(got) != 1 || got[0].Char != e.Char {
			t.Errorf("Suggest(%q) = %v, want %s", s.code, chars(got), e.Char)
		}
	}
}

func TestSuggestNothing(t *testing.T) {
	for _, q := range []string{
		"", " ", "_", "-", "+", "__", "zzqqxxj", "a\xffb", strings.Repeat("a", MaxQueryRunes+1),
		// Text smileys, without their colon.
		"D", "P", "p", "o", "O", "3", "x", "X", "s", "c", "-D", "-P", "-p", "-o", "-O", "-3", "-x", "-DD", "DD", "PP", "ppp", "oo",
		// Times, ratios and numbers.
		"30", "10", "1", "0", "+2", "-2", "1000",
	} {
		if got := Suggest(q, 8); got != nil {
			t.Errorf("Suggest(%q) = %v, want nothing", q, chars(got))
		}
	}
}

func TestSuggestRanking(t *testing.T) {
	all := Suggest("art", 0)
	if len(all) == 0 || slices.Contains(chars(all), "❤️") {
		t.Errorf("art matched inside a word: %v", chars(all))
	}
	// Each emoji once, although a shortcode, the name and keywords match.
	heart := chars(Suggest("heart", 0))
	slices.Sort(heart)
	if n := len(heart); n != len(slices.Compact(heart)) || n < 20 {
		t.Errorf("heart: %d results, some twice", n)
	}
	full := chars(Suggest("fa", 0))
	if got := chars(Suggest("fa", 5)); !slices.Equal(got, full[:5]) {
		t.Errorf("limit 5 = %v, want %v", got, full[:5])
	}
	if got := chars(Suggest("fa", len(full)+1)); !slices.Equal(got, full) {
		t.Errorf("limit above the count = %d results", len(got))
	}
}

func TestSuggestTier(t *testing.T) {
	const text = "red heart-eyes\x00love\x00in love"
	for q, want := range map[string]int{
		"red heart-eyes": 0, "red": 1, "re": 1, "love": 1, "in love": 1,
		"heart": 2, "eyes red": 2, "lov": 2, "ear": -1, "red ear": -1, "cat": -1,
	} {
		if got := suggestTier(text, q, strings.Fields(q)); got != want {
			t.Errorf("suggestTier(%q) = %d, want %d", q, got, want)
		}
	}
	if got := suggestTier("fire", "fi", []string{"fi"}); got != 1 { // no keywords
		t.Errorf("no keywords: %d", got)
	}
}

func BenchmarkSuggest(b *testing.B) {
	get()
	b.ReportAllocs()
	for b.Loop() {
		Suggest("he", 8)
	}
}
