package view

import (
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/textfmt"
)

// RevokeWindow is how long after sending a message can be deleted for
// everyone (2 days 12 hours). The backend mirrors it.
const RevokeWindow = 60 * time.Hour

// maxNoticeName bounds the name shown in a pin notice (bytes).
const maxNoticeName = 128

func isDeleted(m model.Message) bool { return m.Deleted || m.Kind == model.KindDeleted }

func isNotice(m model.Message) bool { return m.Kind.IsNotice() }

func unsent(m model.Message) bool {
	// Only our own messages can be unsent; an incoming message's status
	// carries no send state (history imports may leave it unset/failed).
	return m.FromMe && (m.Status == model.StatusPending || m.Status == model.StatusFailed || m.Status == model.StatusUnconfirmed)
}

// actionable: a real, delivered-or-received, not revoked message.
func actionable(m model.Message) bool { return !isDeleted(m) && !isNotice(m) && !unsent(m) }

// CanRevoke: delete for everyone is offered for own messages, or for others'
// in a group when we are admin, within RevokeWindow of sending.
func CanRevoke(m model.Message, chat model.Chat, selfAdmin bool, now time.Time) bool {
	if !actionable(m) {
		return false
	}
	if !m.FromMe && !(chat.Kind == model.ChatGroup && selfAdmin) {
		return false
	}
	return now.Sub(m.At) < RevokeWindow
}

// interactiveChat: chats whose messages can be replied and reacted to
// (not broadcast lists, status, channels or a community's parent group).
func interactiveChat(chat model.Chat) bool {
	switch chat.Kind {
	case model.ChatBroadcast, model.ChatNewsletter, model.ChatCommunity:
		return false
	}
	return !chat.IsParent
}

// InteractiveChat reports whether chat's messages can be replied and
// reacted to, business card replies included: direct chats and groups,
// not broadcast lists, status, channels or a community's parent group.
func InteractiveChat(chat model.Chat) bool { return interactiveChat(chat) }

// SendLock is why a chat cannot take messages from us (the composer's
// send lock); SendLockNone: it can.
type SendLock int

const (
	SendLockNone       SendLock = iota
	SendLockBlocked             // a direct chat with a contact we blocked
	SendLockLeft                // a group we are no longer a member of
	SendLockAdminsOnly          // an announcement group and we are not an admin
)

// CanReply: replying is offered unless the chat is read-only for us or
// send-locked (locked: an admins-only group where we are not an admin, a
// group we left, a contact we blocked — the composer cannot send).
func CanReply(m model.Message, chat model.Chat, locked bool) bool {
	return !locked && actionable(m) && interactiveChat(chat)
}

// CanReact: reactions are offered on actionable, supported messages in
// chats that take them. Only some send locks (lock) apply: WhatsApp lets
// members react in admins-only groups (community announcements), but not
// in a group we left or to a contact we blocked.
func CanReact(m model.Message, chat model.Chat, lock SendLock) bool {
	if lock == SendLockLeft || lock == SendLockBlocked {
		return false
	}
	return m.Kind != model.KindUnsupported && actionable(m) && interactiveChat(chat)
}

// CanPin: direct and group chats only; pending messages cannot be pinned,
// and nothing is pinned or unpinned while the chat is send-locked (locked,
// as for CanReply: WhatsApp takes pins only from admins in an admins-only
// group, and none in a group we left or from a contact we blocked).
func CanPin(m model.Message, chat model.Chat, locked bool) bool {
	if locked || isDeleted(m) || isNotice(m) || unsent(m) {
		return false
	}
	return chat.Kind == model.ChatDirect || chat.Kind == model.ChatGroup
}

// CanInfo: delivery info exists for our own sent messages.
func CanInfo(m model.Message) bool { return m.FromMe && actionable(m) }

// PinNoticeText is the text of a pin system row.
func PinNoticeText(m model.Message, self bool, name string) string {
	if self || m.FromMe {
		return "You pinned a message"
	}
	n := cleanLine(name)
	if len(n) > maxNoticeName {
		n = n[:maxNoticeName]
		for !utf8.ValidString(n) {
			n = n[:len(n)-1]
		}
		n = strings.TrimSpace(n) + "…"
	}
	if n == "" {
		return "Someone pinned a message"
	}
	// Isolation strips bidi controls; a name made only of them collapses to
	// empty and must fall back to the generic label.
	if n = isolateName(n); n == "" {
		return "Someone pinned a message"
	}
	return n + " pinned a message"
}

// PinnedPreview is the one-line banner text of a pinned message.
func PinnedPreview(p model.PinnedMessage) string {
	if p.Kind == model.KindText && strings.TrimSpace(p.Text) == "" {
		return "Pinned message"
	}
	return QuoteSnippet(model.Quote{Kind: p.Kind, Text: p.Text})
}

// EditWindow is how long after sending WhatsApp offers to edit a message
// (15 minutes). The backend accepts edits until the server's limit.
const EditWindow = 15 * time.Minute

// editableKind reports whether messages of kind k can be edited: text, and
// the captions of images, videos and documents.
func editableKind(k model.MessageKind) bool {
	switch k {
	case model.KindText, model.KindImage, model.KindVideo, model.KindDocument:
		return true
	}
	return false
}

// CanEdit: our own sent text (or caption) in a direct or group chat that
// is not send-locked (locked, as for CanReply: an edit is sent like a
// message), within EditWindow of sending by now (the server-time
// estimate). Forwards, view-once, deleted, notices, unsent and captionless
// media cannot be edited; a message edited before can be edited again.
func CanEdit(m model.Message, chat model.Chat, locked bool, now time.Time) bool {
	if locked || !m.FromMe || !actionable(m) || m.Forwarded || m.ForwardingScore > 0 || m.ViewOnce {
		return false
	}
	if chat.Kind != model.ChatDirect && chat.Kind != model.ChatGroup {
		return false
	}
	if !editableKind(m.Kind) || strings.TrimSpace(m.Text) == "" {
		return false
	}
	return now.Sub(m.At) < EditWindow
}

// EditMarkup is the markup the composer starts an edit of m with: its
// text with the formatting markers put back (mentions stay "@<digits>").
func EditMarkup(m model.Message) string {
	if isDeleted(m) {
		return ""
	}
	return textfmt.Format(m.Text, m.Entities)
}
