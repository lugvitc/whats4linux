package backend

import (
	"context"
	"fmt"
	"github.com/lugvitc/whats4linux/internal/model"

	"go.mau.fi/whatsmeow/types"
)

// lidMapper is the part of whatsmeow's LID store used for LID<->PN
// canonicalisation. whatsmeow returns (empty JID, nil) for unknown mappings.
type lidMapper interface {
	GetPNForLID(ctx context.Context, lid types.JID) (types.JID, error)
	GetLIDForPN(ctx context.Context, pn types.JID) (types.JID, error)
}

// isLID reports whether jid is a (non-hosted) LID user JID.
func isLID(jid types.JID) bool { return jid.Server == types.HiddenUserServer }

// canonicalJID returns the JID a chat or participant is stored under: the
// phone-number JID when jid is a LID with a known PN, otherwise jid itself;
// always without the device part. Lookup failures keep the LID.
func canonicalJID(ctx context.Context, m lidMapper, jid types.JID) types.JID {
	if isLID(jid) && m != nil {
		if pn, err := m.GetPNForLID(ctx, jid); err == nil && !pn.IsEmpty() {
			jid = pn
		}
	}
	if jid.IsEmpty() {
		return jid
	}
	return jid.ToNonAD()
}

// lidForPN returns the LID (without device) known for a phone-number JID.
func lidForPN(ctx context.Context, m lidMapper, pn types.JID) (types.JID, bool) {
	if m == nil || pn.Server != types.DefaultUserServer {
		return types.JID{}, false
	}
	lid, err := m.GetLIDForPN(ctx, pn.ToNonAD())
	if err != nil || lid.IsEmpty() {
		return types.JID{}, false
	}
	return lid.ToNonAD(), true
}

// lidMerge is one LID JID to rewrite to its phone-number JID.
type lidMerge struct{ From, To string }

// planLIDMerges picks, from the stored chat JIDs and the LID participant
// JIDs that appear in the store, those whose PN is now known. Chats are
// merged with store.MergeChat, participants rewritten with
// store.RewriteSender. Duplicates and unparsable JIDs are ignored.
func planLIDMerges(ctx context.Context, m lidMapper, chatIDs, senderLIDs []string) (chats, senders []lidMerge) {
	if m == nil {
		return nil, nil
	}
	plan := func(ids []string) []lidMerge {
		var out []lidMerge
		seen := map[string]bool{}
		for _, id := range ids {
			if seen[id] {
				continue
			}
			seen[id] = true
			j, err := types.ParseJID(id)
			if err != nil || !isLID(j) {
				continue
			}
			if pn := canonicalJID(ctx, m, j); !isLID(pn) {
				out = append(out, lidMerge{From: id, To: pn.String()})
			}
		}
		return out
	}
	return plan(chatIDs), plan(senderLIDs)
}

// parseJID parses a JID supplied by the UI or the store; unlike
// types.ParseJID it rejects input without a server ("x@@", "").
func parseJID(s string) (types.JID, error) {
	j, err := types.ParseJID(s)
	if err != nil {
		return types.JID{}, fmt.Errorf("backend: invalid JID %q: %w", s, err)
	}
	if j.IsEmpty() {
		return types.JID{}, fmt.Errorf("backend: invalid JID %q", s)
	}
	return j, nil
}

// sameAuthor reports whether by (an edit or revoke) comes from the author
// of orig: our own devices for our messages, otherwise the same canonical
// sender JID (a stored LID sender matches its now-known PN), or the peer of
// a direct chat writing from a LID we cannot map yet (directPeerLID).
func sameAuthor(orig, by model.Message, canon func(types.JID) types.JID) bool {
	if orig.FromMe || by.FromMe {
		return orig.FromMe && by.FromMe
	}
	if orig.SenderID == "" || by.SenderID == "" {
		return false
	}
	return canonJIDString(canon, orig.SenderID) == canonJIDString(canon, by.SenderID) ||
		directPeerLID(orig, by, canon)
}

// directPeerLID reports whether by comes from the peer of orig's direct
// chat through an unmapped LID: orig was stored with the chat's own phone
// number as sender, by arrives in that same chat from a LID the LID store
// cannot map to a phone number yet. In a direct chat the only author other
// than us is the peer. A LID mapped to another number is not the peer.
func directPeerLID(orig, by model.Message, canon func(types.JID) types.JID) bool {
	if orig.ChatID == "" || by.ChatID != orig.ChatID {
		return false
	}
	chat, err := types.ParseJID(orig.ChatID)
	if err != nil || chat.Server != types.DefaultUserServer {
		return false
	}
	sender, err := types.ParseJID(orig.SenderID)
	if err != nil || sender.Server != types.DefaultUserServer || sender.User != chat.User {
		return false
	}
	lid, err := types.ParseJID(by.SenderID)
	if err != nil || lid.Server != types.HiddenUserServer {
		return false
	}
	return canon(lid).Server == types.HiddenUserServer
}
