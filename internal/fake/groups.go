package fake

import (
	"context"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/model"
)

// UnnamedMemberJID is a Family group member without any name (no push name,
// not in the address book): the UI must fall back to the number.
const UnnamedMemberJID = "919800099999@s.whatsapp.net"

const unnamedMemberPhone = "+91 98000 99999"

// maxPresences bounds the recorded typing updates.
const maxPresences = 256

var (
	_ model.GroupMembers = (*Backend)(nil)
	_ model.TypingSender = (*Backend)(nil)
)

// ChatPresence is one recorded SetTyping call.
type ChatPresence struct {
	ChatID string
	Typing bool // true = composing, false = paused
}

// groupMembers lists a fixture group's participants: me (admin) and every
// named sender with the JID its messages carry; the Family group also has a
// member without a name.
func groupMembers(s spec, idx int) []model.Member {
	out := []model.Member{{JID: selfJID, Name: selfProfileName, Phone: "+91 98765 43210", IsAdmin: true}}
	for i, name := range s.senders {
		jid := direct(100000 + idx*100 + i)
		out = append(out, model.Member{JID: jid, Name: name, Phone: phoneOf(jid)})
	}
	if s.id == GroupChatID {
		out = append(out, model.Member{JID: UnnamedMemberJID, Phone: unnamedMemberPhone})
	}
	return out
}

// phoneOf formats a fixture number ("9198XXXXXXXX") the way the backend does.
func phoneOf(jid string) string {
	u := strings.TrimSuffix(jid, "@s.whatsapp.net")
	if len(u) != 12 || !strings.HasPrefix(u, "91") {
		return "+" + u
	}
	return "+91 " + u[2:7] + " " + u[7:]
}

// GroupMembers returns a fixture group's participants (a copy).
func (b *Backend) GroupMembers(ctx context.Context, chatID string) ([]model.Member, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !strings.HasSuffix(chatID, "@g.us") {
		return nil, fmt.Errorf("fake: %q is not a group JID", chatID)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, ErrClosed
	}
	if _, ok := b.chats[chatID]; !ok {
		return nil, fmt.Errorf("fake: unknown group %q: %w", chatID, model.ErrNotFound)
	}
	return append([]model.Member(nil), b.members[chatID]...), nil
}

// SetTyping records a typing state change for chatID.
func (b *Backend) SetTyping(ctx context.Context, chatID string, typing bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return ErrClosed
	}
	if _, ok := b.chats[chatID]; !ok {
		return errUnknownChat(chatID)
	}
	if len(b.presences) == maxPresences {
		b.presences = append(b.presences[:0], b.presences[1:]...)
	}
	b.presences = append(b.presences, ChatPresence{ChatID: chatID, Typing: typing})
	return nil
}

// Presences returns the recorded SetTyping calls, oldest first (the
// newest maxPresences).
func (b *Backend) Presences() []ChatPresence {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]ChatPresence(nil), b.presences...)
}

// mentionJIDs returns the phone-number JIDs of standalone "@<digits>" tokens
// in markup, as the real backend derives MentionedJID when sending, so
// textfmt.Parse makes them Mention entities. Group mention tokens
// ("@<digits>@g.us") are skipped, never turned into phone-user mentions.
func mentionJIDs(markup string) []string {
	return mentionTokens(markup, func(d string) string { return d + "@s.whatsapp.net" })
}

// mentionJIDsLocked is mentionJIDs for a send to chatID: a token whose
// digits are the user part of a LID member of that group resolves to the
// member's "<digits>@lid" JID; every other number stays a phone number
// (a PN that happens to equal a LID user is not rewritten elsewhere).
// Caller holds b.mu.
func (b *Backend) mentionJIDsLocked(chatID, markup string) []string {
	lids := map[string]string{}
	for _, mb := range b.members[chatID] {
		if u, ok := strings.CutSuffix(mb.JID, "@lid"); ok {
			lids[u] = mb.JID
		}
	}
	return mentionTokens(markup, func(d string) string {
		if j, ok := lids[d]; ok {
			return j
		}
		return d + "@s.whatsapp.net"
	})
}

// mentionTokens maps every standalone "@<digits>" token of markup through
// jid, using the real backend's mention boundaries: the "@" does not follow
// a letter or digit, the digits do not run on into a word, and group mention
// tokens ("@<digits>@g.us") are skipped. Duplicates are dropped; order kept.
func mentionTokens(markup string, jid func(digits string) string) []string {
	var out []string
	seen := map[string]bool{}
	for i := 0; i < len(markup); i++ {
		if markup[i] != '@' {
			continue
		}
		if i > 0 {
			if prev, _ := utf8.DecodeLastRuneInString(markup[:i]); unicode.IsLetter(prev) || unicode.IsDigit(prev) {
				continue
			}
		}
		j := i + 1
		for j < len(markup) && markup[j] >= '0' && markup[j] <= '9' {
			j++
		}
		if j == i+1 {
			continue
		}
		if strings.HasPrefix(markup[j:], "@g.us") {
			i = j + len("@g.us") - 1
			continue
		}
		if j < len(markup) {
			if next, _ := utf8.DecodeRuneInString(markup[j:]); unicode.IsLetter(next) || unicode.IsDigit(next) {
				continue
			}
		}
		if m := jid(markup[i+1 : j]); !seen[m] {
			seen[m] = true
			out = append(out, m)
		}
		i = j - 1
	}
	return out
}
