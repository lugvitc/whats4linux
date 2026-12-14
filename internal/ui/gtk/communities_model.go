package gtkui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// Pure helpers of the Communities tab (React Communities.tsx).

// filterCommunities keeps communities whose name contains q (trimmed),
// case-insensitively with the contact-search folding (Turkish İ/ı match
// i, ß matches ss). A blank q keeps all. The result is a new slice, never
// nil; cs is not modified.
func filterCommunities(cs []model.Community, q string) []model.Community {
	out := make([]model.Community, 0, len(cs))
	fq := contactShareFold(strings.TrimSpace(q))
	for _, c := range cs {
		if fq == "" || strings.Contains(contactShareFold(c.Name), fq) {
			out = append(out, c)
		}
	}
	return out
}

// communitySubtitle is a list row's second line: "3 groups", "1 group",
// or "Community" when no linked group is known.
func communitySubtitle(c model.Community) string {
	if c.GroupCount > 0 {
		return fmt.Sprintf(i18n.N("%d group", "%d groups", c.GroupCount), c.GroupCount)
	}
	return i18n.T("Community")
}

// communityMembersLabel is the home top bar's member count ("1,234
// members", "1 member"); "" when the count is unknown (≤ 0).
func communityMembersLabel(n int) string {
	if n <= 0 {
		return ""
	}
	return fmt.Sprintf(i18n.N("%s member", "%s members", n), groupThousands(n))
}

// communityHeroSubtitle is the line under the community name in the
// home's hero card: the topic, else "Community · N members", else
// "Community · Groups".
func communityHeroSubtitle(d model.CommunityDetails) string {
	if t := strings.TrimSpace(d.Topic); t != "" {
		return t
	}
	if m := communityMembersLabel(d.MemberCount); m != "" {
		return i18n.Tf("Community · %s", m)
	}
	return i18n.T("Community · Groups")
}

// communityGroupsHeader is the groups section header: "Groups", or
// "Groups · 3" with linked groups.
func communityGroupsHeader(n int) string {
	if n > 0 {
		return i18n.Tf("Groups · %d", n)
	}
	return i18n.T("Groups")
}

// communityJoinedHeader heads the groups we are in: "Groups you're in · 3".
func communityJoinedHeader(n int) string { return i18n.Tf("Groups you're in · %d", n) }

// communityJoinableHeader heads the linked groups we are not in: "Groups
// you can join · 2".
func communityJoinableHeader(n int) string { return i18n.Tf("Groups you can join · %d", n) }

// splitCommunityGroups splits gs into the joined and the not joined
// groups, each in gs order. gs is not modified.
func splitCommunityGroups(gs []model.CommunityGroup) (joined, open []model.CommunityGroup) {
	for _, g := range gs {
		if g.IsJoined {
			joined = append(joined, g)
		} else {
			open = append(open, g)
		}
	}
	return joined, open
}

// communityGroupSubtitle is a group row's second line: "Not joined" for a
// group we are not in, else "Only admins can send messages" for the
// announcement group and "Joined group" for the others.
func communityGroupSubtitle(g model.CommunityGroup, announcement bool) string {
	switch {
	case !g.IsJoined:
		return i18n.T("Not joined")
	case announcement:
		return i18n.T("Only admins can send messages")
	}
	return i18n.T("Joined group")
}

// communityGroupA11y is a group row's accessible name (its title) and
// description: what the row is and whether activating it opens the chat.
func communityGroupA11y(g model.CommunityGroup, announcement bool) (name, description string) {
	name = communityGroupTitle(g)
	switch {
	case !g.IsJoined:
		description = i18n.T("Not joined. Join this group in WhatsApp on your phone to open it here.")
	case announcement:
		description = i18n.T("Announcement group. Only admins can send messages.")
	default:
		description = i18n.T("Joined group. Opens the chat.")
	}
	return name, description
}

// communityEmptyText explains an empty groups section: nothing linked at
// all, or only the announcement group; "" when groups are listed.
func communityEmptyText(d model.CommunityDetails) string {
	switch {
	case len(d.Groups) > 0:
		return ""
	case d.Announcement == nil:
		return i18n.T("No groups in this community yet.")
	default:
		return i18n.T("No other groups linked.")
	}
}

// communityGroupTitle names a linked group: its name, else
// "Announcements" for the announcement group, else "Group".
func communityGroupTitle(g model.CommunityGroup) string {
	if n := strings.TrimSpace(g.Name); n != "" {
		return n
	}
	if g.IsAnnouncement {
		return i18n.T("Announcements")
	}
	return i18n.T("Group")
}

// communityGroupChat is the chat a community group row opens (what the
// transient sidebar entry knows of it).
func communityGroupChat(communityJID string, g model.CommunityGroup) model.Chat {
	return model.Chat{ID: g.JID, Name: strings.TrimSpace(g.Name), Kind: model.ChatGroup,
		ParentJID: communityJID, IsDefaultSub: g.IsAnnouncement}
}

// groupThousands formats n with a comma every three digits (React
// toLocaleString in en-US): 1234567 → "1,234,567".
func groupThousands(n int) string {
	s := strconv.Itoa(n)
	sign := ""
	if strings.HasPrefix(s, "-") {
		sign, s = "-", s[1:]
	}
	if len(s) <= 3 {
		return sign + s
	}
	var b strings.Builder
	b.WriteString(sign)
	head := len(s) % 3
	if head > 0 {
		b.WriteString(s[:head])
	}
	for i := head; i < len(s); i += 3 {
		if b.Len() > len(sign) {
			b.WriteByte(',')
		}
		b.WriteString(s[i : i+3])
	}
	return b.String()
}
