package view

import (
	"strings"
	"unicode"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
)

// MaxMentionCandidates is the most @mention suggestions shown at once.
const MaxMentionCandidates = 8

// maxMentionQuery bounds the "@query" token (in runes) that still opens the
// suggestions; longer runs are ordinary text.
const maxMentionQuery = 40

// pnServer and lidServer are the JID servers of members that can be
// mentioned: "@<digits>" names a phone number, or — for members WhatsApp
// shows without a number (LID-addressed groups) — their LID user digits;
// the backend maps the token back to the member's JID.
const (
	pnServer    = "s.whatsapp.net"
	lidServer   = "lid"
	groupServer = "g.us"
)

// Member is a group participant that can be @mentioned.
type Member struct {
	JID   string // canonical JID, e.g. "919876543210@s.whatsapp.net" or "123456789@lid"
	Name  string // best known name; "" when the member has none
	Phone string // formatted number; "" falls back to "+<digits>"
	Self  bool   // the logged-in account (never suggested)
	All   bool   // group-wide mention, with no individual JID
}

// User is the outgoing token without @, either "all" or a participant's
// phone or LID digits. An empty token cannot be mentioned.
func (m Member) User() string {
	if m.All {
		return "all"
	}
	return MentionUser(m.JID)
}

// Number is the member's phone number for display: Phone, else
// "+<digits>" of a phone-number JID; "" for LID-only members.
func (m Member) Number() string {
	if m.Phone != "" {
		return m.Phone
	}
	if u := JIDUser(m.JID); u != "" {
		return "+" + u
	}
	return ""
}

// UnknownMember is the msgid shown for a LID-only member without any
// known name (WhatsApp hides their number).
const UnknownMember = "Unknown"

// Label is what the suggestion list shows: the name (contact or push
// name), else the number, else the translated "Unknown" for a LID-only
// member (its LID digits are not a phone number), else the JID.
func (m Member) Label() string {
	if m.All {
		return "@all"
	}
	if n := strings.TrimSpace(m.Name); n != "" {
		return n
	}
	if n := m.Number(); n != "" {
		return n
	}
	if serverUser(m.JID, lidServer) != "" {
		return i18n.T(UnknownMember)
	}
	return m.JID
}

// MentionLabel uses the same name isolation and length limits as messages.
func (m Member) MentionLabel() string {
	if m.All {
		return "@all"
	}
	return mentionShown(m.JID, func(string) (string, bool) { return m.Label(), true })
}

// JIDUser returns the user digits of a phone-number JID, without agent or
// device suffixes ("9198:7@s.whatsapp.net" → "9198"); "" for any other JID.
func JIDUser(jid string) string { return serverUser(jid, pnServer) }

// MentionUser returns the digits that mention jid in outgoing markup: the
// phone number of "<digits>@s.whatsapp.net", the LID user of
// "<digits>@lid" (agent/device suffixes dropped); "" for any other JID.
func MentionUser(jid string) string {
	if u := serverUser(jid, pnServer); u != "" {
		return u
	}
	return serverUser(jid, lidServer)
}

// MentionGroup reports whether jid is a group JID ("<digits>@g.us"). Group
// mentions are styled as links but are not profile targets; MentionUser
// stays user-only.
func MentionGroup(jid string) bool {
	user, server, ok := strings.Cut(jid, "@")
	return ok && server == groupServer && user != "" && strings.TrimFunc(user, isASCIIDigit) == ""
}

// ParseMarkup reads outgoing markup the way the message sent with it is
// shown: "@<digits>" names a member of the chat (one known by LID only
// too) or a phone number, and "@all" counts where members offers it.
func ParseMarkup(markup string, members []Member) (string, []model.Entity) {
	if !strings.Contains(markup, "@") {
		return textfmt.Parse(markup, nil)
	}
	all, lids, numbers := false, map[string]bool{}, map[string]bool{}
	for _, m := range members {
		all = all || m.All
		lids[serverUser(m.JID, lidServer)] = true
		numbers[JIDUser(m.JID)] = true
	}
	var jids []string
	for _, token := range strings.Split(markup, "@")[1:] {
		digits := token[:len(token)-len(strings.TrimLeftFunc(token, isASCIIDigit))]
		switch {
		case digits == "":
		case lids[digits] && !numbers[digits]:
			jids = append(jids, digits+"@"+lidServer)
		default:
			jids = append(jids, digits+"@"+pnServer)
		}
	}
	return textfmt.ParseWithAll(markup, jids, all)
}

// serverUser returns the all-digit user part of jid when its server is
// server, without agent or device suffixes; "" otherwise.
func serverUser(jid, server string) string {
	user, srv, ok := strings.Cut(jid, "@")
	if !ok || srv != server {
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
// with a word starting with query, then names containing it, then phone
// numbers containing it (case-insensitive; input order within each group).
// LID-only members (no phone number) are suggested by name, or all of them
// for an empty query. Self, duplicates (same mention digits) and members
// that cannot be mentioned are skipped. limit <= 0 means
// MaxMentionCandidates.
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
		if m.All {
			if strings.HasPrefix("all", q) {
				tiers[0] = append(tiers[0], m)
			}
			continue
		}
		name := fold(strings.TrimSpace(m.Name))
		switch {
		case q == "":
			tiers[0] = append(tiers[0], m)
		case wordPrefix(name, q):
			tiers[0] = append(tiers[0], m)
		case strings.Contains(name, q):
			tiers[1] = append(tiers[1], m)
		case digits != "" && strings.Contains(JIDUser(m.JID), digits):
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
// of its word after the cursor too) with "@<digits> " for member (its phone
// number, or LID user digits for a LID-only member: Member.User), the form
// textfmt and the backend's MentionedJID derivation recognize. Without a
// token the mention is inserted at the cursor, spaced off a preceding word.
// The trailing space is left out when whitespace or punctuation follows.
// newCursor is just past the mention (and its space). A member without
// mention digits leaves text unchanged.
func InsertMention(text string, cursor int, member Member) (newText string, newCursor int) {
	if member.User() == "" {
		return text, min(max(cursor, 0), len([]rune(text)))
	}
	rs := []rune(text)
	start, end, insert, caret := MentionEdit(rs, cursor, "@"+member.User())
	return string(rs[:start]) + insert + string(rs[end:]), caret
}

// MentionEdit computes a replacement in rune offsets. The editor inserts a
// display name, while plain markup callers insert the numeric token.
func MentionEdit(rs []rune, cursor int, token string) (start, end int, insert string, caret int) {
	cursor = min(max(cursor, 0), len(rs))
	start, end = cursor, cursor
	if _, s, ok := MentionQuery(string(rs), cursor); ok {
		start = s
		for end < len(rs) && isWordRune(rs[end]) {
			end++
		}
	} else if start > 0 && (unicode.IsLetter(rs[start-1]) || unicode.IsDigit(rs[start-1])) {
		token = " " + token
	}
	caret = start + len([]rune(token))
	switch {
	case end < len(rs) && unicode.IsSpace(rs[end]):
		caret++
	case end < len(rs) && unicode.IsPunct(rs[end]):
	default:
		token += " "
		caret++
	}
	return start, end, token, caret
}
