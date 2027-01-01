package backend

import (
	"strings"
	"unicode"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

const (
	// maxGroupName is WhatsApp's own limit for a group's name (characters).
	maxGroupName = 100
	// maxGroupMentions bounds the mentions of one message that get a name: a
	// long text of short tokens must not grow a hundredfold.
	maxGroupMentions = 100
)

// nameGroups adds the names that came with a message's group mentions to
// ents: a GroupName over the Mention of each such group. The sender wrote
// them, so they only show where we don't know the group ourselves, and
// nothing ever asks WhatsApp about a group ID found in a message.
func nameGroups(ents []model.Entity, groups []*waE2E.GroupMention) []model.Entity {
	if len(ents) == 0 || len(groups) == 0 {
		return ents
	}
	names := make(map[string]string)
	for _, g := range groups {
		if name := sentGroupName(g.GetGroupSubject()); name != "" && names[g.GetGroupJID()] == "" {
			names[g.GetGroupJID()] = name
		}
	}
	out, named := make([]model.Entity, 0, len(ents)), 0
	for _, e := range ents {
		out = append(out, e)
		if name := names[e.Data]; e.Type == textfmt.Mention && name != "" && named < maxGroupMentions {
			named++
			out = append(out, model.Entity{Type: textfmt.GroupName, Offset: e.Offset, Length: e.Length, Data: name})
		}
	}
	return out
}

// withGroupMentions adds to ci the names that came with ents, for the groups
// that markup still mentions: a forward, a retry or an edit would leave bare
// numbers otherwise. Names that only we know never go out.
func withGroupMentions(ci *waE2E.ContextInfo, markup string, ents []model.Entity) *waE2E.ContextInfo {
	seen := map[string]bool{}
	for i, e := range ents {
		if e.Type != textfmt.GroupName || i == 0 || ents[i-1].Type != textfmt.Mention || ents[i-1].Offset != e.Offset {
			continue
		}
		jid := ents[i-1].Data
		if seen[jid] || !strings.Contains(markup, "@"+jid) {
			continue
		}
		seen[jid] = true
		if ci == nil {
			ci = &waE2E.ContextInfo{}
		}
		ci.GroupMentions = append(ci.GroupMentions, &waE2E.GroupMention{GroupJID: proto.String(jid), GroupSubject: proto.String(e.Data)})
	}
	return ci
}

// sentGroupName is a group name from a message on one line, without control
// characters and direction overrides; "" when nothing visible is left.
func sentGroupName(s string) string {
	s = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		switch {
		case unicode.Is(unicode.Bidi_Control, r):
			return -1
		case unicode.IsControl(r):
			return ' '
		}
		return r
	}, validUTF8(s))), " ")
	if blankName(s) {
		return ""
	}
	if r := []rune(s); len(r) > maxGroupName {
		s = string(r[:maxGroupName]) + "…"
	}
	return s
}

// withGroupNames is text with the group mentions written as "@Name" where
// the message brought a name (for plain text; the UI resolves mentions).
func withGroupNames(text string, ents []model.Entity) string {
	var b strings.Builder
	pos := 0
	for _, e := range ents {
		if e.Type == textfmt.GroupName && e.Offset >= pos && e.Length > 0 && e.Offset+e.Length <= len(text) {
			b.WriteString(text[pos:e.Offset] + "@" + e.Data)
			pos = e.Offset + e.Length
		}
	}
	return b.String() + text[pos:]
}
