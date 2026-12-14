package emoji

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxQueryRunes is the longest query Search accepts; longer queries match nothing.
const MaxQueryRunes = 64

// foldMap maps the non-ASCII letters and punctuation found in CLDR English
// names to ASCII so "pinata", "cote d'ivoire" and "o'clock" match.
var foldMap = map[rune]string{
	'à': "a", 'á': "a", 'â': "a", 'ã': "a", 'ä': "a", 'å': "a", 'ā': "a", 'ă': "a", 'ą': "a", 'ǎ': "a",
	'æ': "ae", 'ç': "c", 'ć': "c", 'č': "c",
	'è': "e", 'é': "e", 'ê': "e", 'ë': "e", 'ē': "e", 'ė': "e", 'ę': "e", 'ě': "e",
	'ì': "i", 'í': "i", 'î': "i", 'ï': "i", 'ī': "i", 'ǐ': "i", 'ı': "i",
	'ñ': "n", 'ń': "n", 'ň': "n",
	'ò': "o", 'ó': "o", 'ô': "o", 'õ': "o", 'ö': "o", 'ø': "o", 'ō': "o", 'ǒ': "o", 'œ': "oe",
	'ß': "ss", 'ś': "s", 'š': "s", 'ş': "s", 'ţ': "t", 'ť': "t",
	'ù': "u", 'ú': "u", 'û': "u", 'ü': "u", 'ū': "u", 'ů': "u", 'ǔ': "u",
	'ý': "y", 'ÿ': "y", 'ź': "z", 'ż': "z", 'ž': "z",
	'’': "'", '‘': "'", '“': `"`, '”': `"`, '−': "-", '–': "-", '—': "-",
}

// fold lower-cases s, maps accented Latin letters and typographic
// punctuation to ASCII and replaces invalid UTF-8 with U+FFFD.
func fold(s string) string {
	ascii := true
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf || ('A' <= s[i] && s[i] <= 'Z') {
			ascii = false
			break
		}
	}
	if ascii {
		return s
	}
	var sb strings.Builder
	sb.Grow(len(s))
	for _, r := range strings.ToLower(s) {
		if m, ok := foldMap[r]; ok {
			sb.WriteString(m)
			continue
		}
		sb.WriteRune(r)
	}
	return sb.String()
}

// normalizeQuery trims, collapses whitespace, drops control characters and
// folds q; ok is false for empty, over-long or invalid UTF-8 queries.
func normalizeQuery(q string) (string, bool) {
	if len(q) > MaxQueryRunes*utf8.UTFMax*2 || !utf8.ValidString(q) {
		return "", false
	}
	if utf8.RuneCountInString(q) > MaxQueryRunes {
		return "", false
	}
	words := strings.FieldsFunc(q, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
	if len(words) == 0 {
		return "", false
	}
	return fold(strings.Join(words, " ")), true
}

func isWordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// matchRank is 0 when q starts a word in text, 1 when it only occurs inside
// a word, -1 when it does not occur.
func matchRank(text, q string) int {
	rank := -1
	for off := 0; ; {
		i := strings.Index(text[off:], q)
		if i < 0 {
			return rank
		}
		i += off
		if i == 0 {
			return 0
		}
		if r, _ := utf8.DecodeLastRuneInString(text[:i]); !isWordRune(r) {
			return 0
		}
		rank = 1
		off = i + 1
	}
}

// Search returns emojis whose name or keywords match query, case- and
// accent-insensitively: word-prefix matches first, then substring matches,
// each in picker order. An empty, whitespace-only, invalid UTF-8 or longer
// than MaxQueryRunes query returns nil; limit ≤ 0 means no limit.
func Search(query string, limit int) []Emoji {
	q, ok := normalizeQuery(query)
	if !ok {
		return nil
	}
	d := get()
	var prefix, inner []int
	for i, text := range d.text {
		switch matchRank(text, q) {
		case 0:
			prefix = append(prefix, i)
		case 1:
			inner = append(inner, i)
		}
	}
	n := len(prefix) + len(inner)
	if limit > 0 && n > limit {
		n = limit
	}
	if n == 0 {
		return nil
	}
	out := make([]Emoji, 0, n)
	for _, idx := range [2][]int{prefix, inner} {
		for _, i := range idx {
			if len(out) == n {
				return out
			}
			out = append(out, d.all[i])
		}
	}
	return out
}
