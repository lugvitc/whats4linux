package view

import (
	"strings"
	"unicode"
)

// MaxMentionCandidates is the most @mention suggestions shown at once.
const MaxMentionCandidates = 8

// maxMentionQuery bounds the "@query" token (in runes) that still opens the
// suggestions; longer runs are ordinary text.
const maxMentionQuery = 40

// pnServer is the phone-number JID server. Only these members can be
// mentioned: the backend turns "@<digits>" into "<digits>@s.whatsapp.net".
const pnServer = "s.whatsapp.net"

// Member is a group participant that can be @mentioned.
type Member struct {
	JID   string // canonical JID, e.g. "919876543210@s.whatsapp.net"
	Name  string // best known name; "" when the member has none
	Phone string // formatted number; "" falls back to "+<digits>"
	Self  bool   // the logged-in account (never suggested)
}

// User is the member's phone number digits, or "" when the JID is not a
// phone-number JID (a LID, a group) and so cannot be mentioned by number.
func (m Member) User() string { return JIDUser(m.JID) }

// Label is what the suggestion list shows: the name, else the number.
func (m Member) Label() string {
	if n := strings.TrimSpace(m.Name); n != "" {
		return n
	}
	if m.Phone != "" {
		return m.Phone
	}
	if u := m.User(); u != "" {
		return "+" + u
	}
	return m.JID
}

// JIDUser returns the user digits of a phone-number JID, without agent or
// device suffixes ("9198:7@s.whatsapp.net" → "9198"); "" for any other JID.
func JIDUser(jid string) string {
	user, server, ok := strings.Cut(jid, "@")
	if !ok || server != pnServer {
		return ""
	}
	if i := strings.IndexAny(user, ".:"); i >= 0 {
		user = user[:i]
	}
	if user == "" || strings.TrimFunc(user, isASCIIDigit) != "" {
		return ""
	}
	return user
}

func isASCIIDigit(r rune) bool { return r >= '0' && r <= '9' }

// MentionCandidates returns the members matching query, best first: names
// with a word starting with query, then names containing it, then numbers
// containing it (case-insensitive; input order within each group). Self,
// duplicates and members without phone digits are skipped. limit <= 0
// means MaxMentionCandidates.
func MentionCandidates(members []Member, query string, limit int) []Member {
	if limit <= 0 {
		limit = MaxMentionCandidates
	}
	q := fold(strings.TrimSpace(query))
	digits := strings.TrimPrefix(q, "+")
	if digits != "" && strings.TrimFunc(digits, isASCIIDigit) != "" {
		digits = ""
	}
	var tiers [3][]Member
	seen := map[string]bool{}
	for _, m := range members {
		u := m.User()
		if u == "" || m.Self || seen[u] {
			continue
		}
		seen[u] = true
		name := fold(strings.TrimSpace(m.Name))
		switch {
		case q == "":
			tiers[0] = append(tiers[0], m)
		case wordPrefix(name, q):
			tiers[0] = append(tiers[0], m)
		case strings.Contains(name, q):
			tiers[1] = append(tiers[1], m)
		case digits != "" && strings.Contains(u, digits):
			tiers[2] = append(tiers[2], m)
		}
	}
	var out []Member
	for _, t := range tiers {
		for _, m := range t {
			if len(out) == limit {
				return out
			}
			out = append(out, m)
		}
	}
	return out
}

// fold lowercases s for matching; Turkish dotted and dotless i both fold
// to "i" so either spelling finds the other.
func fold(s string) string {
	return strings.Map(func(r rune) rune {
		if r == 'ı' {
			return 'i'
		}
		return unicode.ToLower(r)
	}, s)
}

// wordPrefix reports whether some word of name starts with q. Words are runs
// of letters, digits and combining marks (so Devanagari vowel signs stay
// inside their word).
func wordPrefix(name, q string) bool {
	for _, w := range strings.FieldsFunc(name, func(r rune) bool { return !isWordRune(r) }) {
		if strings.HasPrefix(w, q) {
			return true
		}
	}
	return false
}

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r)
}

// MentionQuery finds the "@query" token ending at cursor (a character, i.e.
// rune, offset as GtkTextBuffer uses). The "@" must not be glued to a
// preceding letter or digit (textfmt's mention rule; "mail@x" is not a
// mention) and the query holds no whitespace or "@". start is the "@"'s
// offset.
func MentionQuery(text string, cursor int) (query string, start int, ok bool) {
	rs := []rune(text)
	cursor = min(max(cursor, 0), len(rs))
	for i := cursor - 1; i >= 0 && cursor-i-1 <= maxMentionQuery; i-- {
		r := rs[i]
		if unicode.IsSpace(r) {
			return "", 0, false
		}
		if r != '@' {
			continue
		}
		if i > 0 && (unicode.IsLetter(rs[i-1]) || unicode.IsDigit(rs[i-1])) {
			return "", 0, false
		}
		return string(rs[i+1 : cursor]), i, true
	}
	return "", 0, false
}

// InsertMention replaces the "@query" token at cursor (rune offset; the rest
// of its word after the cursor too) with "@<digits> " for member, the form
// textfmt and the backend's MentionedJID derivation recognize. Without a
// token the mention is inserted at the cursor, spaced off a preceding word.
// The trailing space is left out when whitespace or punctuation follows.
// newCursor is just past the mention (and its space). A member without
// phone digits leaves text unchanged.
func InsertMention(text string, cursor int, member Member) (newText string, newCursor int) {
	rs := []rune(text)
	cursor = min(max(cursor, 0), len(rs))
	user := member.User()
	if user == "" {
		return text, cursor
	}
	token := "@" + user
	start, end := cursor, cursor
	if _, s, ok := MentionQuery(text, cursor); ok {
		start = s
		for end < len(rs) && isWordRune(rs[end]) {
			end++
		}
	} else if start > 0 && (unicode.IsLetter(rs[start-1]) || unicode.IsDigit(rs[start-1])) {
		token = " " + token
	}
	var b strings.Builder
	b.WriteString(string(rs[:start]))
	b.WriteString(token)
	newCursor = start + len([]rune(token))
	switch {
	case end < len(rs) && unicode.IsSpace(rs[end]):
		newCursor++ // step over the existing space
	case end < len(rs) && unicode.IsPunct(rs[end]):
	default:
		b.WriteByte(' ')
		newCursor++
	}
	b.WriteString(string(rs[end:]))
	return b.String(), newCursor
}
