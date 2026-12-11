package gtkui

import (
	"fmt"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/native/model"
)

// Sidebar is the chat list. Placeholder until Task 5 replaces it.
type Sidebar struct {
	Root     gtk.Widgetter
	OnSelect func(chat model.Chat)

	c       *Context
	label   *gtk.Label
	avatars *gtk.Box
	chats   []model.Chat
}

// NewSidebar creates the chat list.
func NewSidebar(c *Context) *Sidebar {
	l := gtk.NewLabel("Chats")
	l.AddCSSClass("placeholder")
	l.SetVExpand(true)
	box := gtk.NewBox(gtk.OrientationVertical, 0)
	box.AddCSSClass("sidebar")
	avatars := gtk.NewBox(gtk.OrientationHorizontal, 8)
	avatars.SetHAlign(gtk.AlignCenter)
	avatars.SetMarginBottom(16)
	box.Append(l)
	box.Append(avatars)
	return &Sidebar{Root: box, c: c, label: l, avatars: avatars}
}

// SetChats replaces the chat list.
func (s *Sidebar) SetChats(chats []model.Chat) {
	s.chats = append([]model.Chat(nil), chats...)
	s.label.SetText(fmt.Sprintf("Chats (%d)", len(s.chats)))
	for child := s.avatars.FirstChild(); child != nil; child = s.avatars.FirstChild() {
		s.avatars.Remove(child)
	}
	for _, ch := range s.chats[:min(6, len(s.chats))] {
		s.avatars.Append(NewAvatar(s.c, ch.ID, ch.Name, 48).Root)
	}
}

// Apply updates the list for NewMessage, MessageStatus, ChatMuted and
// ChatListRefresh events.
func (s *Sidebar) Apply(ev model.Event) {}

// Select opens chatID as if the user clicked it.
func (s *Sidebar) Select(chatID string) {
	for _, ch := range s.chats {
		if ch.ID == chatID {
			if s.OnSelect != nil {
				s.OnSelect(ch)
			}
			return
		}
	}
}
