// Package logredact keeps WhatsApp IDs, which contain phone numbers, out of
// the log. It works on finished lines, so it also covers error texts and what
// libraries log.
package logredact

import (
	"io"
	"regexp"
	"strings"
)

// jid is "user@server" with whatsmeow's servers (types.JID); the user part may
// carry an agent and a device (".2:17"), and "@" may be escaped as in a URL.
// The status feed (status@broadcast) is nobody's ID and stays.
var jid = regexp.MustCompile(`(?i)\+?[0-9a-z_-]+(?:\.\d{1,3})?(?::\d{1,5})?(?:@|%40)` +
	`(s\.whatsapp\.net|c\.us|g\.us|lid|newsletter|broadcast|hosted\.lid|hosted|bot|msgr|interop)\b`)

const statusFeed = "status@broadcast"

// word is a candidate for a bare number: digits inside a longer word, such as
// a message ID, are none.
var word = regexp.MustCompile(`\+?[0-9A-Za-z]+`)

// minNumber is the length from which digits are taken for a phone number or
// the user part of an ID.
const minNumber = 10

// Text returns s with every WhatsApp ID replaced by its kind, such as
// "[contact]", and every bare long number by "[number]".
func Text(s string) string {
	s = jid.ReplaceAllStringFunc(s, func(id string) string {
		if strings.EqualFold(id, statusFeed) {
			return id
		}
		switch server := strings.ToLower(jid.FindStringSubmatch(id)[1]); server {
		case "g.us":
			return "[group]"
		case "newsletter":
			return "[channel]"
		case "broadcast":
			return "[broadcast]"
		default:
			return "[contact]"
		}
	})
	return word.ReplaceAllStringFunc(s, func(w string) string {
		digits := strings.TrimPrefix(w, "+")
		if len(digits) < minNumber || strings.Trim(digits, "0123456789") != "" {
			return w
		}
		return "[number]"
	})
}

type writer struct{ w io.Writer }

// NewWriter returns a writer that passes Text of what is written on to w. Each
// Write must hold whole lines, as those of package log do.
func NewWriter(w io.Writer) io.Writer { return writer{w} }

func (r writer) Write(p []byte) (int, error) {
	if _, err := io.WriteString(r.w, Text(string(p))); err != nil {
		return 0, err
	}
	return len(p), nil
}
