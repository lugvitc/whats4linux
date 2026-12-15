package backend

import (
	"context"
	"strings"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

const mentionEveryoneFlag = 1

// mentionContext adds individual and group-wide mentions to the existing
// quote context. Only a live roster can authorize a group notification.
func (b *Backend) mentionContext(ctx context.Context, chat types.JID, markup string, explicit []string, ci *waE2E.ContextInfo) *waE2E.ContextInfo {
	mentions := mergeMentions(explicit, mentionJIDs(markup))
	all := false
	if chat.Server == types.GroupServer && textfmt.HasMentionAll(markup) {
		r, err := b.roster(ctx, chat.ToNonAD().String(), rosterMaxAge)
		all = err == nil && r.SelfMember && model.CanMentionAll(max(len(r.Members), r.ParticipantCount), r.SelfAdmin)
	}
	if !all && len(mentions) == 0 {
		return ci
	}
	if ci == nil {
		ci = &waE2E.ContextInfo{}
	}
	ci.MentionedJID = mentions
	if all {
		ci.NonJIDMentions = proto.Uint32(ci.GetNonJIDMentions() | mentionEveryoneFlag)
	}
	return ci
}

// @lid mentions (M3): in a LID-addressed group, a member known only by LID
// is mentioned as "@<lid digits>" (view.MentionUser) and must be sent with
// MentionedJID "<digits>@lid". Send derives phone-number JIDs from every
// "@<digits>" token (mentionJIDs); the send mutator below rewrites the ones
// whose digits are a LID member of the group. During an initial refresh,
// the picker may already have supplied a LID from local suggestions.
// Mutators must never wait for a network fetch.

func init() { registerSendMutator(mentionMutator) }

// mentionMutator rewrites the outgoing MentionedJID of a group message for
// tokens that name LID members (see resolveMentions). Explicit mentions
// that are not tokens of the text are left alone. Local work only.
func mentionMutator(b *Backend, chatID string, msg *waE2E.Message) {
	ci := anyContextInfo(msg)
	if ci == nil || len(ci.MentionedJID) == 0 {
		return
	}
	j, err := types.ParseJID(chatID)
	if err != nil || j.Server != types.GroupServer {
		return
	}
	// Read both under one lock so a finishing refresh cannot remove the
	// hints between the roster lookup and the fallback.
	c, _ := b.rosters()
	id := j.ToNonAD().String()
	c.mu.Lock()
	r, ok := c.m[id]
	lids := c.mentionHints[id]
	c.mu.Unlock()
	if !ok || r.FetchedAt.IsZero() || b.clock().Sub(r.FetchedAt) >= rosterMaxAge {
		b.refreshRosterAsync(id, nil)
	}
	if ok {
		if !r.SelfMember || !r.LIDAddressed {
			return
		}
		lids = mentionLIDs(r)
	}
	if len(lids) == 0 {
		return
	}
	rewrite := map[string]string{}
	for _, jid := range resolveMentions(markupOf(msg), lids) {
		if user, server, _ := strings.Cut(jid, "@"); server == types.HiddenUserServer {
			rewrite[user+"@"+types.DefaultUserServer] = jid
		}
	}
	if len(rewrite) == 0 {
		return
	}
	out := make([]string, 0, len(ci.MentionedJID))
	seen := map[string]bool{}
	for _, jid := range ci.MentionedJID {
		if to, ok := rewrite[jid]; ok {
			jid = to
		}
		if !seen[jid] {
			seen[jid] = true
			out = append(out, jid)
		}
	}
	ci.MentionedJID = out
}

// mentionLIDs is the LID digits → LID JID map of roster r's members to use
// for mentions: every member with a known LID, except digits that are also
// a member's phone number (a phone-number token stays a phone-number
// mention).
func mentionLIDs(r groupRoster) map[string]string {
	if len(r.LIDUsers) == 0 {
		return nil
	}
	pn := map[string]bool{}
	for _, m := range r.Members {
		if user, server, _ := strings.Cut(m.JID, "@"); server == types.DefaultUserServer {
			pn[user] = true
		}
	}
	out := make(map[string]string, len(r.LIDUsers))
	for digits, lid := range r.LIDUsers {
		if !pn[digits] {
			out[digits] = lid
		}
	}
	return out
}

// resolveMentions returns the JIDs of the "@<digits>" tokens of markup
// (mentionJIDs' boundary rules; duplicates dropped, order kept):
// lidUsers[digits] when present ("<digits>@lid"), else the phone-number
// JID "<digits>@s.whatsapp.net". Pure.
func resolveMentions(markup string, lidUsers map[string]string) []string {
	pns := mentionJIDs(markup)
	if len(lidUsers) == 0 {
		return pns
	}
	out := make([]string, 0, len(pns))
	seen := make(map[string]bool, len(pns))
	for _, pn := range pns {
		jid := pn
		if lid, ok := lidUsers[strings.TrimSuffix(pn, "@"+types.DefaultUserServer)]; ok && lid != "" {
			jid = lid
		}
		if !seen[jid] {
			seen[jid] = true
			out = append(out, jid)
		}
	}
	return out
}

// markupOf is the text of an outgoing content message that mentions are
// derived from: the body of a text message or the caption of media.
func markupOf(msg *waE2E.Message) string {
	msg = unwrapMessage(msg)
	switch {
	case msg.GetConversation() != "":
		return msg.GetConversation()
	case msg.GetExtendedTextMessage() != nil:
		return msg.GetExtendedTextMessage().GetText()
	case msg.GetImageMessage() != nil:
		return msg.GetImageMessage().GetCaption()
	case msg.GetVideoMessage() != nil:
		return msg.GetVideoMessage().GetCaption()
	case msg.GetDocumentMessage() != nil:
		return msg.GetDocumentMessage().GetCaption()
	}
	return ""
}
