package fake

import (
	"context"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/model"
)

var _ model.GroupNamer = (*Backend)(nil)

// GroupName returns the fixture name of a group JID: a chat row, group
// metadata (including community parents and fixture groups), or a
// community/announcement/linked group (including unjoined linked groups);
// "" when unknown. Invalid JIDs return model.ErrInvalid.
func (b *Backend) GroupName(ctx context.Context, jid string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return "", ErrClosed
	}
	if !groupJID(jid) {
		return "", fmt.Errorf("fake: %q is not a group JID: %w", jid, model.ErrInvalid)
	}
	return cleanGroupName(b.groupNameLocked(jid), jid), nil
}

// groupJID reports whether jid is a group JID.
func groupJID(jid string) bool {
	user, server, ok := strings.Cut(jid, "@")
	return ok && user != "" && !strings.ContainsAny(user, "@ \t\n") && server == "g.us"
}

// groupNameLocked resolves a validated group JID without locks or checks.
// Caller holds b.mu.
func (b *Backend) groupNameLocked(jid string) string {
	if c, ok := b.chats[jid]; ok {
		if name := cleanGroupName(c.Name, jid); name != "" {
			return name
		}
	}
	if g, ok := b.x.groups[jid]; ok {
		if name := cleanGroupName(g.Name, jid); name != "" {
			return name
		}
	}
	for _, c := range b.x.communities {
		if c.JID == jid {
			if name := cleanGroupName(c.Name, jid); name != "" {
				return name
			}
		}
		if c.Announcement != nil && c.Announcement.JID == jid {
			if name := cleanGroupName(c.Announcement.Name, jid); name != "" {
				return name
			}
		}
		for _, g := range c.Groups {
			if g.JID == jid {
				if name := cleanGroupName(g.Name, jid); name != "" {
					return name
				}
			}
		}
	}
	return ""
}

var groupNameBadSuffixes = []string{
	"@g.us", "@s.whatsapp.net", "@lid", "@newsletter", "@broadcast",
}

// cleanGroupName returns raw as a trimmed display name or "" when it is
// blank, a phone number, a raw JID/server suffix, or the group JID's own
// user part.
func cleanGroupName(raw, jid string) string {
	if !utf8.ValidString(raw) {
		return ""
	}
	name := strings.TrimSpace(raw)
	if name == "" || blankFixtureName(name) || strings.Trim(name, "+0123456789 -()") == "" {
		return ""
	}
	if strings.EqualFold(name, strings.TrimSpace(jid)) {
		return ""
	}
	lower := strings.ToLower(name)
	for _, suffix := range groupNameBadSuffixes {
		if strings.HasSuffix(lower, suffix) {
			return ""
		}
	}
	if user, server, ok := strings.Cut(jid, "@"); ok && server == "g.us" && user != "" && strings.EqualFold(name, user) {
		return ""
	}
	return name
}

// blankFixtureName reports whether s renders empty (blank letters, format
// and control characters).
func blankFixtureName(s string) bool {
	for _, r := range s {
		if unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) ||
			unicode.Is(unicode.Variation_Selector, r) {
			continue
		}
		switch r {
		case '\u115F', '\u1160', '\u3164', '\uFFA0', '\u2800':
			continue
		}
		return false
	}
	return true
}
