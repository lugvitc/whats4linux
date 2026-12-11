package backend

import (
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/store"
	"go.mau.fi/whatsmeow/types"
)

// prepareChat runs before a new message is stored in chatID: it records the
// chat's kind once per session and, when a phone-number chat receives a
// message while an older chat for the same person is still stored under
// their LID, merges the LID chat into it (the mapping became known since).
func (b *Backend) prepareChat(chatID string) {
	j, err := types.ParseJID(chatID)
	if err != nil || j.IsEmpty() {
		return
	}
	b.chatMu.Lock()
	known := b.kindKnown[chatID]
	b.kindKnown[chatID] = true
	parent := b.parents[chatID]
	if isLID(j) {
		b.lidChats[chatID] = true
	}
	pendingLIDs := len(b.lidChats) > 0
	b.chatMu.Unlock()

	if !known {
		kind := chatKindFor(j)
		if parent {
			kind = model.ChatCommunity
		}
		if kind != model.ChatDirect {
			if err := b.store.UpsertChat(store.ChatPatch{JID: chatID, Kind: &kind}); err != nil {
				b.log.Warnf("set chat kind %s: %v", chatID, err)
			}
		}
	}
	if pendingLIDs && j.Server == types.DefaultUserServer {
		if lid, ok := lidForPN(b.ctx, b.lidMap(), j); ok {
			b.mergeLIDChat(lid.String(), chatID)
		}
	}
}

// mergeLIDChat merges a tracked LID chat into its phone-number chat.
func (b *Backend) mergeLIDChat(lid, pn string) bool {
	b.chatMu.Lock()
	tracked := b.lidChats[lid]
	b.chatMu.Unlock()
	if !tracked {
		return false
	}
	if err := b.store.MergeChat(lid, pn); err != nil {
		b.log.Warnf("merge LID chat %s into %s: %v", lid, pn, err)
		return false
	}
	b.chatMu.Lock()
	delete(b.lidChats, lid)
	b.chatMu.Unlock()
	b.log.Infof("merged LID chat %s into %s", lid, pn)
	b.publish(model.Event{Type: model.EventChatListRefresh})
	return true
}

// runLIDPass is the post-hoc LID→PN rewrite run after Connected: every chat
// still stored under a LID whose phone number is now known is merged into
// the PN chat, then every LID participant JID that actually appears in the
// store and has a known PN is rewritten.
func (b *Backend) runLIDPass() {
	if !b.lidPassRunning.CompareAndSwap(false, true) {
		return
	}
	defer b.lidPassRunning.Store(false)
	chats, err := b.store.Chats()
	if err != nil {
		b.log.Warnf("LID pass: list chats: %v", err)
		return
	}
	ids := make([]string, 0, len(chats))
	for _, c := range chats {
		ids = append(ids, c.ID)
	}
	merges, _ := planLIDMerges(b.ctx, b.lidMap(), ids, nil)
	changed := false
	for _, m := range merges {
		b.chatMu.Lock()
		b.lidChats[m.From] = true
		b.chatMu.Unlock()
		changed = b.mergeLIDChat(m.From, m.To) || changed
	}
	parts, err := b.store.LIDParticipants()
	if err != nil {
		b.log.Warnf("LID pass: list participants: %v", err)
		return
	}
	_, rewrites := planLIDMerges(b.ctx, b.lidMap(), nil, parts)
	for _, r := range rewrites {
		if err := b.store.RewriteSender(r.From, r.To); err != nil {
			b.log.Warnf("LID pass: rewrite %s: %v", r.From, err)
			continue
		}
		changed = true
	}
	if changed {
		b.publish(model.Event{Type: model.EventChatListRefresh})
	}
}
