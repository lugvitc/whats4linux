package fake

import (
	"context"
	"fmt"
	"strconv"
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
	canonical, ok := canonicalGroupJID(jid)
	if !ok {
		return "", fmt.Errorf("fake: %q is not a group JID: %w", jid, model.ErrInvalid)
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return "", ErrClosed
	}
	return cleanGroupName(b.groupNameLocked(canonical), canonical), nil
}

// canonicalGroupJID parses a group JID strictly enough for fixture lookup:
// valid UTF-8, exactly one '@', lowercase "g.us" server, a non-blank user
// part without whitespace, control/format characters or dots, and an
// optional numeric :device suffix (stripped). Invalid returns false.
func canonicalGroupJID(jid string) (string, bool) {
	if !utf8.ValidString(jid) || strings.Count(jid, "@") != 1 {
		return "", false
	}
	user, server, _ := strings.Cut(jid, "@")
	if server != "g.us" || user == "" {
		return "", false
	}
	if i := strings.IndexByte(user, ':'); i >= 0 {
		dev := user[i+1:]
		if dev == "" || strings.IndexByte(dev, ':') >= 0 {
			return "", false
		}
		for _, r := range dev {
			if r < '0' || r > '9' {
				return "", false
			}
		}
		if _, err := strconv.ParseUint(dev, 10, 16); err != nil {
			return "", false
		}
		user = user[:i]
	}
	if user == "" {
		return "", false
	}
	for _, r := range user {
		if unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '.' {
			return "", false
		}
	}
	if blankFixtureName(user) {
		return "", false
	}
	return user + "@g.us", true
}

// groupJID reports whether jid is a valid group JID.
func groupJID(jid string) bool {
	_, ok := canonicalGroupJID(jid)
	return ok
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
