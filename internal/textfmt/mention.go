package textfmt

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const groupServer = "@g.us"

// MentionToken returns the end of the mention token whose "@" is s[at], and
// whether it names a group. The end is 0 when no token starts there.
//
// A person is "@<digits>" that stands alone: no letter or digit before the
// "@" or after the digits. A group is "@<group ID>@g.us", where the ID of an
// old group is "<number>-<time>". Its own ending marks it clearly, so it may
// touch letters of scripts written without spaces; only ASCII letters and
// digits ("a@123@g.us", "@123@g.usx") make it ordinary text.
func MentionToken(s string, at int) (end int, group bool) {
	if at < 0 || at >= len(s) || s[at] != '@' {
		return 0, false
	}
	digits := digitsEnd(s, at+1)
	if digits == at+1 {
		return 0, false
	}
	id := digits
	if id < len(s) && s[id] == '-' {
		if e := digitsEnd(s, id+1); e > id+1 {
			id = e
		}
	}
	if strings.HasPrefix(s[id:], groupServer) {
		end = id + len(groupServer)
		if at > 0 && asciiWord(s[at-1]) || end < len(s) && asciiWord(s[end]) {
			return 0, false
		}
		return end, true
	}
	if next, _ := utf8.DecodeRuneInString(s[digits:]); wordRune(next) || afterWord(s, at) {
		return 0, false
	}
	return digits, false
}

// MentionedPeople returns the digits of the people that markup mentions, each
// once and in order. A group token names no person, whatever its digits.
func MentionedPeople(markup string) []string {
	var out []string
	seen := map[string]bool{}
	for i := 0; i < len(markup); i++ {
		if markup[i] != '@' {
			continue
		}
		end, group := MentionToken(markup, i)
		if end == 0 {
			continue
		}
		if digits := markup[i+1 : end]; !group && !seen[digits] {
			seen[digits] = true
			out = append(out, digits)
		}
		i = end - 1
	}
	return out
}

func digitsEnd(s string, i int) int {
	for i < len(s) && isDigit(s[i]) {
		i++
	}
	return i
}

func asciiWord(c byte) bool {
	return isDigit(c) || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
}

func wordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// afterWord reports whether s[i] follows a letter or digit.
func afterWord(s string, i int) bool {
	prev, _ := utf8.DecodeLastRuneInString(s[:i])
	return wordRune(prev)
}
