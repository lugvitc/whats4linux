package view

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxEmojiQuery is the longest ":query" token considered (a CLDR name is
// shorter), so that a lookup never reads far.
const MaxEmojiQuery = 32

// EmojiQueryContext is how many characters before the caret EmojiQuery
// needs: the query, its ':' and the character before that.
const EmojiQueryContext = MaxEmojiQuery + 2

// IsEmojiQueryRune reports whether r may appear in a ":query" shortcode:
// letters, digits, '_' and '-' (plus '+', as in ":+1:").
func IsEmojiQueryRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == '+'
}

// emojiColonBoundary reports whether r before a ':' lets it start a token
// (start of text counts too): a space, an opening bracket or another emoji.
// Not a quote: in {"a":true} it is the closing one.
func emojiColonBoundary(r rune) bool {
	return unicode.IsSpace(r) || strings.ContainsRune("([{<", r) || unicode.Is(unicode.So, r) ||
		r == '\uFE0F' || (r >= 0x1F3FB && r <= 0x1F3FF) // emoji presentation, skin tones
}

// EmojiQuery returns the query of the ":query" token that ends before (the
// text up to the caret; the last EmojiQueryContext characters are enough),
// when the colon starts a token and the query is 1..MaxEmojiQuery shortcode
// runes. Times ("12:30"), URLs ("https://x"), "note:this" and "a::b" do not
// trigger: their colon follows a word, a colon or no query rune.
func EmojiQuery(before string) (query string, ok bool) {
	i := len(before)
	for n := 0; ; n++ {
		r, size := utf8.DecodeLastRuneInString(before[:i])
		if r == ':' && n > 0 {
			query = before[i:]
			i -= size
			break
		}
		if size == 0 || n == MaxEmojiQuery || !IsEmojiQueryRune(r) {
			return "", false
		}
		i -= size
	}
	if r, size := utf8.DecodeLastRuneInString(before[:i]); size > 0 && !emojiColonBoundary(r) {
		return "", false
	}
	return query, true
}
