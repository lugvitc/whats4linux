package view

import (
	"slices"
	"sort"
	"strings"
	"time"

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

// ListedChatID reports whether a chat ID can have a row in the main chat
// list: status updates (status@broadcast), broadcast lists and channels
// (@newsletter) have their own views, as backend ListChats does for the
// stored list. The server part is compared ignoring case. ListedChat
// also checks the kind.
func ListedChatID(id string) bool {
	at := strings.LastIndexByte(id, '@')
	if id == "" || at < 0 {
		return id != ""
	}
	switch strings.ToLower(id[at+1:]) {
	case "broadcast", "newsletter":
		return false
	}
	return true
}

// ListedChat is ListedChatID plus the chat's kind (channels and
// broadcasts never belong in the main list).
func ListedChat(c model.Chat) bool {
	return ListedChatID(c.ID) && c.Kind != model.ChatNewsletter && c.Kind != model.ChatBroadcast
}

// ApplyNewMessage folds m into the chat list: updates (or creates) the chat's
// last-message fields, bumps Unread unless m is ours, its chat is open or it
// is a notice, and returns the sorted list. Timeline notices don't move chats.
func ApplyNewMessage(chats []model.Chat, m model.Message, openChatID, chatName string) []model.Chat {
	if m.Kind == model.KindGroupNotice {
		return chats
	}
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
	// Linked devices can replay old call records after newer messages.
	if m.Kind == model.KindCall && m.At.Before(c.LastAt) {
		return chats
	}
	d := asDisplayed(m)
	c.LastMessage = d.Text
	c.LastEntities = d.Entities
	c.LastKind = d.Kind
	c.LastFileName, c.LastGIF, c.LastVideoNote = ChatMediaFields(m)
	c.LastSender = m.SenderName
	c.LastFromMe = m.FromMe
	c.LastStatus = m.Status
	c.LastAt = m.At
	if !m.FromMe && m.ChatID != openChatID && !m.Kind.IsNotice() {
		c.Unread++
	}
	return SortChats(out)
}

// ChatMediaFields are m's chat-list media fields (model.Chat.LastFileName,
// LastGIF, LastVideoNote): a document's file name (from the message or its
// media) and a video's GIF and video-note flags; empty for other kinds and
// revoked messages.
func ChatMediaFields(m model.Message) (fileName string, gif, videoNote bool) {
	d := asDisplayed(m)
	switch d.Kind {
	case model.KindDocument:
		fileName = d.FileName
		if fileName == "" && d.Media != nil {
			fileName = d.Media.FileName
		}
	case model.KindVideo:
		gif = d.Media != nil && d.Media.GIF
		videoNote = d.Media != nil && d.Media.VideoNote
	}
	return fileName, gif, videoNote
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

// ApplyMuted sets the muted flag of a chat (EventChatMuted). Unmuting also
// clears a timed mute end.
func ApplyMuted(chats []model.Chat, chatID string, muted bool) []model.Chat {
	return updateChat(chats, chatID, func(c *model.Chat) {
		c.Muted = muted
		if !muted {
			c.MutedUntil = time.Time{}
		}
	})
}

// ApplyMuteUntil mutes a chat until the given time (zero = forever) or
// unmutes it (until is then ignored and cleared).
func ApplyMuteUntil(chats []model.Chat, chatID string, muted bool, until time.Time) []model.Chat {
	if !muted {
		until = time.Time{}
	}
	return updateChat(chats, chatID, func(c *model.Chat) { c.Muted, c.MutedUntil = muted, until })
}

// IsMuted reports whether c is muted at now: forever (zero MutedUntil) or
// until a time still in the future.
func IsMuted(c model.Chat, now time.Time) bool {
	return c.Muted && (c.MutedUntil.IsZero() || c.MutedUntil.After(now))
}

// ApplyPinned pins (PinnedAt = at) or unpins a chat and re-sorts the list.
func ApplyPinned(chats []model.Chat, chatID string, pinned bool, at time.Time) []model.Chat {
	if !pinned {
		at = time.Time{}
	}
	return SortChats(updateChat(chats, chatID, func(c *model.Chat) { c.Pinned, c.PinnedAt = pinned, at }))
}

// ApplyArchived sets the archived flag of a chat.
func ApplyArchived(chats []model.Chat, chatID string, archived bool) []model.Chat {
	return updateChat(chats, chatID, func(c *model.Chat) { c.Archived = archived })
}

// ApplyChatUpdate replaces the chat with c's ID by c (EventChatUpdate carries
// the whole stored chat), adds it when unknown, drops duplicate entries of
// that ID and returns the sorted list. A chat without ID is ignored.
func ApplyChatUpdate(chats []model.Chat, c model.Chat) []model.Chat {
	if c.ID == "" {
		return SortChats(chats)
	}
	out := make([]model.Chat, 0, len(chats)+1)
	found := false
	for _, old := range chats {
		if old.ID != c.ID {
			out = append(out, old)
			continue
		}
		if !found {
			out = append(out, c)
			found = true
		}
	}
	if !found {
		out = append(out, c)
	}
	return SortChats(out)
}

// MainChats keeps the chats of the main list (not archived), in SortChats
// order (React useFilteredChatIds(false)). The result is never nil.
func MainChats(chats []model.Chat) []model.Chat { return byArchived(chats, false) }

// ArchivedChats keeps the archived chats in SortChats order (React
// useFilteredChatIds(true)). The result is never nil.
func ArchivedChats(chats []model.Chat) []model.Chat { return byArchived(chats, true) }

func byArchived(chats []model.Chat, archived bool) []model.Chat {
	out := make([]model.Chat, 0, len(chats))
	for _, c := range SortChats(chats) {
		if c.Archived == archived {
			out = append(out, c)
		}
	}
	return out
}

// ArchivedCount is the number of archived chats (React useArchivedCount).
func ArchivedCount(chats []model.Chat) int {
	n := 0
	for _, c := range chats {
		if c.Archived {
			n++
		}
	}
	return n
}

// MuteOption is a choice of the chat menu's "Mute notifications" submenu
// (WhatsApp offers 8 hours, 1 week and Always).
type MuteOption int

const (
	Mute8Hours MuteOption = iota
	MuteWeek
	MuteAlways
)

var muteOptions = [...]struct {
	label, action string
	d             time.Duration
}{
	Mute8Hours: {"8 hours", "mute-8h", 8 * time.Hour},
	MuteWeek:   {"1 week", "mute-1w", 7 * 24 * time.Hour},
	MuteAlways: {"Always", "mute-always", 0},
}

// MuteOptions lists the mute choices in menu order.
func MuteOptions() []MuteOption { return []MuteOption{Mute8Hours, MuteWeek, MuteAlways} }

func (o MuteOption) valid() bool { return o >= 0 && int(o) < len(muteOptions) }

// Label is the menu text ("" for an unknown option).
func (o MuteOption) Label() string {
	if !o.valid() {
		return ""
	}
	return muteOptions[o].label
}

// Action is the menu action name ("" for an unknown option).
func (o MuteOption) Action() string {
	if !o.valid() {
		return ""
	}
	return muteOptions[o].action
}

// Duration is how long the mute lasts; 0 means forever.
func (o MuteOption) Duration() time.Duration {
	if !o.valid() {
		return 0
	}
	return muteOptions[o].d
}

// Until is the mute end when muting at now; zero means forever.
func (o MuteOption) Until(now time.Time) time.Time {
	if d := o.Duration(); d > 0 {
		return now.Add(d)
	}
	return time.Time{}
}

// ClearUnread zeroes the unread counter of a chat and clears its
// marked-unread dot (the chat was read).
func ClearUnread(chats []model.Chat, chatID string) []model.Chat {
	return updateChat(chats, chatID, func(c *model.Chat) { c.Unread, c.MarkedUnread = 0, false })
}

// ZeroUnread zeroes the unread counter of a chat the user is looking at;
// its marked-unread dot is kept (only reading it, ClearUnread, clears it).
func ZeroUnread(chats []model.Chat, chatID string) []model.Chat {
	return updateChat(chats, chatID, func(c *model.Chat) { c.Unread = 0 })
}

// ShowsUnread reports whether a chat-list row shows itself unread: a count
// (Unread > 0, which beats the dot) or the marked-unread dot.
func ShowsUnread(c model.Chat) bool { return c.Unread > 0 || c.MarkedUnread }

// SameChat reports whether two chat values are equal field by field
// (model.Chat holds a slice, so it is not comparable with ==).
func SameChat(a, b model.Chat) bool {
	sameChannel := a.Channel == b.Channel || a.Channel != nil && b.Channel != nil && *a.Channel == *b.Channel
	return a.ID == b.ID && a.Name == b.Name && a.Kind == b.Kind && sameChannel &&
		a.LastMessage == b.LastMessage && a.LastKind == b.LastKind && a.LastSender == b.LastSender &&
		a.LastFromMe == b.LastFromMe && a.LastStatus == b.LastStatus && a.LastAt.Equal(b.LastAt) &&
		a.Unread == b.Unread && a.Pinned == b.Pinned && a.Muted == b.Muted && a.Archived == b.Archived &&
		a.ParentName == b.ParentName && a.ParentJID == b.ParentJID && a.IsParent == b.IsParent && a.IsDefaultSub == b.IsDefaultSub &&
		a.PinnedAt.Equal(b.PinnedAt) && a.MutedUntil.Equal(b.MutedUntil) &&
		slices.Equal(a.LastEntities, b.LastEntities) && a.MarkedUnread == b.MarkedUnread &&
		a.LastFileName == b.LastFileName && a.LastGIF == b.LastGIF &&
		a.LastVideoNote == b.LastVideoNote
}
