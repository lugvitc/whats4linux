package emoji

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// shortcodes are the chat shortcodes people type from habit (Slack, GitHub)
// that the CLDR names and keywords lack or rank low; Suggest finds the
// others ("tada", "ok_hand", "heart_eyes") in the data itself.
var shortcodes = [...]struct{ code, char string }{
	{"+1", "👍"}, {"-1", "👎"}, {"100", "💯"},
	{"cry", "😢"}, {"fire", "🔥"}, {"heart", "❤️"}, {"kiss", "💋"}, {"kissing_heart", "😘"},
	{"laughing", "😆"}, {"lol", "😂"}, {"ok", "👌"}, {"pray", "🙏"}, {"raised_hands", "🙌"},
	{"smile", "😄"}, {"stuck_out_tongue", "😛"}, {"thumbsup", "👍"}, {"thumbsdown", "👎"},
	{"white_check_mark", "✅"},
}

// Suggest returns the emojis to offer for a ":query" shortcode being typed,
// best first: shortcodes (whole, then begun), whole names, names and
// keywords that begin with or equal the query, then those with every query
// word at the start of a word; "_" and "-" separate words, as in
// "heart_eyes". Unlike Search it never matches inside a word, and it offers
// nothing for text that is more likely a smiley or a number than a
// shortcode: one character (":D", ":3"), a leading sign (":-P") or no letter
// at all (":30"), apart from whole shortcodes ("+1", "100"). limit ≤ 0 means
// no limit.
func Suggest(query string, limit int) []Emoji {
	q, ok := normalizeQuery(query)
	if !ok {
		return nil
	}
	word := utf8.RuneCountInString(q) > 1 && isWordRune(firstRune(q)) && strings.ContainsFunc(q, unicode.IsLetter)

	d := get()
	var tiers [5][]int // of indexes into d.all
	for _, s := range shortcodes {
		if s.code == q {
			tiers[0] = append(tiers[0], d.byKey[baseKey(s.char)])
		} else if word && strings.HasPrefix(s.code, q) {
			tiers[1] = append(tiers[1], d.byKey[baseKey(s.char)])
		}
	}
	if word {
		words := strings.FieldsFunc(q, func(r rune) bool { return r == '_' || r == '-' || r == ' ' })
		name := strings.Join(words, " ")
		for i, text := range d.text {
			if t := suggestTier(text, name, words); t >= 0 {
				tiers[2+t] = append(tiers[2+t], i)
			}
		}
	}

	var out []Emoji
	seen := map[int]bool{}
	for _, tier := range tiers {
		for _, i := range tier {
			if limit > 0 && len(out) == limit {
				return out
			}
			if !seen[i] {
				seen[i] = true
				out = append(out, d.all[i])
			}
		}
	}
	return out
}

func firstRune(s string) rune {
	r, _ := utf8.DecodeRuneInString(s)
	return r
}

// suggestTier ranks text (dataset.text: the name, then the keywords) for the
// query words, name being the words joined by spaces: 0 the whole name, 1 the
// start of the name or a whole keyword, 2 every word starts a word, -1 no
// match.
func suggestTier(text, name string, words []string) int {
	for _, w := range words {
		if matchRank(text, w) != 0 {
			return -1
		}
	}
	first, keywords, _ := strings.Cut(text, "\x00")
	switch {
	case first == name:
		return 0
	case strings.HasPrefix(first, name):
		return 1
	}
	for keywords != "" {
		var k string
		if k, keywords, _ = strings.Cut(keywords, "\x00"); k == name {
			return 1
		}
	}
	return 2
}
