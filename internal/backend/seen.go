package backend

import (
	"fmt"
	"sync"
	"time"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// seen reports whether a message arriving now in chatID is seen as it
// arrives: the window has focus and the chat is open. It is the one
// definition of "seen": an unseen incoming message counts as unread and
// may notify; a seen one does neither. The UI acknowledges messages of an
// open chat that arrived unseen once the window is focused again
// (MarkRead), which clears the count.
func (b *Backend) seen(chatID string) bool {
	return b.windowFocused.Load() && b.isActiveChat(chatID)
}

// offlineSyncMaxAge bounds how long notifications are held for an offline
// sync whose OfflineSyncCompleted never came (the link dropped): later
// messages notify normally again.
const offlineSyncMaxAge = 2 * time.Minute

// offlineSync holds the notifications of messages WhatsApp delivers while
// it replays what was missed during downtime (between OfflineSyncPreview
// and OfflineSyncCompleted). Instead of one notification per message,
// each chat gets at most one summary when the sync ends.
type offlineSync struct {
	mu      sync.Mutex
	active  bool
	since   time.Time
	pending map[string]*heldNote // per chat
	order   []string             // chats in the order they first notified
}

// heldNote is the newest held notification of a chat and how many
// notifications it stands for; others of them are not messages
// (reactions, security code changes).
type heldNote struct {
	note   model.Notification
	count  int
	others int
}

// begin starts holding notifications (OfflineSyncPreview).
func (o *offlineSync) begin(now time.Time) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.active, o.since = true, now
}

// hold records n (other: not a message) instead of showing it and
// reports whether it did: false
// when no offline sync is running, or the running one is older than
// offlineSyncMaxAge (expired then reports true too, so the caller flushes
// what is held).
func (o *offlineSync) hold(n model.Notification, now time.Time, other bool) (held, expired bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.active {
		return false, false
	}
	if now.Sub(o.since) > offlineSyncMaxAge {
		return false, true
	}
	if o.pending == nil {
		o.pending = map[string]*heldNote{}
	}
	h, ok := o.pending[n.ChatID]
	if !ok {
		h = &heldNote{}
		o.pending[n.ChatID] = h
		o.order = append(o.order, n.ChatID)
	}
	h.note = n
	h.count++
	if other {
		h.others++
	}
	return true, false
}

// end stops holding and returns what was held, in order.
func (o *offlineSync) end() []heldNote {
	o.mu.Lock()
	defer o.mu.Unlock()
	out := make([]heldNote, 0, len(o.order))
	for _, chat := range o.order {
		out = append(out, *o.pending[chat])
	}
	o.active, o.pending, o.order = false, nil, nil
	return out
}

// summaryNote is the one notification of a chat after an offline sync:
// the notification itself when it was the only one, else a count ("new
// messages" when all were messages, else "new notifications").
func summaryNote(h heldNote) model.Notification {
	n := h.note
	switch {
	case h.count <= 1:
	case h.others == 0:
		n.Body = fmt.Sprintf(i18n.N("%d new message", "%d new messages", h.count), h.count)
	default:
		n.Body = fmt.Sprintf(i18n.N("%d new notification", "%d new notifications", h.count), h.count)
	}
	return n
}

// beginOfflineSync starts holding notifications (events.OfflineSyncPreview).
func (b *Backend) beginOfflineSync() { b.offSync.begin(b.now()) }

// endOfflineSync shows one summary notification per chat that got held
// notifications and still has unread messages (it was not read meanwhile,
// here or on the phone), unless that chat is seen now or notifications
// were switched off (events.OfflineSyncCompleted, or the link dropped).
func (b *Backend) endOfflineSync() {
	for _, h := range b.offSync.end() {
		chat, err := b.st().Chat(h.note.ChatID)
		// A chat read meanwhile drops its message summary; reactions and
		// security notes leave nothing unread, so they still show.
		if err != nil || (chat.Unread == 0 && h.others == 0) || b.seen(chat.ID) || !b.NotificationsEnabled() {
			continue
		}
		n := summaryNote(h)
		b.notify(model.Event{Type: model.EventNotify, ChatID: n.ChatID, Notification: &n})
	}
}

// deliverNotification shows the notification of a message now, or holds
// it during an offline sync.
func (b *Backend) deliverNotification(n model.Notification) { b.deliver(n, false) }

// deliverOtherNotification is deliverNotification for notifications that
// are not messages (reactions, security code changes).
func (b *Backend) deliverOtherNotification(n model.Notification) { b.deliver(n, true) }

func (b *Backend) deliver(n model.Notification, other bool) {
	held, expired := b.offSync.hold(n, b.now(), other)
	if held {
		return
	}
	if expired {
		b.endOfflineSync()
	}
	b.notify(model.Event{Type: model.EventNotify, ChatID: n.ChatID, Notification: &n})
}
