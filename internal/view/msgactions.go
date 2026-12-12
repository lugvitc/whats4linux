package view

import (
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/model"
)

// RevokeWindow is how long after sending a message can be deleted for
// everyone (2 days 12 hours). The backend mirrors it.
const RevokeWindow = 60 * time.Hour

// maxNoticeName bounds the name shown in a pin notice (bytes).
const maxNoticeName = 128

func isDeleted(m model.Message) bool { return m.Deleted || m.Kind == model.KindDeleted }

func isNotice(m model.Message) bool { return m.Kind == model.KindPinNotice }

func unsent(m model.Message) bool {
	// Only our own messages can be unsent; an incoming message's status
	// carries no send state (history imports may leave it unset/failed).
	return m.FromMe && (m.Status == model.StatusPending || m.Status == model.StatusFailed)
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

// CanReply: replying is offered unless the chat is read-only for us.
func CanReply(m model.Message, chat model.Chat) bool {
	if !actionable(m) {
		return false
	}
	switch chat.Kind {
	case model.ChatBroadcast, model.ChatNewsletter, model.ChatCommunity:
		return false
	}
	return true
}

// CanReact is CanReply minus unsupported messages.
func CanReact(m model.Message, chat model.Chat) bool {
	return m.Kind != model.KindUnsupported && CanReply(m, chat)
}

// CanPin: direct and group chats only; pending messages cannot be pinned.
func CanPin(m model.Message, chat model.Chat) bool {
	if isDeleted(m) || isNotice(m) || unsent(m) {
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
	return n + " pinned a message"
}

// PinnedPreview is the one-line banner text of a pinned message.
func PinnedPreview(p model.PinnedMessage) string {
	if p.Kind == model.KindText && strings.TrimSpace(p.Text) == "" {
		return "Pinned message"
	}
	return QuoteSnippet(model.Quote{Kind: p.Kind, Text: p.Text})
}
