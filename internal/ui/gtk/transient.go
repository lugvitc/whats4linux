package gtkui

import (
	"context"
	"log"
	"strings"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Transient chats: Host.SelectChat can open a chat that is not in the
// chat list (a community sub-group, a group member never messaged). It gets
// a list entry until another chat is selected, the backend's list starts
// carrying it, or logout. A channel gets none: its row is in the Channels
// tab (Sidebar.openChannel).

// nameLookupTimeout bounds the background name lookup of a transient chat.
const nameLookupTimeout = 20 * time.Second

// chatKindOf guesses a chat's kind from its JID.
func chatKindOf(jid string) model.ChatKind {
	switch {
	case strings.HasSuffix(jid, "@g.us"):
		return model.ChatGroup
	case strings.HasSuffix(jid, "@newsletter"):
		return model.ChatNewsletter
	case strings.HasSuffix(jid, "@broadcast"):
		return model.ChatBroadcast
	}
	return model.ChatDirect
}

// jidFallbackName names a chat with nothing better known: "+<digits>"
// for phone-number JIDs, else the JID's user part.
func jidFallbackName(jid string) string {
	if u := view.JIDUser(jid); u != "" {
		return "+" + u
	}
	user, _, _ := strings.Cut(jid, "@")
	if user == "" {
		return jid
	}
	return user
}

// transientChat completes what the caller knows of a chat not in the list.
func transientChat(c model.Chat) model.Chat {
	if c.Kind == model.ChatDirect {
		c.Kind = chatKindOf(c.ID)
	}
	if strings.TrimSpace(c.Name) == "" {
		c.Name = jidFallbackName(c.ID)
	}
	c.Unread = 0
	return c
}

// resolveChatName finds the best name of jid through the backend's
// optional capabilities: group metadata for groups, the channel list for
// channels, the address book (ContactNamer) for everything else. Off the
// main thread.
func resolveChatName(ctx context.Context, b model.Backend, jid string) (string, bool) {
	switch chatKindOf(jid) {
	case model.ChatGroup:
		if gs, ok := b.(model.GroupService); ok {
			if g, err := gs.GroupDetails(ctx, jid); err == nil && strings.TrimSpace(g.Name) != "" {
				return strings.TrimSpace(g.Name), true
			}
		}
	case model.ChatNewsletter:
		if cl, ok := b.(model.ChannelLister); ok {
			if chans, err := cl.ListChannels(ctx); err == nil {
				for _, c := range chans {
					if c.ID == jid && strings.TrimSpace(c.Name) != "" {
						return strings.TrimSpace(c.Name), true
					}
				}
			}
		}
	}
	if cn, ok := b.(model.ContactNamer); ok {
		if n, err := cn.ContactName(ctx, jid); err == nil && isRealName(n) {
			return strings.TrimSpace(n), true
		}
	}
	return "", false
}

// addTransient inserts chat (completed by transientChat) unless it is
// known; it reports whether it was added.
func (l *chatList) addTransient(chat model.Chat) bool {
	if _, ok := l.byID[chat.ID]; ok {
		return false
	}
	if l.transient == nil {
		l.transient = map[string]model.Chat{}
	}
	chat = transientChat(chat)
	l.transient[chat.ID] = chat
	l.replace(view.SortChats(append(append([]model.Chat(nil), l.chats...), chat)))
	return true
}

// isTransient reports whether id is a transient entry.
func (l *chatList) isTransient(id string) bool {
	_, ok := l.transient[id]
	return ok
}

// renameTransient sets a transient chat's name; it reports whether the
// chat is still transient.
func (l *chatList) renameTransient(id, name string) (model.Chat, bool) {
	c, ok := l.transient[id]
	if !ok {
		return model.Chat{}, false
	}
	c.Name = name
	l.transient[id] = c
	out := make([]model.Chat, len(l.chats))
	for i, x := range l.chats {
		if x.ID == id {
			x.Name = name
		}
		out[i] = x
	}
	l.replace(view.SortChats(out))
	return l.byID[id], true
}

// keepTransient runs after the backend's list replaced the chats: an
// entry the new list carries is a real chat now; the selected transient
// entry is re-added; the others are dropped.
func (l *chatList) keepTransient() {
	for id, c := range l.transient {
		switch _, known := l.byID[id]; {
		case known:
			delete(l.transient, id)
		case id != l.selected:
			delete(l.transient, id)
		default:
			l.replace(view.SortChats(append(append([]model.Chat(nil), l.chats...), c)))
		}
	}
}

// dropTransientExcept removes the transient entries other than keep.
func (l *chatList) dropTransientExcept(keep string) {
	if len(l.transient) == 0 {
		return
	}
	var out []model.Chat
	removed := false
	for _, c := range l.chats {
		if _, ok := l.transient[c.ID]; ok && c.ID != keep {
			removed = true
			continue
		}
		out = append(out, c)
	}
	for id := range l.transient {
		if id != keep {
			delete(l.transient, id)
		}
	}
	if removed {
		l.replace(out)
	}
}

// SelectOrAdd opens chat like Select; a chat not in the list first gets a
// transient entry (see transient.go) whose name is looked up in the
// background when the caller gave none. A channel, which has no entry,
// leaves the selected tab alone.
func (s *Sidebar) SelectOrAdd(chat model.Chat) {
	if !isChannelID(chat.ID) {
		s.ShowTab(tabChats)
	}
	s.openInPlace(chat)
}

// openInPlace keeps the current sidebar, e.g. when browsing a community.
func (s *Sidebar) openInPlace(chat model.Chat) {
	if _, ok := s.list.chat(chat.ID); ok {
		s.Select(chat.ID)
		return
	}
	if isChannelID(chat.ID) {
		s.openChannel(chat)
		return
	}
	named := strings.TrimSpace(chat.Name) != ""
	if s.list.archived && s.curTab == tabChats {
		s.ShowArchived(false) // the entry lives in the main list
	}
	s.list.addTransient(chat)
	s.Select(chat.ID)
	if !named {
		s.lookupName(chat.ID)
	}
}

// openChannel opens a channel. The chat list has no entry for it and shows
// no row as open; the Channels tab highlights its row.
func (s *Sidebar) openChannel(chat model.Chat) {
	h := s.c.host()
	tab := channelTabs[h]
	if strings.TrimSpace(chat.Name) == "" { // only its JID is known here
		chat = tab.known(chat)
	}
	named := strings.TrimSpace(chat.Name) != ""
	if open, ok := h.OpenChat(); ok && !named && open.ID == chat.ID {
		chat.Name = open.Name // already open: keep the name shown
	}
	s.list.selectUnlisted(chat.ID)
	s.refresh()
	if view.ShowsUnread(chat) {
		s.markRead(chat.ID)
	}
	s.selectedUnread = chat.Unread
	if s.OnSelect != nil {
		s.OnSelect(transientChat(chat))
	}
	tab.opened(chat.ID)
	if !named {
		s.lookupName(chat.ID)
	}
}

// lookupName resolves the name of a transient chat or an open channel off
// the main thread.
func (s *Sidebar) lookupName(id string) {
	c := s.c
	if c == nil || c.Backend == nil || c.Post == nil {
		return
	}
	gen := s.selfGen
	go func() {
		ctx, cancel := context.WithTimeout(ctxOf(c), nameLookupTimeout)
		defer cancel()
		name, ok := resolveChatName(ctx, c.Backend, id)
		if !ok {
			if ctx.Err() != nil && ctxOf(c).Err() == nil {
				log.Printf("chat %s: name lookup timed out", id)
			}
			return
		}
		c.Post(func() {
			if gen != s.selfGen {
				return // logged out meanwhile
			}
			chat, ok := s.list.renameTransient(id, name)
			if ok {
				s.refresh()
			} else if isChannelID(id) {
				chat, ok = model.Chat{ID: id, Name: name}, true
			}
			if ok && s.OnRename != nil {
				s.OnRename(chat)
			}
		})
	}()
}
