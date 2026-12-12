package gtkui

import (
	"cmp"
	"slices"
	"strings"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Pure helpers of the Channels tab (React ChatScreen.tsx with view
// "channels": GetChannelList rendered as chat rows).

// channelRows is the Channels list for the search text q (trimmed):
// view.FilterChats, then newest LastAt first, then name, then ID. The
// result is a new slice, never nil; chats is not modified.
func channelRows(chats []model.Chat, q string) []model.Chat {
	out := view.FilterChats(chats, strings.TrimSpace(q))
	slices.SortStableFunc(out, func(a, b model.Chat) int {
		if c := b.LastAt.Compare(a.LastAt); c != 0 {
			return c
		}
		if c := cmp.Compare(a.Name, b.Name); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return out
}

// isChannelID reports whether id is a channel (newsletter) JID.
func isChannelID(id string) bool { return strings.HasSuffix(id, "@newsletter") }

// upsertChannel replaces the channel with c's ID by c, or appends c; the
// result is a new slice.
func upsertChannel(chats []model.Chat, c model.Chat) []model.Chat {
	out := slices.Clone(chats)
	for i := range out {
		if out[i].ID == c.ID {
			out[i] = c
			return out
		}
	}
	return append(out, c)
}

// applyChannelMessage folds a new post into a listed channel (last
// message fields; unread unless ours or open); ok is false when the
// channel is not listed (the caller reloads).
func applyChannelMessage(chats []model.Chat, m model.Message, openID string) (out []model.Chat, ok bool) {
	i := slices.IndexFunc(chats, func(c model.Chat) bool { return c.ID == m.ChatID })
	if i < 0 {
		return chats, false
	}
	return view.ApplyNewMessage(chats, m, openID, chats[i].Name), true
}
