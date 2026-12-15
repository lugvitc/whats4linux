package textfmt

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/publicsuffix"
)

// Explicit web URLs and bare domains with optional port, path, query or fragment.
const urlChar = `[^\s\pZ\pC<>"]`

var urlRE = regexp.MustCompile(`(?i)(?:https?://|www\.)` + urlChar + `+|(?:[\pL\pN][\pL\pN-]*\.)+[a-z]{2,}(?::[0-9]{1,5})?(?:[/?#]` + urlChar + `*)?`)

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
	for _, e := range URLs(seg) {
		into[base+e.Offset] = urlMatch{end: base + e.Offset + e.Length, data: e.Data}
	}
}

// URLs finds web links in plain text without interpreting markup a second
// time. Older stored messages may have only some of their URL entities.
func URLs(seg string) []Entity {
	if !strings.ContainsAny(seg, ".:") {
		return nil
	}
	var links []Entity
	for _, loc := range urlRE.FindAllStringIndex(seg, -1) {
		start := loc[0]
		if start > 0 {
			// Avoid fragments of email addresses, paths and non-web schemes.
			prev, _ := utf8.DecodeLastRuneInString(seg[:start])
			if unicode.IsLetter(prev) || unicode.IsDigit(prev) || strings.ContainsRune("@/\\.", prev) {
				continue
			}
		}
		u := trimURL(seg[start:loc[1]])
		if end := start + len(u); end < len(seg) {
			next, _ := utf8.DecodeRuneInString(seg[end:])
			if unicode.IsLetter(next) || unicode.IsDigit(next) || next == '@' || next == '-' {
				continue
			}
		}
		data, ok := normalizeURL(u)
		if !ok {
			continue
		}
		links = append(links, Entity{Type: URL, Offset: start, Length: len(u), Data: data})
	}
	return links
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

// normalizeURL keeps explicit schemes and the existing www. behavior.
// Bare domains default to HTTPS.
func normalizeURL(u string) (string, bool) {
	if len(u) >= 4 && strings.EqualFold(u[:4], "www.") {
		host := hostOf(u[4:])
		if host == "" || host[0] == '.' || !strings.Contains(host, ".") {
			return "", false
		}
		return "http://" + u, true
	}
	scheme, rest, explicit := strings.Cut(u, "://")
	if explicit && (strings.EqualFold(scheme, "http") || strings.EqualFold(scheme, "https")) {
		if hostOf(rest) == "" {
			return "", false
		}
		return strings.ToLower(scheme) + "://" + rest, true
	}
	host, _, _ := strings.Cut(hostOf(u), ":")
	dot := strings.LastIndexByte(host, '.')
	if dot <= 0 || len(host) > 253 || strings.Contains(host, "-.") {
		return "", false
	}
	// Requiring a recognized TLD avoids linking versions and most file names.
	if _, icann := publicsuffix.PublicSuffix(strings.ToLower(host[dot+1:])); !icann {
		return "", false
	}
	return "https://" + u, true
}

// hostOf returns the authority part of a scheme-less URL.
func hostOf(s string) string {
	if i := strings.IndexAny(s, "/?#"); i >= 0 {
		return s[:i]
	}
	return s
}
