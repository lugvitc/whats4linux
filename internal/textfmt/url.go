package textfmt

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// urlRE finds URL candidates: an http(s) scheme or a "www." host followed by
// anything up to whitespace (ASCII or Unicode) or a character that cannot
// appear unescaped in a URL in running text.
var urlRE = regexp.MustCompile(`(?i)(?:https?://|www\.)[^\s\pZ\pC<>"]+`)

// urlTrailing are characters that end a sentence or close markup rather than
// belong to a URL when they appear at its end (WhatsApp, like most linkifiers,
// does not include them).
const urlTrailing = ".,!?;:'*_~`"

type urlMatch struct {
	end  int    // exclusive end in the markup
	data string // normalized URL (with scheme)
}

// findURLs returns the URLs in seg keyed by their absolute start (seg begins
// at base in the markup).
func findURLs(seg string, base int, into map[int]urlMatch) {
	for _, loc := range urlRE.FindAllStringIndex(seg, -1) {
		start := loc[0]
		if start > 0 {
			// Must not be glued to a preceding word ("xhttps://", "awww.").
			prev, _ := utf8.DecodeLastRuneInString(seg[:start])
			if unicode.IsLetter(prev) || unicode.IsDigit(prev) {
				continue
			}
		}
		u := trimURL(seg[start:loc[1]])
		data, ok := normalizeURL(u)
		if !ok {
			continue
		}
		into[base+start] = urlMatch{end: base + start + len(u), data: data}
	}
}

// trimURL drops trailing punctuation and unbalanced closing brackets, so
// "(see https://x.io/a)." links "https://x.io/a" while
// "https://en.wikipedia.org/wiki/Go_(lang)" keeps its parenthesis.
// Brackets are counted once and the counts updated while trimming (linear).
func trimURL(u string) string {
	openP, closeP := strings.Count(u, "("), strings.Count(u, ")")
	openB, closeB := strings.Count(u, "["), strings.Count(u, "]")
	for len(u) > 0 {
		switch c := u[len(u)-1]; {
		case strings.IndexByte(urlTrailing, c) >= 0:
		case c == ')' && openP < closeP:
			closeP--
		case c == ']' && openB < closeB:
			closeB--
		default:
			return u
		}
		u = u[:len(u)-1]
	}
	return u
}

// normalizeURL validates a trimmed candidate and returns it with a lower-case
// scheme. Scheme-less "www." hosts get "http://" (what WhatsApp opens them
// with); the rest of the URL is kept as written.
func normalizeURL(u string) (string, bool) {
	if len(u) >= 4 && strings.EqualFold(u[:4], "www.") {
		host := hostOf(u[4:])
		if host == "" || host[0] == '.' || !strings.Contains(host, ".") {
			return "", false
		}
		return "http://" + u, true
	}
	// Trimming can eat into the prefix ("www.!" -> "www"): no scheme, no URL.
	i := strings.Index(u, "://")
	if i < 0 || hostOf(u[i+3:]) == "" {
		return "", false
	}
	return strings.ToLower(u[:i]) + u[i:], true // scheme is case-insensitive
}

// hostOf returns the authority part of a scheme-less URL.
func hostOf(s string) string {
	if i := strings.IndexAny(s, "/?#"); i >= 0 {
		return s[:i]
	}
	return s
}
