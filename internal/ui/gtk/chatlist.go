package gtkui

import (
	"strings"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// chatList is the GTK-free state behind the Sidebar: the sorted chats, the
// search query, the selected chat and what the GTK list model currently
// shows. Every mutation is followed by diff, which yields the single
// StringList splice that brings the widget up to date (rebinding only rows
// whose chat or selection state changed).
type chatList struct {
	chats    []model.Chat // sorted (view.SortChats)
	byID     map[string]model.Chat
	query    string
	selected string

	shown     []string              // IDs in the GTK model, in order
	shownChat map[string]model.Chat // chat value each shown row was bound with
	shownSel  string                // selection the shown rows were bound with
}

// listSplice is a gtk.StringList.Splice call.
type listSplice struct {
	pos, removed int
	added        []string
}

func (s listSplice) empty() bool { return s.removed == 0 && len(s.added) == 0 }

func newChatList() *chatList {
	return &chatList{byID: map[string]model.Chat{}, shownChat: map[string]model.Chat{}}
}

// set replaces all chats. The open (selected) chat keeps Unread at 0 even
// if a refreshed list still counts messages the user is looking at.
func (l *chatList) set(chats []model.Chat) {
	sorted := view.SortChats(chats)
	if l.selected != "" {
		sorted = view.ClearUnread(sorted, l.selected)
	}
	l.replace(sorted)
}

func (l *chatList) replace(sorted []model.Chat) {
	l.chats = sorted
	l.byID = make(map[string]model.Chat, len(sorted))
	for _, c := range sorted {
		if _, dup := l.byID[c.ID]; !dup {
			l.byID[c.ID] = c
		}
	}
}

// chat returns the current value of a chat.
func (l *chatList) chat(id string) (model.Chat, bool) {
	c, ok := l.byID[id]
	return c, ok
}

// apply folds a backend event into the list. It reports whether anything
// may have changed.
func (l *chatList) apply(ev model.Event) bool {
	switch ev.Type {
	case model.EventNewMessage:
		if ev.Message == nil || ev.Message.ChatID == "" {
			return false
		}
		m := *ev.Message
		l.replace(view.ApplyNewMessage(l.chats, m, l.selected, newChatName(m)))
	case model.EventMessageStatus:
		l.replace(view.ApplyStatus(l.chats, ev.ChatID, ev.NewStatus))
	case model.EventChatMuted:
		l.replace(view.ApplyMuted(l.chats, ev.ChatID, ev.Muted))
	default:
		return false
	}
	return true
}

// newChatName names a chat first seen through an incoming message: the
// sender for direct chats, else the user part of the JID.
func newChatName(m model.Message) string {
	if !m.FromMe && m.SenderName != "" && !strings.HasSuffix(m.ChatID, "@g.us") {
		return m.SenderName
	}
	user, _, _ := strings.Cut(m.ChatID, "@")
	return user
}

// setQuery changes the search filter.
func (l *chatList) setQuery(q string) { l.query = q }

// selectChat marks id selected and clears its unread counter. It reports
// whether id is a known chat.
func (l *chatList) selectChat(id string) (model.Chat, bool) {
	if _, ok := l.byID[id]; !ok {
		return model.Chat{}, false
	}
	l.selected = id
	l.replace(view.ClearUnread(l.chats, id))
	return l.byID[id], true
}

// visible returns the IDs the list should show, in order. Archived chats
// are hidden like in the React main list (useChatStore.ts useFilteredChatIds).
func (l *chatList) visible() []string {
	filtered := view.FilterChats(l.chats, l.query)
	ids := make([]string, 0, len(filtered))
	seen := make(map[string]struct{}, len(filtered))
	for _, c := range filtered {
		if c.Archived {
			continue
		}
		if _, dup := seen[c.ID]; dup {
			continue
		}
		seen[c.ID] = struct{}{}
		ids = append(ids, c.ID)
	}
	return ids
}

// diff computes the splice turning the shown IDs into the visible ones and
// records the new state as shown. Unchanged rows at both ends are kept;
// everything between the first and last changed row is replaced.
func (l *chatList) diff() listSplice {
	next := l.visible()
	dirty := func(id string) bool {
		return !view.SameChat(l.shownChat[id], l.byID[id]) || (id == l.selected) != (id == l.shownSel)
	}
	old := l.shown
	pre := 0
	for pre < len(old) && pre < len(next) && old[pre] == next[pre] && !dirty(next[pre]) {
		pre++
	}
	suf := 0
	for suf < len(old)-pre && suf < len(next)-pre &&
		old[len(old)-1-suf] == next[len(next)-1-suf] && !dirty(next[len(next)-1-suf]) {
		suf++
	}
	sp := listSplice{pos: pre, removed: len(old) - pre - suf}
	if added := next[pre : len(next)-suf]; len(added) > 0 {
		sp.added = append([]string(nil), added...)
	}

	l.shown = next
	l.shownChat = make(map[string]model.Chat, len(next))
	for _, id := range next {
		l.shownChat[id] = l.byID[id]
	}
	l.shownSel = l.selected
	return sp
}

// position is the index of id among the shown rows, or -1.
func (l *chatList) position(id string) int {
	for i, s := range l.shown {
		if s == id {
			return i
		}
	}
	return -1
}
