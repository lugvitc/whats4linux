package backend

import (
	"context"
	"time"

	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/types/events"
)

// Marked-as-unread chats (chats.marked_unread, model.Chat.MarkedUnread): a
// chat marked unread on the phone or another device shows a dot in the
// chat list instead of a count. The mark arrives with the pairing history
// snapshot (seedUnread) and live as app state (events.MarkChatAsRead); it
// is cleared when the chat is read here (MarkRead, which tells the other
// devices), on another device (a read-self receipt) or by a "mark as read"
// app-state action. Every change publishes EventChatUpdate.

// setMarked stores chatID's marked-unread flag and reports whether it
// changed. Chats that are not stored are left alone (a mark never creates
// a chat row here). Local disk I/O only.
func (b *Backend) setMarked(chatID string, marked bool) bool {
	c, err := b.st().Chat(chatID)
	if err != nil || c.MarkedUnread == marked {
		return false
	}
	if err := b.st().SetMarkedUnread(chatID, marked); err != nil {
		b.log.Warnf("marked unread %s: %v", chatID, err)
		return false
	}
	return true
}

// applyMarkChatAsRead applies a "mark as read/unread" action from another
// device (app state, also replayed by full syncs). Unread sets the mark;
// read clears it and the unread count — the count only when the action
// covers the chat's newest stored message, so a replayed old action never
// hides messages that arrived after it. Either way the decision settles
// the chat for this session (like a read here): a later pairing history
// snapshot (seedUnread) neither resurrects nor undoes it. Unknown chats
// are left alone — no row is created and nothing is settled, so the
// snapshot still seeds them. Runs on whatsmeow's event goroutine: local
// disk I/O only; EventChatUpdate follows a change.
func (b *Backend) applyMarkChatAsRead(v *events.MarkChatAsRead) {
	if v == nil || v.Action == nil || v.JID.IsEmpty() {
		return
	}
	chat := b.canon(v.JID).String()
	if b.applyMarkAction(chat, v) {
		b.publishChatUpdate(chat)
	}
}

// applyMarkAction is applyMarkChatAsRead's store part, under unreadMu (so
// it cannot interleave with seedUnread); it reports whether chat changed.
func (b *Backend) applyMarkAction(chat string, v *events.MarkChatAsRead) bool {
	b.unreadMu.Lock()
	defer b.unreadMu.Unlock()
	if _, err := b.st().Chat(chat); err != nil {
		return false // unknown chat (or a store failure): nothing decided
	}
	b.markUnread(chat, unreadSettled)
	if !v.Action.GetRead() {
		return b.setMarked(chat, true)
	}
	changed := b.setMarked(chat, false)
	if b.readCovers(chat, v) {
		if err := b.st().ClearUnread(chat); err != nil {
			b.log.Warnf("clear unread %s: %v", chat, err)
		} else {
			changed = true
		}
	}
	return changed
}

// readCovers reports whether a "mark as read" action reads chat's unread
// messages: the chat has some, and the action's last message is at least
// as new as the chat's newest stored one. An action without a time counts
// only when live (not from a full sync).
func (b *Backend) readCovers(chat string, v *events.MarkChatAsRead) bool {
	c, err := b.st().Chat(chat)
	if err != nil || c.Unread == 0 {
		return false
	}
	ts := v.Action.GetMessageRange().GetLastMessageTimestamp()
	if ts <= 0 {
		return !v.FromFullSync
	}
	return !c.LastAt.After(time.Unix(ts, 0))
}

// syncMarkRead tells our other devices that chatID, which was marked
// unread, was read here: a "mark as read" app-state patch (best effort:
// queued while offline or after a failed send, see syncChatState). Call it
// after setMarked(chatID, false) reported a change. Network I/O when
// connected; never on the GTK main thread.
func (b *Backend) syncMarkRead(ctx context.Context, chatID string) {
	jid, err := parseJID(chatID)
	if err != nil {
		return
	}
	var last time.Time
	if c, err := b.st().Chat(chatID); err == nil {
		last = c.LastAt
	}
	// After a full resync the read is re-applied, unless the chat was
	// deleted meanwhile (setMarked never recreates a row).
	reapply := func() error { b.setMarked(chatID, false); return nil }
	b.syncChatState(ctx, "markread", chatID, appstate.BuildMarkChatAsRead(jid, true, last, nil), reapply)
}
