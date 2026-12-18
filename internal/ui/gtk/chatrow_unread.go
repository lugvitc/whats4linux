package gtkui

import "github.com/lugvitc/whats4linux/internal/model"

// unreadMemory remembers, per chat, the unread indicators a list last
// showed for it, whichever row widget showed them. A list splices its
// model when a chat moves (a new message lifts it to the top), so the chat
// comes back on another or a new row: comparing with that row's previous
// chat would see a recycle and never pop. Comparing with the chat's own
// last state pops exactly when its count or dot changed, and never for a
// remap, a scroll, a tab switch or a row recycled with the same count.
//
// A chat whose count changed while no row showed it (scrolled away, the
// list hidden behind Archived or another tab) pops when it is shown
// next: the user has not seen that count yet.
type unreadMemory struct {
	seen map[string]unreadState
}

func newUnreadMemory() *unreadMemory {
	return &unreadMemory{seen: map[string]unreadState{}}
}

// unreadStateOf is what a row shows for chat: the badge for a count, the
// dot for a chat marked unread without one.
func unreadStateOf(chat model.Chat) unreadState {
	return unreadState{chat.ID, chat.Unread, chat.Unread <= 0 && chat.MarkedUnread}
}

// shown records cur as shown and reports which indicators pop. A chat
// the memory does not know yet (the first load, a chat added since) does
// not pop.
func (m *unreadMemory) shown(cur unreadState) (badge, dot bool) {
	old, ok := m.seen[cur.id]
	m.seen[cur.id] = cur
	if !ok {
		return false, false
	}
	return unreadPops(old, cur)
}

// sync keeps the memory to chats: it forgets the chats that left the list
// (a re-added chat starts afresh) and records the state of the chats no
// row has shown yet, so a chat first bound after its count changed (one
// deep in the list moving to the top) still pops. Known chats keep their
// last shown state.
func (m *unreadMemory) sync(chats []model.Chat) {
	keep := make(map[string]bool, len(chats))
	for _, c := range chats {
		keep[c.ID] = true
		if _, ok := m.seen[c.ID]; !ok {
			m.seen[c.ID] = unreadStateOf(c)
		}
	}
	for id := range m.seen {
		if !keep[id] {
			delete(m.seen, id)
		}
	}
}

// reset forgets every chat (logout).
func (m *unreadMemory) reset() { clear(m.seen) }
