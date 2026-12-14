package gtkui

import (
	"net"
	"net/url"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/net/idna"
)

// Showing link hosts safely (link preview domain line, link tooltips,
// the gallery's link rows). A host with a format character (bidi
// overrides such as U+202E, zero-width characters: Unicode Cf) or a
// control character is not shown at all; a non-ASCII host is shown as
// punycode, so a mixed-script homograph ("аpple.com" with a Cyrillic а)
// reads "xn--pple-43d.com", not "apple.com".

const maxHostLen = 253

// unsafeDisplayRune: a rune that can disguise text when displayed —
// format characters (bidi controls, zero-width), controls, invalid UTF-8.
func unsafeDisplayRune(r rune) bool {
	return unicode.Is(unicode.Cf, r) || unicode.IsControl(r) || r == unicode.ReplacementChar
}

// hasUnsafeDisplayRune reports whether s contains an unsafeDisplayRune.
func hasUnsafeDisplayRune(s string) bool { return strings.ContainsFunc(s, unsafeDisplayRune) }

// safeLinkHost is host as it may be displayed: lower case, without a
// trailing dot, non-ASCII labels as punycode. "" when it is empty, too
// long, has an empty or over-long label, holds an unsafe rune or a URL delimiter, or
// is not a valid IDN. Characters IDNA maps away (fullwidth letters,
// ignorable fillers) are mapped as a browser would before resolving.
func safeLinkHost(host string) string {
	if host == "" || len(host) > 4*maxHostLen || hasUnsafeDisplayRune(host) {
		return ""
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if strings.ContainsAny(host, "/\\@ ") {
		return ""
	}
	if !isASCII(host) {
		if strings.Contains(host, ":") { // not an IP literal, not a name
			return ""
		}
		a, err := idna.Lookup.ToASCII(host)
		if err != nil {
			return ""
		}
		host = strings.ToLower(a)
	}
	if host == "" || len(host) > maxHostLen || slices.ContainsFunc(strings.Split(host, "."), func(l string) bool { return l == "" || len(l) > 63 }) {
		return "" // too long, or an empty or over-long label (".com", "a..b")
	}
	return host
}

// safeLinkText is rawURL as it may be displayed (a tooltip, a row
// title): the host through safeLinkHost and every other non-ASCII or
// control byte percent-escaped, so the text is plain ASCII. "" when the
// URL does not parse or has no displayable host.
func safeLinkText(rawURL string) string {
	if rawURL == "" || len(rawURL) > maxPreviewURL {
		return ""
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return ""
	}
	host := safeLinkHost(u.Hostname())
	if host == "" {
		return ""
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port := u.Port(); port != "" {
		host = net.JoinHostPort(strings.Trim(host, "[]"), port)
	}
	u.Host = host
	return escapeNonASCII(u.String())
}

// escapeNonASCII percent-escapes the bytes of s outside printable ASCII.
func escapeNonASCII(s string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x21 || c > 0x7e {
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&15])
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}
