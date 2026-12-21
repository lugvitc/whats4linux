package view

import (
	"strings"
	"unicode"
)

// MaxEmojiQuery is the longest ":query" token considered (a CLDR name is
// shorter; this bounds the scan on every keystroke).
const MaxEmojiQuery = 32

// IsEmojiQueryRune reports whether r may appear in a ":query" shortcode:
// letters, digits, '_' and '-' (plus '+', as in ":+1:").
func IsEmojiQueryRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == '+'
}

// emojiColonBoundary reports whether r before a ':' lets it start a token
// (start of text counts too).
func emojiColonBoundary(r rune) bool {
	return unicode.IsSpace(r) || strings.ContainsRune("([{<\"'", r)
}

// EmojiQuery returns the query of the ":query" token ending at cursor (rune
// offset) and the rune offset of its ':', when the colon starts a token and
// the query is 1..MaxEmojiQuery shortcode runes. Times ("12:30") and URLs
// ("https://x") do not trigger: their colon follows a word rune or '/'.
func EmojiQuery(text string, cursor int) (query string, start int, ok bool) {
	rs := []rune(text)
	cursor = min(max(cursor, 0), len(rs))
	i := cursor - 1
	for i >= 0 && cursor-i-1 <= MaxEmojiQuery && IsEmojiQueryRune(rs[i]) {
		i--
	}
	n := cursor - i - 1
	if i < 0 || rs[i] != ':' || n < 1 || n > MaxEmojiQuery {
		return "", 0, false
	}
	if i > 0 && !emojiColonBoundary(rs[i-1]) {
		return "", 0, false
	}
	return string(rs[i+1 : cursor]), i, true
}
