package view

import (
	"slices"
	"sort"
	"strings"

	"github.com/lugvitc/whats4linux/internal/model"
)

func cloneChats(chats []model.Chat) []model.Chat {
	out := make([]model.Chat, len(chats))
	copy(out, chats)
	return out
}

// SortChats orders pinned chats first, then by LastAt descending; stable.
func SortChats(chats []model.Chat) []model.Chat {
	out := cloneChats(chats)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Pinned != out[j].Pinned {
			return out[i].Pinned
		}
		return out[i].LastAt.After(out[j].LastAt)
	})
	return out
}

// FilterChats keeps chats whose Name contains query, case-insensitively.
// The result is never nil.
func FilterChats(chats []model.Chat, query string) []model.Chat {
	if query == "" {
		return cloneChats(chats)
	}
	q := strings.ToLower(query)
	out := make([]model.Chat, 0, len(chats))
	for _, c := range chats {
		if strings.Contains(strings.ToLower(c.Name), q) {
			out = append(out, c)
		}
	}
	return out
}

// ApplyNewMessage folds m into the chat list: updates (or creates) the chat's
// last-message fields, bumps Unread unless m is ours or its chat is open, and
// returns the sorted list.
func ApplyNewMessage(chats []model.Chat, m model.Message, openChatID, chatName string) []model.Chat {
	out := cloneChats(chats)
	idx := -1
	for i := range out {
		if out[i].ID == m.ChatID {
			idx = i
			break
		}
	}
	if idx < 0 {
		c := model.Chat{ID: m.ChatID, Name: chatName}
		if strings.HasSuffix(m.ChatID, "@g.us") {
			c.Kind = model.ChatGroup
		}
		out = append(out, c)
		idx = len(out) - 1
	}
	c := &out[idx]
	d := asDisplayed(m)
	c.LastMessage = d.Text
	c.LastEntities = d.Entities
	c.LastKind = d.Kind
	c.LastSender = m.SenderName
	c.LastFromMe = m.FromMe
	c.LastStatus = m.Status
	c.LastAt = m.At
	if !m.FromMe && m.ChatID != openChatID {
		c.Unread++
	}
	return SortChats(out)
}

func updateChat(chats []model.Chat, chatID string, f func(*model.Chat)) []model.Chat {
	out := cloneChats(chats)
	for i := range out {
		if out[i].ID == chatID {
			f(&out[i])
		}
	}
	return out
}

// ApplyStatus advances LastStatus when the chat's last message is ours (see StatusAdvances).
func ApplyStatus(chats []model.Chat, chatID string, st model.MessageStatus) []model.Chat {
	return updateChat(chats, chatID, func(c *model.Chat) {
		if c.LastFromMe && StatusAdvances(c.LastStatus, st) {
			c.LastStatus = st
		}
	})
}

// ApplyMuted sets the muted flag of a chat.
func ApplyMuted(chats []model.Chat, chatID string, muted bool) []model.Chat {
	return updateChat(chats, chatID, func(c *model.Chat) { c.Muted = muted })
}

// ClearUnread zeroes the unread counter of a chat.
func ClearUnread(chats []model.Chat, chatID string) []model.Chat {
	return updateChat(chats, chatID, func(c *model.Chat) { c.Unread = 0 })
}

// SameChat reports whether two chat values are equal field by field
// (model.Chat holds a slice, so it is not comparable with ==).
func SameChat(a, b model.Chat) bool {
	return a.ID == b.ID && a.Name == b.Name && a.Kind == b.Kind &&
		a.LastMessage == b.LastMessage && a.LastKind == b.LastKind && a.LastSender == b.LastSender &&
		a.LastFromMe == b.LastFromMe && a.LastStatus == b.LastStatus && a.LastAt.Equal(b.LastAt) &&
		a.Unread == b.Unread && a.Pinned == b.Pinned && a.Muted == b.Muted && a.Archived == b.Archived &&
		a.ParentJID == b.ParentJID && a.IsParent == b.IsParent && a.IsDefaultSub == b.IsDefaultSub &&
		a.PinnedAt.Equal(b.PinnedAt) && a.MutedUntil.Equal(b.MutedUntil) &&
		slices.Equal(a.LastEntities, b.LastEntities)
}
