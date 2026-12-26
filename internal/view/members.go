package view

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// Group member lists of the chat info panel (React ChatInfo.tsx: the
// participants block, MAX_VISIBLE, the "Group admin" pill).

// MembersPreview is how many members the info panel lists before "View
// all" (React MAX_VISIBLE).
const MembersPreview = 10

// memberRank orders self, the owner, admins, then everyone else.
func memberRank(m model.Member, selfJID string) int {
	switch {
	case selfJID != "" && m.JID == selfJID:
		return 0
	case m.IsSuperAdmin:
		return 1
	case m.IsAdmin:
		return 2
	}
	return 3
}

// SortMembers returns a sorted copy of ms: self, the owner (super admin),
// admins, then everyone else; within each rank by folded name, unnamed
// members last ordered by phone, then JID.
func SortMembers(ms []model.Member, selfJID string) []model.Member {
	out := slices.Clone(ms)
	slices.SortStableFunc(out, func(a, b model.Member) int {
		if r := cmp.Compare(memberRank(a, selfJID), memberRank(b, selfJID)); r != 0 {
			return r
		}
		an, bn := fold(strings.TrimSpace(a.Name)), fold(strings.TrimSpace(b.Name))
		if (an == "") != (bn == "") {
			if an == "" {
				return 1
			}
			return -1
		}
		if r := cmp.Compare(an, bn); r != 0 {
			return r
		}
		if r := cmp.Compare(a.Phone, b.Phone); r != 0 {
			return r
		}
		return cmp.Compare(a.JID, b.JID)
	})
	return out
}

// queryDigits returns the digits of a phone-like query ("+90 555-12" →
// "9055512"), or "" when the query holds anything but digits and phone
// punctuation (or no digit at all).
func queryDigits(q string) string {
	var b strings.Builder
	for _, r := range q {
		switch {
		case isASCIIDigit(r):
			b.WriteRune(r)
		case r == '+' || r == ' ' || r == '-' || r == '(' || r == ')' || r == '.':
		default:
			return ""
		}
	}
	return b.String()
}

// digitsOf keeps only the ASCII digits of s.
func digitsOf(s string) string {
	return strings.Map(func(r rune) rune {
		if isASCIIDigit(r) {
			return r
		}
		return -1
	}, s)
}

// FilterMembers returns the members matching query, best first: names with
// a word starting with the query, then names containing it, then members
// whose phone number or JID user contains the query's digits ("+90 555"
// finds "905551234567"). Matching is case-insensitive (Turkish İ/ı fold
// to i); the input order is kept within each tier. An empty query returns
// a copy of all members.
func FilterMembers(ms []model.Member, query string) []model.Member {
	q := fold(strings.TrimSpace(query))
	if q == "" {
		return slices.Clone(ms)
	}
	digits := queryDigits(q)
	var tiers [3][]model.Member
	for _, m := range ms {
		name := fold(strings.TrimSpace(m.Name))
		switch {
		case wordPrefix(name, q):
			tiers[0] = append(tiers[0], m)
		case strings.Contains(name, q):
			tiers[1] = append(tiers[1], m)
		case digits != "" && (strings.Contains(digitsOf(m.Phone), digits) || strings.Contains(MentionUser(m.JID), digits)):
			tiers[2] = append(tiers[2], m)
		}
	}
	out := make([]model.Member, 0, len(tiers[0])+len(tiers[1])+len(tiers[2]))
	for _, t := range tiers {
		out = append(out, t...)
	}
	return out
}

// memberNumber is the member's phone number for display: Phone, else
// "+<digits>" of a phone-number JID; "" otherwise.
func memberNumber(m model.Member) string {
	return Member{JID: m.JID, Phone: m.Phone}.Number()
}

// MemberTitle is the member's row title: "You" for self, else the best
// known name (push name included), else the phone number, else the
// translated UnknownMember ("Unknown") for a LID-only member, else the JID
// (Member.Label). A LID-only member is still found by its digits
// (FilterMembers).
func MemberTitle(m model.Member, selfJID string) string {
	if selfJID != "" && m.JID == selfJID {
		return i18n.T("You")
	}
	return Member{JID: m.JID, Name: m.Name, Phone: m.Phone}.Label()
}

// MemberSubtitle is the phone number under a member's name; "" when the
// title is not a name (self, or a member shown by number).
func MemberSubtitle(m model.Member, selfJID string) string {
	if (selfJID != "" && m.JID == selfJID) || strings.TrimSpace(m.Name) == "" {
		return ""
	}
	return memberNumber(m)
}

// MemberBadge is the pill beside an admin ("Group admin"); "" for others.
func MemberBadge(m model.Member) string {
	if m.IsAdmin || m.IsSuperAdmin {
		return i18n.T("Group admin")
	}
	return ""
}

// CompareNames orders names as people read them: without regard to
// case.
func CompareNames(a, b string) int { return cmp.Compare(fold(a), fold(b)) }

// PreviewMembers returns the members the info panel lists: all of them
// with showAll, else the first MembersPreview; more counts the rest.
func PreviewMembers(ms []model.Member, showAll bool) (shown []model.Member, more int) {
	if showAll || len(ms) <= MembersPreview {
		return ms, 0
	}
	return ms[:MembersPreview], len(ms) - MembersPreview
}

// ParticipantsLabel is the group subtitle of the info panel's profile
// block ("Group · 14 participants").
func ParticipantsLabel(n int) string {
	return fmt.Sprintf(i18n.N("Group · %d participant", "Group · %d participants", n), max(n, 0))
}

// MembersCountLabel is the members section header ("14 members").
func MembersCountLabel(n int) string {
	return fmt.Sprintf(i18n.N("%d member", "%d members", n), max(n, 0))
}

// GroupCreatedLabel is the line under a group description: "Group created
// by Alice, on 2/1/2026 at 10:04 am" (Date and Clock of at as given; pass
// local time). An empty owner drops "by …"; a zero time returns "".
func GroupCreatedLabel(owner string, at time.Time) string {
	if at.IsZero() {
		return ""
	}
	day, clock := Date(at), Clock(at)
	if owner = strings.TrimSpace(owner); owner == "" {
		return i18n.Tf("Group created on %s at %s", day, clock)
	}
	return i18n.Tf("Group created by %s, on %s at %s", owner, day, clock)
}
